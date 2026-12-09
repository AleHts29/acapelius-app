// Package httpapi arma el router y los handlers de la API.
package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/httprate"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ale-hts/acapelius/internal/auth"
	"github.com/ale-hts/acapelius/internal/config"
	"github.com/ale-hts/acapelius/internal/db/sqlcgen"
	"github.com/ale-hts/acapelius/internal/domain"
	"github.com/ale-hts/acapelius/internal/httpx"
	"github.com/ale-hts/acapelius/internal/mail"
	"github.com/ale-hts/acapelius/internal/qr"
	"github.com/ale-hts/acapelius/web"
)

// Server tiene las dependencias que comparten los handlers.
type Server struct {
	cfg     *config.Config
	pool    *pgxpool.Pool
	auth    *auth.Service
	queries *sqlcgen.Queries
	signer  *qr.Signer
	mailer  mail.Driver
	web     *web.Handlers
}

// New construye el server HTTP con todas sus rutas montadas.
func New(cfg *config.Config, pool *pgxpool.Pool, authService *auth.Service, signer *qr.Signer, mailer mail.Driver) *Server {
	site, err := web.New()
	if err != nil {
		// Solo puede fallar si el go:embed del paquete web cambio y quedo mal.
		panic("web: no se pudo abrir lo embebido: " + err.Error())
	}
	return &Server{
		web:     site,
		cfg:     cfg,
		pool:    pool,
		auth:    authService,
		queries: sqlcgen.New(pool),
		signer:  signer,
		mailer:  mailer,
	}
}

// Rate limits por IP. Generosos para no trabar a varias personas detras del
// mismo NAT, pero suficientes contra fuerza bruta y scraping de codigos.
const (
	loginRateLimitRequests  = 10 // intentos de login por minuto
	publicRateLimitRequests = 60 // pagina publica y PNGs por minuto
	rateLimitWindow         = time.Minute
	// El alta crea organizaciones: es el blanco obvio de abuso (C17 §B.3).
	// Cinco por hora por IP alcanza para una persona y frena a un script.
	signupRateLimitRequests = 5
	signupRateLimitWindow   = time.Hour
)

// securityHeaders endurece las respuestas. Sin CSP a proposito en el MVP:
// el scanner (getUserMedia + canvas) es facil de romper con una politica
// equivocada y el frontend no incrusta contenido de terceros.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	hsts := s.cfg.UsesTLS()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// La camara solo para la propia app (modo puerta); todo lo demas, no.
		h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// Handler devuelve el http.Handler raiz: API bajo /api, entradas publicas bajo
// /e y el frontend embebido en el resto.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(RequestLogger())
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(s.securityHeaders)
	r.Use(s.auth.Sessions().LoadAndSave)

	r.Route("/api", func(api chi.Router) {
		api.Get("/health", s.handleHealth)

		// Publico, sin sesion: la pagina de la entrada y los PNG de los QR.
		// El sale_code / ticket_code no adivinable es la autorizacion; el
		// rate limit encarece intentar adivinarlos por fuerza bruta.
		api.Group(func(pub chi.Router) {
			pub.Use(httprate.LimitByIP(publicRateLimitRequests, rateLimitWindow))
			pub.Get("/public/sales/{code}", s.handlePublicSale)
			pub.Get("/public/tickets/{code}", s.handlePublicTicket)
			pub.Get("/public/tickets/{code}.png", s.handlePublicTicketPNG)
		})

		api.Group(func(pub chi.Router) {
			pub.Use(httprate.LimitByIP(loginRateLimitRequests, rateLimitWindow))
			pub.Post("/auth/login", s.handleLogin)
		})

		api.Group(func(pub chi.Router) {
			pub.Use(httprate.LimitByIP(signupRateLimitRequests, signupRateLimitWindow))
			pub.Post("/signup", s.handleSignup)
		})

		api.Group(func(pub chi.Router) {
			pub.Use(httprate.LimitByIP(loginRateLimitRequests, rateLimitWindow))
			pub.Post("/demo/session", s.handleDemoSession)
		})

		api.Group(func(priv chi.Router) {
			priv.Use(s.auth.LoadUser)
			priv.Use(s.auth.RequireAuth)

			// Accesibles incluso con password provisoria: son justamente las
			// rutas que necesita la pantalla de "cambia tu contrasena".
			priv.Get("/me", s.handleMe)
			priv.Post("/auth/logout", s.handleLogout)
			priv.Post("/auth/change-password", s.handleChangePassword)

			priv.Group(func(ready chi.Router) {
				ready.Use(auth.RequirePasswordChanged)
				// La foto de perfil: la propia se cambia, la de cualquiera del grupo se ve.
				ready.Patch("/me", s.handleUpdateMe)
				ready.Put("/me/avatar", s.handlePutAvatar)
				ready.Delete("/me/avatar", s.handleDeleteAvatar)
				ready.Get("/users/{id}/avatar", s.handleGetAvatar)

				// Lecturas del catalogo, para cualquier rol: la vendedora
				// elige funcion al vender y la puerta al abrir su modo.
				// La home la arma el server segun el rol (C12): una sola
				// llamada, y la corista no recibe ni un dato global.
				ready.Get("/home", s.handleHome)
				ready.Get("/seasons", s.handleListSeasons)
				ready.Get("/functions", s.handleListFunctions)

				// Mirar lo propio: quien este año no esta en el coro igual
				// entra a ver sus ventas y su rendicion.
				ready.Group(func(historia chi.Router) {
					historia.Use(s.auth.RequireHistory)
					historia.Get("/sales", s.handleListSales)
					historia.Get("/sales/export", s.handleExportSales)
					historia.Get("/reports/settlements", s.handleSettlementsReport)
					historia.Get("/settlements", s.handleListSettlements)
				})

				ready.Group(func(seller chi.Router) {
					seller.Use(auth.RequireRole(domain.RoleSeller))
					seller.Post("/sales", s.handleCreateSale)
					seller.Patch("/sales/{id}", s.handleUpdateSalePayment)
					seller.Post("/sales/{id}/resend-email", s.handleResendEmail)
					seller.Post("/sales/{id}/tickets", s.handleAddTickets)
					seller.Post("/sales/bulk-payment", s.handleBulkPayment)
					seller.Post("/sales/bulk-resend", s.handleBulkResend)
					seller.Get("/sales/{id}/payments", s.handleListSalePayments)
					seller.Post("/sales/{id}/payments", s.handleCreateSalePayment)
					seller.Delete("/sales/{id}/payments/{paymentID}", s.handleDeleteSalePayment)
					seller.Get("/me/allocations", s.handleMyAllocations)
				})

				// Modo puerta: door es su rol natural, pero una vendedora
				// tambien puede estar en la puerta (spec §3, nota de roles).
				ready.Group(func(door chi.Router) {
					door.Use(auth.RequireRole(domain.RoleDoor, domain.RoleSeller))
					door.Get("/functions/{id}/door-snapshot", s.handleDoorSnapshot)
					door.Post("/checkins", s.handleCreateCheckin)
					door.Post("/checkins/sync", s.handleSyncCheckins)
				})

				ready.Group(func(admin chi.Router) {
					admin.Use(auth.RequireRole(domain.RoleAdmin))
					admin.Get("/roles", s.handleListRoles)
					admin.Post("/roles", s.handleCreateRole)
					admin.Delete("/roles/{id}", s.handleDeleteRole)
					admin.Post("/users", s.handleCreateUser)
					admin.Get("/users", s.handleListUsers)
					admin.Patch("/users/{id}", s.handleUpdateUser)
					admin.Delete("/users/{id}", s.handleDeleteUser)
					admin.Post("/users/{id}/resend-invite", s.handleResendInvite)
					admin.Post("/users/{id}/reset-password", s.handleResetPassword)
					admin.Get("/functions/{id}/allocations", s.handleFunctionAllocationBoard)
					admin.Put("/functions/{id}/allocations", s.handlePutAllocations)
					admin.Put("/functions/{id}/allocation-roles", s.handlePutAllocationRoles)
					admin.Post("/seasons", s.handleCreateSeason)
					admin.Patch("/seasons/{id}", s.handleUpdateSeason)
					admin.Delete("/seasons/{id}", s.handleDeleteSeason)
					admin.Post("/seasons/{id}/activate", s.handleActivateSeason)
					admin.Post("/seasons/{id}/members", s.handleAddMember)
					admin.Delete("/seasons/{id}/members/{userId}", s.handleRemoveMember)
					admin.Post("/functions", s.handleCreateFunction)
					admin.Patch("/functions/{id}", s.handleUpdateFunction)
					admin.Delete("/functions/{id}", s.handleDeleteFunction)
					admin.Post("/sales/{id}/void", s.handleVoidSale)
					admin.Patch("/sales/{id}/details", s.handleUpdateSaleDetails)
					admin.Get("/functions/{id}/door-devices", s.handleDoorDevices)
					admin.Post("/tickets/{id}/void", s.handleVoidTicket)
					admin.Post("/sales/{id}/void-ticket", s.handleVoidOneTicket)
					admin.Post("/sales/{id}/refunds", s.handleCreateRefund)
					admin.Get("/reports/attendance", s.handleAttendanceReport)
					admin.Get("/reports/attention", s.handleAttention)
					admin.Get("/reports/direccion", s.handleDireccion)
					admin.Get("/reports/functions-summary", s.handleFunctionsSummary)
					admin.Get("/reports/seasons", s.handleSeasonsOverview)
					admin.Get("/reports/sellers", s.handleSellersWithSales)
					admin.Get("/reports/sales-timeline", s.handleSalesTimeline)
					admin.Post("/settlements", s.handleCreateSettlement)
					admin.Get("/settlements/{sellerId}/detail", s.handleSellerDetail)
					admin.Post("/settlements/{sellerId}/remind", s.handleRemindSeller)
					admin.Post("/settlements/remind-all", s.handleRemindAll)
				})
			})
		})

		// Cualquier ruta /api/* desconocida responde JSON, no el index.html
		// del frontend: un 404 en HTML rompe el cliente silenciosamente.
		api.NotFound(func(w http.ResponseWriter, r *http.Request) {
			httpx.Error(w, http.StatusNotFound, httpx.CodeNotFound, "Ese endpoint no existe.")
		})
		api.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			httpx.Error(w, http.StatusMethodNotAllowed, httpx.CodeNotFound, "Metodo no permitido para este endpoint.")
		})
	})

	// El sitio publico y la app, embebidos en el binario.
	s.mountSite(r)

	return r
}

// org es la organizacion de la sesion (C17 §A.2): el parametro que acota cada
// consulta a la base. Sin sesion vale 0 y no coincide con nada: fallar es
// cerrado.
func (s *Server) org(ctx context.Context) int64 { return auth.OrgFrom(ctx) }
