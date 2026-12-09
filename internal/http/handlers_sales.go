package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oklog/ulid/v2"

	"github.com/ale-hts/acapelius/internal/auth"
	"github.com/ale-hts/acapelius/internal/db/sqlcgen"
	"github.com/ale-hts/acapelius/internal/domain"
	"github.com/ale-hts/acapelius/internal/httpx"
	"github.com/ale-hts/acapelius/internal/mail"
)

type createSaleRequest struct {
	FunctionID int64  `json:"function_id"`
	BuyerName  string `json:"buyer_name"`
	BuyerEmail string `json:"buyer_email"`
	BuyerPhone string `json:"buyer_phone"`
	Quantity   int32  `json:"quantity"`
	IsComp     bool   `json:"is_comp"`
	Notes      string `json:"notes"`
	// OverCapacity: vender con la funcion agotada (C21). Solo direccion.
	OverCapacity bool `json:"over_capacity"`
	// Discounted: cuantas de Quantity van con 50%. La corista usa las que le
	// dio direccion; direccion vende las que quiera.
	Discounted int32 `json:"discounted"`
}

// Estados de envio de email que reporta la API al crear/reenviar.
const (
	emailStatusSent   = "sent"
	emailStatusFailed = "failed"
	emailStatusNone   = "none" // la venta no tiene email
	// En la demo no sale ningun mail: la app muestra la entrada en pantalla
	// donde diria "enviada" (C17 §C).
	emailStatusPreview = "preview"
)

type saleResponse struct {
	Sale        sqlcgen.Sale     `json:"sale"`
	Tickets     []sqlcgen.Ticket `json:"tickets"`
	PublicURL   string           `json:"public_url"`
	EmailStatus string           `json:"email_status"`
}

func (s *Server) publicSaleURL(code string) string {
	return s.cfg.BaseURL + "/e/" + code
}

func optionalText(v string) *string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func (s *Server) handleCreateSale(w http.ResponseWriter, r *http.Request) {
	var req createSaleRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}

	user := auth.MustUserFrom(r.Context())

	// Las cortesias las emite solo el admin (spec §3).
	if req.IsComp && user.Role != domain.RoleAdmin {
		httpx.Error(w, http.StatusForbidden, httpx.CodeForbidden, "Las cortesias las emite la direccion.")
		return
	}

	if req.OverCapacity && user.Role != domain.RoleAdmin {
		httpx.Error(w, http.StatusForbidden, httpx.CodeForbidden, "Vender sobre cupo es de la direccion.")
		return
	}

	req.BuyerName = strings.TrimSpace(req.BuyerName)
	req.BuyerEmail = domain.NormalizeEmail(req.BuyerEmail)
	if err := domain.ValidateNewSale(req.BuyerName, req.BuyerEmail, req.Quantity); err != nil {
		if !mapDomainError(w, err) {
			httpx.Internal(w, r, err)
		}
		return
	}
	if err := domain.ValidateDiscounted(req.Quantity, req.Discounted, req.IsComp); err != nil {
		mapDomainError(w, err)
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback tras commit es un no-op

	q := s.queries.WithTx(tx)

	// El lock sobre la funcion serializa las validaciones de cupo: dos ventas
	// concurrentes no pueden pasar el chequeo a la vez (spec §4).
	function, err := q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: req.FunctionID, OrganizationID: s.org(ctx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrFunctionNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	active, err := q.CountActiveTickets(ctx, sqlcgen.CountActiveTicketsParams{FunctionID: req.FunctionID, OrganizationID: s.org(ctx)})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	entra := domain.FitsCapacity(function.Capacity, active, req.Quantity)
	if !entra && !req.OverCapacity {
		remaining := int64(function.Capacity) - active
		if remaining < 0 {
			remaining = 0
		}
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
			fmt.Sprintf("No queda cupo suficiente: quedan %d entradas.", remaining))
		return
	}

	before, err := s.lugares(ctx, q, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	// Cupo personal en modo estricto (C8): una corista solo vende lo que
	// direccion le asigno para esta funcion. El admin vende sin cupo personal
	// y las cortesias no consumen cupo (ya validaron capacity). Corre dentro
	// de la misma transaccion con la funcion lockeada: dos ventas
	// concurrentes de la misma corista no pueden superar su cupo.
	if !req.IsComp && user.Role != domain.RoleAdmin {
		if !s.checkAllocation(w, r, q, user.ID, req.FunctionID, req.Quantity-req.Discounted, req.Discounted) {
			return
		}
	}

	sale, err := q.CreateSale(ctx, sqlcgen.CreateSaleParams{
		OrganizationID: s.org(ctx),
		FunctionID:     req.FunctionID,
		SellerID:       user.ID,
		Code:           ulid.Make().String(),
		BuyerName:      req.BuyerName,
		BuyerEmail:     optionalText(req.BuyerEmail),
		BuyerPhone:     optionalText(req.BuyerPhone),
		Quantity:       req.Quantity,
		AmountCents:    domain.SaleAmount(function.PriceCents, req.Quantity, req.Discounted, req.IsComp),
		IsComp:         req.IsComp,
		Notes:          optionalText(req.Notes),
		OverCapacity:   req.OverCapacity,
		DiscountedQty:  req.Discounted,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	tickets, err := createTickets(ctx, q, sale.ID, req.Quantity, req.Discounted)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	// Sobre cupo es para cuando no entra: si hay lugar, se vende normal y no
	// queda una venta marcada de mas.
	if !s.respetaElReparto(w, r, q, function, before, entra, req.OverCapacity,
		"Todavía hay cupo para esta venta: hacela normal, sin sobre cupo.") {
		return
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}

	// El email va despues del commit: un fallo de envio no anula la venta,
	// queda registrado y se puede reenviar.
	emailStatus := emailStatusNone
	if sale.BuyerEmail != nil {
		emailStatus = s.sendTicketEmail(ctx, sale, function, tickets)
	}

	httpx.JSON(w, http.StatusCreated, saleResponse{
		Sale:        sale,
		Tickets:     tickets,
		PublicURL:   s.publicSaleURL(sale.Code),
		EmailStatus: emailStatus,
	})
}

// respetaElReparto: con las entradas ya creadas (en la transaccion), frena la
// venta que se come lugares que el reparto le dio a las coristas. Si no, la
// corista despues va a vender su cupo y no tiene donde. Una venta contra el
// propio cupo no cambia lo comprometido, asi que esto en la practica frena a
// direccion. `entra` dice si habia lugar fisico: sobre cupo solo vale cuando
// no entra de ninguna de las dos formas. Si responde false ya escribio el
// error y el rollback del defer descarta la venta.
func (s *Server) respetaElReparto(w http.ResponseWriter, r *http.Request, q *sqlcgen.Queries, function sqlcgen.Function, before domain.Seats, entra, overCapacity bool, hayCupo string) bool {
	after, err := s.lugares(r.Context(), q, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return false
	}
	tomaRepartidas := domain.Worsens(before, after)
	if overCapacity && entra && !tomaRepartidas {
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict, hayCupo)
		return false
	}
	if tomaRepartidas && !overCapacity {
		libres := max(before.Capacity-before.Committed(), 0)
		httpx.Error(w, http.StatusConflict, httpx.CodeNoCapacity,
			fmt.Sprintf("Quedan %d lugares libres: el resto ya está repartido entre las coristas. Ampliá el cupo de la función o bajá alguna asignación.", libres))
		return false
	}
	return true
}

// createTickets crea las entradas de una venta: primero las comunes y al final
// las discounted con 50%, asi la entrada del chico queda ultima.
func createTickets(ctx context.Context, q *sqlcgen.Queries, saleID int64, quantity, discounted int32) ([]sqlcgen.Ticket, error) {
	tickets := make([]sqlcgen.Ticket, 0, quantity)
	for i := range quantity {
		ticket, err := q.CreateTicket(ctx, sqlcgen.CreateTicketParams{
			SaleID:     saleID,
			Code:       ulid.Make().String(),
			Discounted: i >= quantity-discounted,
		})
		if err != nil {
			return nil, err
		}
		tickets = append(tickets, ticket)
	}
	return tickets, nil
}

// checkAllocation valida el cupo personal de una corista (C8) para sumar
// regular entradas comunes y discounted con 50% en la funcion. Cada tipo
// gasta su propio cupo: las de 50% son solo las que le dio direccion. Corre
// dentro de la transaccion con la funcion lockeada. Si no entra, ya respondio
// y devuelve false.
func (s *Server) checkAllocation(w http.ResponseWriter, r *http.Request, q *sqlcgen.Queries, userID, functionID int64, regular, discounted int32) bool {
	ctx := r.Context()
	allocation, err := q.GetAllocationQty(ctx, sqlcgen.GetAllocationQtyParams{
		OrganizationID: s.org(ctx),
		UserID:         userID,
		FunctionID:     functionID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, http.StatusConflict, httpx.CodeNoAllocation,
				"No tenés cupo asignado para esta función. Pedile a dirección que te asigne entradas.")
			return false
		}
		httpx.Internal(w, r, err)
		return false
	}
	sold, err := q.SoldBySellerInFunction(ctx, sqlcgen.SoldBySellerInFunctionParams{
		OrganizationID: s.org(ctx),
		SellerID:       userID,
		FunctionID:     functionID,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return false
	}
	if sold.Regular+int64(regular) > int64(allocation.Quantity) {
		remaining := max(int64(allocation.Quantity)-sold.Regular, 0)
		httpx.Error(w, http.StatusConflict, httpx.CodeAllocationExceeded,
			fmt.Sprintf("Llegaste a tu cupo: te quedan %d de %d asignadas. Si necesitás más, pedile a Eli.", remaining, allocation.Quantity))
		return false
	}
	if sold.Discounted+int64(discounted) > int64(allocation.Discounted) {
		remaining := max(int64(allocation.Discounted)-sold.Discounted, 0)
		msg := "No tenés entradas con 50% para esta función: te las da dirección."
		if allocation.Discounted > 0 {
			msg = fmt.Sprintf("Te quedan %d con 50%% de las %d que te dio dirección.", remaining, allocation.Discounted)
		}
		httpx.Error(w, http.StatusConflict, httpx.CodeAllocationExceeded, msg)
		return false
	}
	return true
}

type addTicketsRequest struct {
	Quantity int32 `json:"quantity"`
	// OverCapacity: sumar con la funcion agotada. Solo direccion, como al
	// vender.
	OverCapacity bool `json:"over_capacity"`
	// Discounted: cuantas de las que se suman van con 50%, como al vender.
	Discounted int32 `json:"discounted"`
}

// handleAddTickets: POST /api/sales/{id}/tickets — la persona viene con
// alguien mas. Se le suman entradas a la misma venta en vez de hacerle otra:
// sigue con un solo link, un solo mail y una sola cuenta de lo que debe. Las
// nuevas van al precio de hoy y con los mismos controles que una venta (cupo
// de la funcion y, para la corista, su cupo personal). Lo cobrado no se toca:
// si estaba paga, pasa a deber lo de las nuevas. La corista suma solo a sus
// ventas; direccion, a cualquiera.
func (s *Server) handleAddTickets(w http.ResponseWriter, r *http.Request) {
	var req addTicketsRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Quantity <= 0 {
		mapDomainError(w, domain.ErrQuantityInvalid)
		return
	}

	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	if err := domain.ValidateDiscounted(req.Quantity, req.Discounted, sale.IsComp); err != nil {
		mapDomainError(w, err)
		return
	}
	user := auth.MustUserFrom(r.Context())
	if req.OverCapacity && user.Role != domain.RoleAdmin {
		httpx.Error(w, http.StatusForbidden, httpx.CodeForbidden, "Vender sobre cupo es de la direccion.")
		return
	}

	ctx := r.Context()
	org := s.org(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	// El lock de la funcion serializa con las ventas y con otras sumas; la
	// venta se vuelve a leer adentro por si la anularon o la movieron recien.
	function, err := q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: sale.FunctionID, OrganizationID: org})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if sale, err = q.GetSale(ctx, sqlcgen.GetSaleParams{ID: sale.ID, OrganizationID: org}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	if sale.FunctionID != function.ID {
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict, "La venta cambió de función recién: volvé a abrirla.")
		return
	}
	if function.StartsAt.Before(time.Now().Add(-3 * time.Hour)) {
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict, "Esa función ya pasó: no se le pueden sumar entradas.")
		return
	}

	active, err := q.CountActiveTickets(ctx, sqlcgen.CountActiveTicketsParams{FunctionID: function.ID, OrganizationID: org})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	entra := domain.FitsCapacity(function.Capacity, active, req.Quantity)
	if !entra && !req.OverCapacity {
		remaining := int64(function.Capacity) - active
		if remaining < 0 {
			remaining = 0
		}
		httpx.Error(w, http.StatusConflict, httpx.CodeNoCapacity,
			fmt.Sprintf("No queda cupo suficiente: quedan %d entradas.", remaining))
		return
	}

	before, err := s.lugares(ctx, q, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	// La corista gasta su cupo, como al vender. Direccion suma sin cupo
	// personal, tambien a la venta de una corista.
	if !sale.IsComp && user.Role != domain.RoleAdmin {
		if !s.checkAllocation(w, r, q, user.ID, function.ID, req.Quantity-req.Discounted, req.Discounted) {
			return
		}
	}

	if _, err := q.AddTicketsToSale(ctx, sqlcgen.AddTicketsToSaleParams{
		Added:           req.Quantity,
		AddedDiscounted: req.Discounted,
		AddedCents:      domain.SaleAmount(function.PriceCents, req.Quantity, req.Discounted, sale.IsComp),
		OverCapacity:    req.OverCapacity,
		ID:              sale.ID,
		OrganizationID:  org,
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if _, err := createTickets(ctx, q, sale.ID, req.Quantity, req.Discounted); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if !s.respetaElReparto(w, r, q, function, before, entra, req.OverCapacity,
		"Todavía hay cupo: sumalas normal, sin sobre cupo.") {
		return
	}
	// Si estaba paga, ahora debe lo de las nuevas.
	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	tickets, err := q.ListTicketsBySale(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}

	// El mail va despues del commit, con todas las entradas juntas.
	emailStatus := emailStatusNone
	if updated.BuyerEmail != nil {
		emailStatus = s.sendTicketEmailAviso(ctx, updated, function, tickets, emailAviso{Added: int(req.Quantity)})
	}
	httpx.JSON(w, http.StatusOK, saleResponse{
		Sale:        updated,
		Tickets:     tickets,
		PublicURL:   s.publicSaleURL(updated.Code),
		EmailStatus: emailStatus,
	})
}

// sendTicketEmail compone y manda el email de la entrada, y registra el
// resultado en email_sends. Nunca devuelve error: reporta el estado.
func (s *Server) sendTicketEmail(ctx context.Context, sale sqlcgen.Sale, function sqlcgen.Function, tickets []sqlcgen.Ticket) string {
	return s.sendTicketEmailAviso(ctx, sale, function, tickets, emailAviso{})
}

// emailAviso es lo que cambio en una compra que ya tenia mail, para que el
// nuevo arranque avisandolo.
type emailAviso struct {
	// Previous: la fecha que tenia antes de pasarla a otra funcion.
	Previous *time.Time
	// Added: cuantas entradas se le sumaron.
	Added int
}

// sendTicketEmailAviso es sendTicketEmail con un aviso arriba (cambio de
// funcion o entradas sumadas). Los QR que ya tenia no cambian.
func (s *Server) sendTicketEmailAviso(ctx context.Context, sale sqlcgen.Sale, function sqlcgen.Function, tickets []sqlcgen.Ticket, aviso emailAviso) string {
	codes := make([]string, 0, len(tickets))
	discounted := make([]bool, 0, len(tickets))
	for _, t := range tickets {
		if t.Status != string(domain.TicketVoid) {
			codes = append(codes, t.Code)
			discounted = append(discounted, t.Discounted)
		}
	}

	functionName := ""
	if function.Name != nil {
		functionName = *function.Name
	}

	// El nombre de quien vendio va en el detalle. Si no se encuentra, el mail
	// sale igual sin esa fila.
	sellerName := ""
	if seller, err := s.queries.GetUserByID(ctx, sqlcgen.GetUserByIDParams{ID: sale.SellerID, OrganizationID: s.org(ctx)}); err == nil {
		sellerName = seller.Name
	}
	method, phone := "", ""
	if sale.PaymentMethod != nil {
		method = *sale.PaymentMethod
	}
	if sale.BuyerPhone != nil {
		phone = *sale.BuyerPhone
	}

	msg, err := mail.ComposeTicketEmail(mail.TicketEmailData{
		SaleCode:         sale.Code,
		PriceCents:       function.PriceCents,
		AmountCents:      sale.AmountCents,
		PaidCents:        sale.PaidCents,
		PaymentMethod:    method,
		SellerName:       sellerName,
		BuyerPhone:       phone,
		PreviousStartsAt: aviso.Previous,
		Added:            aviso.Added,
		Address:          deref(function.Address),
		MapsURL:          deref(function.MapsUrl),
		BuyerName:        sale.BuyerName,
		BuyerEmail:       *sale.BuyerEmail,
		FunctionName:     functionName,
		Venue:            function.Venue,
		StartsAt:         function.StartsAt,
		Quantity:         len(codes),
		IsComp:           sale.IsComp,
		PublicURL:        s.publicSaleURL(sale.Code),
		TicketCodes:      codes,
		TicketDiscounted: discounted,
		BaseURL:          s.cfg.BaseURL,
	}, s.signer.PNG)

	status := emailStatusSent
	var sendErr *string
	if auth.IsDemo(ctx) {
		status = emailStatusPreview
	} else if err == nil {
		sendCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		err = s.mailer.Send(sendCtx, msg)
	}
	if err != nil {
		status = emailStatusFailed
		msg := err.Error()
		sendErr = &msg
		slog.ErrorContext(ctx, "fallo el envio del email de la entrada",
			"sale_id", sale.ID, "driver", s.mailer.Name(), "error", err)
	}

	if _, recErr := s.queries.RecordEmailSend(ctx, sqlcgen.RecordEmailSendParams{
		SaleID:    sale.ID,
		Recipient: *sale.BuyerEmail,
		Status:    status,
		Error:     sendErr,
	}); recErr != nil {
		slog.ErrorContext(ctx, "no se pudo registrar el envio de email", "sale_id", sale.ID, "error", recErr)
	}
	return status
}

// saleListItem es la fila del listado con last_email_at ya como puntero y el
// estado de entrega resuelto.
type saleListItem struct {
	sqlcgen.ListSalesPageRow
	LastEmailAt *time.Time `json:"last_email_at"`
	// sent | failed | none. "Abierta" no existe: sin webhook de Resend no hay
	// forma de saber si el comprador abrio el mail, y un cuarto estado que la
	// app no puede distinguir seria decorativo (spec C15 §4.2 lo contempla).
	Delivery string `json:"delivery"`
}

// entrega traduce el ultimo intento de envio al estado que muestra la columna.
func entrega(row sqlcgen.ListSalesPageRow) string {
	if row.BuyerEmail == nil || *row.BuyerEmail == "" {
		return "none"
	}
	switch row.LastEmailStatus {
	case emailStatusSent:
		return "sent"
	case emailStatusFailed:
		return "failed"
	case emailStatusPreview:
		return "preview"
	default:
		// Tiene email pero nunca se intento: pasa con ventas cargadas antes de
		// que existiera el envio. Se muestra como no enviada.
		return "failed"
	}
}

// functionTotals son los subtotales del encabezado de un bloque.
type functionTotals struct {
	FunctionID   int64 `json:"function_id"`
	Sales        int64 `json:"sales"`
	Tickets      int64 `json:"tickets"`
	PaidCents    int64 `json:"paid_cents"`
	PendingCents int64 `json:"pending_cents"`
}

type listSalesResponse struct {
	Sales []saleListItem `json:"sales"`
	// Summary ignora el filtro de estado: alimenta los contadores de los chips.
	Summary sqlcgen.SalesSummaryRow `json:"summary"`
	// Filtered lo respeta: es lo que muestra la franja de arriba.
	Filtered   sqlcgen.SalesFilteredSummaryRow `json:"filtered"`
	Totals     []functionTotals                `json:"function_totals"`
	NextCursor string                          `json:"next_cursor,omitempty"`
}

// Paginado del listado (C3). 50 filas por pagina alcanza para scrollear
// fluido; el cursor keyset mantiene los grupos por funcion contiguos.
const salesPageSize = 50

// encodeSalesCursor / decodeSalesCursor: keyset (past_rank, fn_rank, sale_id),
// las mismas tres claves que ordenan la consulta.
func encodeSalesCursor(past int32, rank float64, id int64) string {
	return fmt.Sprintf("v2:%d:%g:%d", past, rank, id)
}

func decodeSalesCursor(raw string) (past *int32, rank pgtype.Float8, id *int64, ok bool) {
	if raw == "" {
		return nil, pgtype.Float8{}, nil, true
	}
	var p int32
	var r float64
	var saleID int64
	if _, err := fmt.Sscanf(raw, "v2:%d:%g:%d", &p, &r, &saleID); err != nil {
		return nil, pgtype.Float8{}, nil, false
	}
	return &p, pgtype.Float8{Float64: r, Valid: true}, &saleID, true
}

// escapeLike neutraliza los comodines de LIKE en la busqueda del usuario.
func escapeLike(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return q
}

// handleListSales: listado escalable (C3) — q busca por comprador y por
// corista (sin distinguir mayusculas ni acentos), status filtra
// pending|paid|comp, y la respuesta trae el resumen del alcance y el cursor
// de la pagina siguiente.
func (s *Server) handleListSales(w http.ResponseWriter, r *http.Request) {
	user := auth.MustUserFrom(r.Context())
	query := r.URL.Query()

	var sellerID *int64
	// La corista solo ve lo suyo; el admin ve todo, o lo suyo con ?mine=1.
	if user.Role != domain.RoleAdmin || query.Get("mine") == "1" {
		sellerID = &user.ID
	} else if raw := query.Get("seller_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, httpx.CodeBadRequest, "seller_id tiene que ser un numero.")
			return
		}
		sellerID = &id
	}

	var functionID *int64
	if raw := query.Get("function_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, httpx.CodeBadRequest, "function_id tiene que ser un numero.")
			return
		}
		if !s.funcionExiste(w, r, id) {
			return
		}
		functionID = &id
	}

	// El listado vive dentro de una temporada. Sin season_id se usa la que
	// esta en curso: es lo que espera quien entra sin elegir nada.
	seasonID, ok := s.seasonDelListado(w, r)
	if !ok {
		return
	}

	var status *string
	switch raw := query.Get("status"); raw {
	case "":
	case "pending", "paid", "comp", "void":
		status = &raw
	default:
		httpx.Error(w, http.StatusBadRequest, httpx.CodeBadRequest, "status tiene que ser pending, paid, comp o void.")
		return
	}

	var q *string
	if raw := strings.TrimSpace(query.Get("q")); raw != "" {
		escaped := escapeLike(raw)
		q = &escaped
	}

	cursorPast, cursorRank, cursorID, ok := decodeSalesCursor(query.Get("cursor"))
	if !ok {
		httpx.Error(w, http.StatusBadRequest, httpx.CodeBadRequest, "cursor invalido.")
		return
	}

	ctx := r.Context()
	rows, err := s.queries.ListSalesPage(ctx, sqlcgen.ListSalesPageParams{
		OrganizationID: s.org(ctx),
		SeasonID:       seasonID,
		SellerID:       sellerID,
		FunctionID:     functionID,
		Status:         status,
		Q:              q,
		CursorPast:     cursorPast,
		CursorRank:     cursorRank,
		CursorID:       cursorID,
		PageSize:       salesPageSize,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	summary, err := s.queries.SalesSummary(ctx, sqlcgen.SalesSummaryParams{
		OrganizationID: s.org(ctx),
		SeasonID:       seasonID,
		SellerID:       sellerID,
		FunctionID:     functionID,
		Q:              q,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	filtered, err := s.queries.SalesFilteredSummary(ctx, sqlcgen.SalesFilteredSummaryParams{
		OrganizationID: s.org(ctx),
		SeasonID:       seasonID,
		SellerID:       sellerID,
		FunctionID:     functionID,
		Status:         status,
		Q:              q,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	totales, err := s.queries.SalesFunctionTotals(ctx, sqlcgen.SalesFunctionTotalsParams{
		OrganizationID: s.org(ctx),
		SeasonID:       seasonID,
		SellerID:       sellerID,
		FunctionID:     functionID,
		Status:         status,
		Q:              q,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	items := make([]saleListItem, 0, len(rows))
	for _, row := range rows {
		item := saleListItem{ListSalesPageRow: row, Delivery: entrega(row)}
		if row.LastEmailAt.Year() > 1 {
			at := row.LastEmailAt
			item.LastEmailAt = &at
		}
		items = append(items, item)
	}

	porFuncion := make([]functionTotals, 0, len(totales))
	for _, t := range totales {
		porFuncion = append(porFuncion, functionTotals{
			FunctionID:   t.FunctionID,
			Sales:        t.Sales,
			Tickets:      t.Tickets,
			PaidCents:    t.PaidCents,
			PendingCents: t.PendingCents,
		})
	}

	resp := listSalesResponse{
		Sales:    items,
		Summary:  summary,
		Filtered: filtered,
		Totals:   porFuncion,
	}
	if len(rows) == salesPageSize {
		last := rows[len(rows)-1]
		resp.NextCursor = encodeSalesCursor(last.PastRank, last.FnRank, last.ID)
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// loadOwnedSale carga una venta y verifica que el usuario pueda operarla:
// la vendedora si es suya, el admin siempre. Escribe la respuesta de error y
// devuelve ok=false si no se puede seguir.
func (s *Server) loadOwnedSale(w http.ResponseWriter, r *http.Request) (sqlcgen.Sale, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrSaleNotFound)
		return sqlcgen.Sale{}, false
	}

	sale, err := s.queries.GetSale(r.Context(), sqlcgen.GetSaleParams{ID: id, OrganizationID: s.org(r.Context())})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrSaleNotFound)
			return sqlcgen.Sale{}, false
		}
		httpx.Internal(w, r, err)
		return sqlcgen.Sale{}, false
	}

	user := auth.MustUserFrom(r.Context())
	if user.Role != domain.RoleAdmin && sale.SellerID != user.ID {
		mapDomainError(w, domain.ErrNotYourSale)
		return sqlcgen.Sale{}, false
	}
	return sale, true
}

type updateSalePaymentRequest struct {
	PaymentStatus string `json:"payment_status"`
	PaymentMethod string `json:"payment_method"`
}

func (s *Server) handleUpdateSalePayment(w http.ResponseWriter, r *http.Request) {
	var req updateSalePaymentRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}

	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}

	method, err := domain.ValidatePaymentChange(sale.IsComp,
		domain.PaymentStatus(req.PaymentStatus), domain.PaymentMethod(req.PaymentMethod))
	if err != nil {
		mapDomainError(w, err)
		return
	}

	// El atajo de siempre, ahora escrito en el historial: "marcar pagó" es un
	// cobro por lo que falte, y "volver a pendiente" borra los cobros de esa
	// venta. Asi los dos botones de la hoja siguen andando igual y dejan
	// rastro, sin un camino paralelo que pudiera desincronizar el cache.
	ctx := r.Context()
	user := auth.MustUserFrom(ctx)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	if domain.PaymentStatus(req.PaymentStatus) == domain.PaymentPaid {
		falta := sale.AmountCents - sale.PaidCents
		if falta <= 0 {
			httpx.Error(w, http.StatusConflict, httpx.CodeConflict, "Esa venta ya está cobrada entera.")
			return
		}
		if _, err := q.CreateSalePayment(ctx, sqlcgen.CreateSalePaymentParams{
			SaleID: sale.ID, AmountCents: falta, Method: *method, UserID: user.ID,
		}); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	} else {
		if err := q.DeleteSalePayments(ctx, sale.ID); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	}

	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]sqlcgen.Sale{"sale": updated})
}

// ============================================================================
// Cobros parciales
// ============================================================================

type createPaymentRequest struct {
	AmountCents int64  `json:"amount_cents"`
	Method      string `json:"method"`
}

type paymentsResponse struct {
	Sale     sqlcgen.Sale                  `json:"sale"`
	Payments []sqlcgen.ListSalePaymentsRow `json:"payments"`
}

// salePaymentsResponse arma la respuesta comun a alta y baja de cobros: la
// venta ya recalculada y su historial.
func (s *Server) salePaymentsResponse(w http.ResponseWriter, r *http.Request, sale sqlcgen.Sale) {
	payments, err := s.queries.ListSalePayments(r.Context(), sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, paymentsResponse{Sale: sale, Payments: payments})
}

// handleListSalePayments: GET /api/sales/{id}/payments — el historial de
// cobros de una venta. Lo ve la corista de esa venta y dirección.
func (s *Server) handleListSalePayments(w http.ResponseWriter, r *http.Request) {
	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	s.salePaymentsResponse(w, r, sale)
}

// handleCreateSalePayment: POST /api/sales/{id}/payments — registra un cobro,
// total o parcial. El cache de la venta (paid_cents, payment_status y el
// metodo del ultimo cobro) se recalcula entero en la misma transaccion.
func (s *Server) handleCreateSalePayment(w http.ResponseWriter, r *http.Request) {
	var req createPaymentRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}

	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	if err := domain.ValidateSalePayment(sale.IsComp, req.AmountCents,
		sale.AmountCents-sale.PaidCents, domain.PaymentMethod(req.Method)); err != nil {
		mapDomainError(w, err)
		return
	}

	ctx := r.Context()
	user := auth.MustUserFrom(ctx)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	if _, err := q.CreateSalePayment(ctx, sqlcgen.CreateSalePaymentParams{
		SaleID: sale.ID, AmountCents: req.AmountCents, Method: req.Method, UserID: user.ID,
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	s.salePaymentsResponse(w, r, updated)
}

// handleDeleteSalePayment: DELETE /api/sales/{id}/payments/{paymentID} — para
// corregir un cobro mal cargado. Borra ese cobro y recalcula la venta.
func (s *Server) handleDeleteSalePayment(w http.ResponseWriter, r *http.Request) {
	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	paymentID, err := strconv.ParseInt(chi.URLParam(r, "paymentID"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrPaymentNotFound)
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	if _, err := q.DeleteSalePayment(ctx, sqlcgen.DeleteSalePaymentParams{
		ID: paymentID, SaleID: sale.ID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrPaymentNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}
	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	// Quitar el cobro y dejar la devolucion: lo cobrado quedaria negativo.
	if updated.PaidCents < 0 {
		mapDomainError(w, domain.ErrPaymentNegative)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	s.salePaymentsResponse(w, r, updated)
}

func (s *Server) handleResendEmail(w http.ResponseWriter, r *http.Request) {
	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	if sale.BuyerEmail == nil {
		mapDomainError(w, domain.ErrBuyerEmailMissing)
		return
	}

	function, err := s.queries.GetFunction(r.Context(), sqlcgen.GetFunctionParams{ID: sale.FunctionID, OrganizationID: s.org(r.Context())})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	tickets, err := s.queries.ListTicketsBySale(r.Context(), sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	status := s.sendTicketEmail(r.Context(), sale, function, tickets)
	httpx.JSON(w, http.StatusOK, map[string]string{"email_status": status})
}

func (s *Server) handleVoidSale(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrSaleNotFound)
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := s.queries.WithTx(tx)

	sale, err := q.GetSale(ctx, sqlcgen.GetSaleParams{ID: id, OrganizationID: s.org(ctx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrSaleNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	// Anular dos veces es un no-op, no un error.
	if sale.VoidedAt == nil {
		checkedIn, err := q.CountTicketsBySaleAndStatus(ctx, sqlcgen.CountTicketsBySaleAndStatusParams{
			SaleID: sale.ID,
			Status: string(domain.TicketCheckedIn),
		})
		if err != nil {
			httpx.Internal(w, r, err)
			return
		}
		if checkedIn > 0 {
			mapDomainError(w, domain.ErrTicketCheckedIn)
			return
		}
		// Con plata cobrada tampoco: anularla dejaría un cobro sin venta.
		// Primero se quita el cobro (y se devuelve la plata), después se anula.
		if sale.PaidCents > 0 {
			httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
				"Ya tiene cobros: quitalos antes de anular la venta.")
			return
		}

		if err := q.VoidTicketsOfSale(ctx, sale.ID); err != nil {
			httpx.Internal(w, r, err)
			return
		}
		if sale, err = q.VoidSale(ctx, sqlcgen.VoidSaleParams{ID: sale.ID, OrganizationID: s.org(ctx)}); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]sqlcgen.Sale{"sale": sale})
}

func (s *Server) handleVoidTicket(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrTicketNotFound)
		return
	}

	ticket, err := s.queries.GetTicket(r.Context(), sqlcgen.GetTicketParams{ID: id, OrganizationID: s.org(r.Context())})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrTicketNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	switch domain.TicketStatus(ticket.Status) {
	case domain.TicketCheckedIn:
		mapDomainError(w, domain.ErrTicketCheckedIn)
		return
	case domain.TicketVoid:
		// Idempotente.
	case domain.TicketIssued:
		if ticket, err = s.queries.VoidTicket(r.Context(), sqlcgen.VoidTicketParams{ID: ticket.ID, OrganizationID: s.org(r.Context())}); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]sqlcgen.Ticket{"ticket": ticket})
}

// ============================================================================
// Anular una entrada suelta y devolver la plata (solo direccion)
// ============================================================================

type voidOneTicketRequest struct {
	// Discounted: si se anula una con 50% o una comun. Se anula la ultima de
	// ese tipo que todavia no ingreso.
	Discounted bool `json:"discounted"`
}

// handleVoidOneTicket: POST /api/sales/{id}/void-ticket — alguien de la venta
// no viene. La venta pasa a tener una entrada menos y baja su monto en lo que
// valia esa; si ya estaba paga, queda plata para devolver (refund_cents). El
// QR de esa entrada deja de servir en la puerta y el lugar vuelve al cupo de
// la corista. Si es la ultima que queda, se anula la venta entera.
func (s *Server) handleVoidOneTicket(w http.ResponseWriter, r *http.Request) {
	var req voidOneTicketRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	org := s.org(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	// El lock de la funcion serializa con las ventas, la puerta y otras
	// anulaciones; la venta se vuelve a leer adentro.
	if _, err := q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: sale.FunctionID, OrganizationID: org}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if sale, err = q.GetSale(ctx, sqlcgen.GetSaleParams{ID: sale.ID, OrganizationID: org}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	tickets, err := q.ListTicketsBySale(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	var vivas int
	var elegida *sqlcgen.Ticket
	for i := range tickets {
		t := &tickets[i]
		if domain.TicketStatus(t.Status) == domain.TicketVoid {
			continue
		}
		vivas++
		if domain.TicketStatus(t.Status) == domain.TicketIssued && t.Discounted == req.Discounted {
			elegida = t
		}
	}
	if vivas <= 1 {
		mapDomainError(w, domain.ErrLastTicket)
		return
	}
	if elegida == nil {
		mapDomainError(w, domain.ErrNoTicketToVoid)
		return
	}

	share := domain.TicketShare(sale.AmountCents, sale.Quantity, sale.DiscountedQty, elegida.Discounted)
	if _, err := q.VoidTicket(ctx, sqlcgen.VoidTicketParams{ID: elegida.ID, OrganizationID: org}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if _, err := q.RemoveTicketFromSale(ctx, sqlcgen.RemoveTicketFromSaleParams{
		Discounted: elegida.Discounted, ShareCents: share, ID: sale.ID, OrganizationID: org,
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"sale":         updated,
		"refund_cents": max(updated.PaidCents-updated.AmountCents, 0),
	})
}

type createRefundRequest struct {
	AmountCents int64  `json:"amount_cents"`
	Method      string `json:"method"`
}

// handleCreateRefund: POST /api/sales/{id}/refunds — registra que al
// comprador se le devolvio lo que pago de mas (despues de anular una
// entrada). Queda como un cobro negativo: lo cobrado de la venta, y con eso
// la rendicion de la corista, baja solo.
func (s *Server) handleCreateRefund(w http.ResponseWriter, r *http.Request) {
	var req createRefundRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	sale, ok := s.loadOwnedSale(w, r)
	if !ok {
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	if err := domain.ValidateRefund(req.AmountCents, sale.PaidCents-sale.AmountCents, domain.PaymentMethod(req.Method)); err != nil {
		mapDomainError(w, err)
		return
	}

	ctx := r.Context()
	user := auth.MustUserFrom(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	if _, err := q.CreateSalePayment(ctx, sqlcgen.CreateSalePaymentParams{
		SaleID: sale.ID, AmountCents: -req.AmountCents, Method: req.Method, UserID: user.ID,
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	updated, err := q.RecalcSalePayment(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	s.salePaymentsResponse(w, r, updated)
}

// Helpers del cursor para el export, que arma sus propias paginas.
func ptrInt32(v int32) *int32 { return &v }
func ptrInt64(v int64) *int64 { return &v }

func float8(v float64) pgtype.Float8 { return pgtype.Float8{Float64: v, Valid: true} }

func pgtypeFloat8Null() pgtype.Float8 { return pgtype.Float8{} }

// seasonDelListado resuelve la temporada de una consulta de ventas: la que
// venga en ?season_id=, o la que este en curso. Devuelve nil solo si no hay
// ninguna temporada cargada, y ahi el listado sale vacio, que es la verdad.
func (s *Server) seasonDelListado(w http.ResponseWriter, r *http.Request) (*int64, bool) {
	if raw := r.URL.Query().Get("season_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, httpx.CodeBadRequest, "season_id tiene que ser un numero.")
			return nil, false
		}
		if !s.temporadaExiste(w, r, id) {
			return nil, false
		}
		return &id, true
	}
	season, err := s.activeSeason(r.Context())
	if err != nil {
		httpx.Internal(w, r, err)
		return nil, false
	}
	if season == nil {
		return nil, true
	}
	return &season.ID, true
}

// ============================================================================
// Corregir los datos de una venta (solo direccion)
// ============================================================================

type updateSaleDetailsRequest struct {
	BuyerName  string `json:"buyer_name"`
	BuyerEmail string `json:"buyer_email"`
	BuyerPhone string `json:"buyer_phone"`
	FunctionID int64  `json:"function_id"`
	// OverCapacity: pasarla a una funcion que ya no tiene lugar, a sabiendas.
	OverCapacity bool `json:"over_capacity"`
}

type updateSaleDetailsResponse struct {
	Sale sqlcgen.Sale `json:"sale"`
	// EmailStatus: si se mando el mail (cambio de funcion o de mail), como
	// salio; "" si no hacia falta mandar nada.
	EmailStatus string `json:"email_status"`
	// ChangedAt: hora del server en que quedo el cambio. La ficha la compara
	// con la lista que tiene cada celular de la puerta.
	ChangedAt time.Time `json:"changed_at"`
}

// handleUpdateSaleDetails: PATCH /api/sales/{id}/details — direccion corrige
// a nombre de quien esta la venta (nombre, mail, telefono) o la pasa a otra
// funcion. Las entradas y sus QR son los mismos: la puerta resuelve la
// funcion a partir de la venta, asi que el QR pasa a valer para la funcion
// nueva y deja de valer para la vieja. El monto queda como se vendio.
//
// Si cambia la funcion o el mail, le sale el mail de nuevo al comprador; con
// cambio de funcion, avisando la fecha nueva.
func (s *Server) handleUpdateSaleDetails(w http.ResponseWriter, r *http.Request) {
	var req updateSaleDetailsRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrSaleNotFound)
		return
	}

	req.BuyerName = strings.TrimSpace(req.BuyerName)
	req.BuyerEmail = domain.NormalizeEmail(req.BuyerEmail)
	if err := domain.ValidateNewSale(req.BuyerName, req.BuyerEmail, 1); err != nil {
		if !mapDomainError(w, err) {
			httpx.Internal(w, r, err)
		}
		return
	}

	ctx := r.Context()
	org := s.org(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.queries.WithTx(tx)

	sale, err := q.GetSale(ctx, sqlcgen.GetSaleParams{ID: id, OrganizationID: org})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrSaleNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}
	if sale.VoidedAt != nil {
		mapDomainError(w, domain.ErrSaleVoided)
		return
	}
	if req.FunctionID == 0 {
		req.FunctionID = sale.FunctionID
	}

	oldFunction, err := q.GetFunction(ctx, sqlcgen.GetFunctionParams{ID: sale.FunctionID, OrganizationID: org})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	function := oldFunction
	overCapacity := sale.OverCapacity
	cambiaFuncion := req.FunctionID != sale.FunctionID

	tickets, err := q.ListTicketsBySale(ctx, sale.ID)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	if cambiaFuncion {
		vivas := int32(0)
		for _, t := range tickets {
			switch domain.TicketStatus(t.Status) {
			case domain.TicketCheckedIn:
				httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
					"Esta venta ya tiene entradas que ingresaron: no se puede pasar a otra función.")
				return
			case domain.TicketIssued:
				vivas++
			}
		}

		// El lock serializa el chequeo de cupo con las ventas de esa funcion.
		function, err = q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: req.FunctionID, OrganizationID: org})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				mapDomainError(w, domain.ErrFunctionNotFound)
				return
			}
			httpx.Internal(w, r, err)
			return
		}
		if function.StartsAt.Before(time.Now().Add(-3 * time.Hour)) {
			httpx.Error(w, http.StatusConflict, httpx.CodeConflict, "Esa función ya pasó: elegí una que todavía no se hizo.")
			return
		}

		active, err := q.CountActiveTickets(ctx, sqlcgen.CountActiveTicketsParams{FunctionID: req.FunctionID, OrganizationID: org})
		if err != nil {
			httpx.Internal(w, r, err)
			return
		}
		entra := domain.FitsCapacity(function.Capacity, active, vivas)
		if !entra && !req.OverCapacity {
			remaining := int64(function.Capacity) - active
			if remaining < 0 {
				remaining = 0
			}
			httpx.Error(w, http.StatusConflict, httpx.CodeNoCapacity,
				fmt.Sprintf("En esa función no hay lugar: quedan %d entradas y esta venta tiene %d.", remaining, vivas))
			return
		}
		overCapacity = !entra
	}

	updated, err := q.UpdateSaleDetails(ctx, sqlcgen.UpdateSaleDetailsParams{
		BuyerName:      req.BuyerName,
		BuyerEmail:     optionalText(req.BuyerEmail),
		BuyerPhone:     optionalText(req.BuyerPhone),
		FunctionID:     req.FunctionID,
		OverCapacity:   overCapacity,
		ID:             sale.ID,
		OrganizationID: org,
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	changedAt := time.Now()

	// El mail va despues del commit, como al vender: si no sale, la
	// correccion queda hecha y se puede reenviar.
	cambiaMail := sale.BuyerEmail == nil || *sale.BuyerEmail != req.BuyerEmail
	status := ""
	if updated.BuyerEmail != nil && (cambiaFuncion || cambiaMail) {
		var previous *time.Time
		if cambiaFuncion {
			antes := oldFunction.StartsAt
			previous = &antes
		}
		status = s.sendTicketEmailAviso(ctx, updated, function, tickets, emailAviso{Previous: previous})
	}
	httpx.JSON(w, http.StatusOK, updateSaleDetailsResponse{Sale: updated, EmailStatus: status, ChangedAt: changedAt})
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
