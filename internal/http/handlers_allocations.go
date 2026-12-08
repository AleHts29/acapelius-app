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

	"github.com/ale-hts/acapelius/internal/auth"
	"github.com/ale-hts/acapelius/internal/db/sqlcgen"
	"github.com/ale-hts/acapelius/internal/domain"
	"github.com/ale-hts/acapelius/internal/httpx"
)

type updateUserRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	IsActive bool   `json:"is_active"`
	// CustomRoleID: rol propio (C21); sin el, queda el nombre del rol de base.
	CustomRoleID *int64 `json:"custom_role_id"`
}

// handleUpdateUser: el CRUD de coristas del admin — nombre, email, rol y
// activa/inactiva. La baja es logica: la corista no puede entrar mas pero sus
// ventas quedan.
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrUserNotFound)
		return
	}

	var req updateUserRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}

	role := domain.Role(strings.TrimSpace(req.Role))
	if !s.rolPropio(w, r, req.CustomRoleID, &role) {
		return
	}
	actor := auth.MustUserFrom(r.Context())
	updated, err := s.auth.UpdateUser(r.Context(), actor.OrganizationID, actor.ID, id,
		strings.TrimSpace(req.Name), req.Email, role, req.IsActive)
	switch {
	case err == nil:
	case errors.Is(err, auth.ErrEmailTaken):
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict, "Ya hay un usuario con ese email.")
		return
	case errors.Is(err, domain.ErrSelfLockout):
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict, capitalize(err.Error()))
		return
	default:
		if !mapDomainError(w, err) {
			httpx.Internal(w, r, err)
		}
		return
	}
	if req.IsActive {
		if err := s.ponerRolPropioEnCurso(r, id, req.CustomRoleID); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	}
	s.soltarCuposAjenos(r, id)
	httpx.JSON(w, http.StatusOK, map[string]domain.User{"user": *updated})
}

// ============================================================================
// Cupos de venta (C8, modo estricto)
// ============================================================================

// handleFunctionAllocationBoard: GET /api/functions/{id}/allocations — todas
// las coristas activas con su cupo asignado y lo vendido (admin).
func (s *Server) handleFunctionAllocationBoard(w http.ResponseWriter, r *http.Request) {
	functionID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrFunctionNotFound)
		return
	}
	function, err := s.queries.GetFunction(r.Context(), sqlcgen.GetFunctionParams{ID: functionID, OrganizationID: s.org(r.Context())})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrFunctionNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	rows, err := s.queries.FunctionAllocationBoard(r.Context(), sqlcgen.FunctionAllocationBoardParams{FunctionID: functionID, OrganizationID: s.org(r.Context())})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	var totalAssigned int64
	for _, row := range rows {
		totalAssigned += int64(row.Assigned)
	}

	opciones, err := s.opcionesDeReparto(r)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	seats, err := s.lugares(r.Context(), s.queries, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	httpx.JSON(w, http.StatusOK, map[string]any{
		"capacity":       function.Capacity,
		"total_assigned": totalAssigned,
		// Lugares que ya no se pueden repartir: lo vendido por fuera del
		// reparto (direccion, cortesias).
		"sold_outside": seats.Outside(),
		"allocations":    rows,
		"roles":          rolesDelReparto(function.AllocationRoles, opciones),
		"role_options":   opciones,
	})
}

// opcionDeReparto: un rol que puede recibir entradas. Puerta no vende, asi
// que no aparece; los roles propios se ofrecen por su nombre.
type opcionDeReparto struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	BaseRole string `json:"base_role"`
}

func (s *Server) opcionesDeReparto(r *http.Request) ([]opcionDeReparto, error) {
	propios, err := s.queries.ListCustomRoles(r.Context(), s.org(r.Context()))
	if err != nil {
		return nil, err
	}
	out := []opcionDeReparto{
		{Key: string(domain.RoleSeller), Label: "Coristas", BaseRole: string(domain.RoleSeller)},
		{Key: string(domain.RoleAdmin), Label: "Dirección", BaseRole: string(domain.RoleAdmin)},
	}
	for _, cr := range propios {
		if cr.BaseRole == string(domain.RoleDoor) {
			continue
		}
		out = append(out, opcionDeReparto{Key: fmt.Sprintf("custom:%d", cr.ID), Label: cr.Name, BaseRole: cr.BaseRole})
	}
	return out, nil
}

// rolesDelReparto: las claves que entran hoy. Sin eleccion guardada (NULL)
// es lo de siempre: coristas, con sus roles propios. Las claves de roles
// propios ya borrados no se devuelven.
func rolesDelReparto(guardados []string, opciones []opcionDeReparto) []string {
	out := []string{}
	if guardados == nil {
		for _, o := range opciones {
			if o.BaseRole == string(domain.RoleSeller) {
				out = append(out, o.Key)
			}
		}
		return out
	}
	validas := make(map[string]bool, len(opciones))
	for _, o := range opciones {
		validas[o.Key] = true
	}
	for _, k := range guardados {
		if validas[k] {
			out = append(out, k)
		}
	}
	return out
}

type putAllocationRolesRequest struct {
	Roles []string `json:"roles"`
}

// handlePutAllocationRoles: PUT /api/functions/{id}/allocation-roles — a que
// roles se les reparten entradas en esta funcion. Quien queda afuera pierde
// su cupo (si no, reapareceria al volver a sumar el rol y podria pasarse de
// la capacidad), salvo que ya haya vendido: eso no se le puede sacar.
func (s *Server) handlePutAllocationRoles(w http.ResponseWriter, r *http.Request) {
	functionID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrFunctionNotFound)
		return
	}
	var req putAllocationRolesRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}

	opciones, err := s.opcionesDeReparto(r)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	validas := make(map[string]bool, len(opciones))
	for _, o := range opciones {
		validas[o.Key] = true
	}
	roles := []string{}
	vistos := map[string]bool{}
	for _, k := range req.Roles {
		k = strings.TrimSpace(k)
		if !validas[k] {
			httpx.Error(w, http.StatusBadRequest, httpx.CodeValidation, "Ese rol no puede recibir entradas.")
			return
		}
		if !vistos[k] {
			vistos[k] = true
			roles = append(roles, k)
		}
	}
	if len(roles) == 0 {
		httpx.Error(w, http.StatusBadRequest, httpx.CodeValidation, "Elegí al menos un rol para repartir.")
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

	function, err := q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: functionID, OrganizationID: s.org(ctx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrFunctionNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}
	if funcionTerminada(function.StartsAt, time.Now()) {
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
			"Esa función ya pasó: no se puede cambiar a quién se le reparte.")
		return
	}

	if err := q.SetFunctionAllocationRoles(ctx, sqlcgen.SetFunctionAllocationRolesParams{
		Roles: roles, FunctionID: functionID, OrganizationID: s.org(ctx),
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	trabadas, err := q.IneligibleAllocationsWithSales(ctx, sqlcgen.IneligibleAllocationsWithSalesParams{
		FunctionID: functionID, OrganizationID: s.org(ctx),
	})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if len(trabadas) > 0 {
		httpx.Error(w, http.StatusConflict, httpx.CodeAllocationBelowSold,
			fmt.Sprintf("%s ya vendió %d con su cupo: no podés sacar su rol del reparto.", trabadas[0].Name, trabadas[0].Sold))
		return
	}
	if err := q.DeleteIneligibleAllocations(ctx, sqlcgen.DeleteIneligibleAllocationsParams{
		OrganizationID: s.org(ctx), FunctionID: &functionID,
	}); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"roles": roles})
}

// soltarCuposAjenos: despues de cambiarle el rol a alguien, se sueltan los
// cupos de las funciones en cuyo reparto ya no entra.
func (s *Server) soltarCuposAjenos(r *http.Request, userID int64) {
	ctx := r.Context()
	if err := s.queries.DeleteIneligibleAllocations(ctx, sqlcgen.DeleteIneligibleAllocationsParams{
		OrganizationID: s.org(ctx), UserID: &userID,
	}); err != nil {
		slog.ErrorContext(ctx, "no se pudieron soltar los cupos", "user_id", userID, "error", err)
	}
}

type putAllocationsRequest struct {
	Allocations []struct {
		UserID   int64 `json:"user_id"`
		Quantity int32 `json:"quantity"`
		// Discounted: entradas con 50% que direccion le da, aparte de su
		// cupo. Si no viene, queda en 0.
		Discounted int32 `json:"discounted"`
	} `json:"allocations"`
}

// funcionTerminada: una funcion se da por pasada tres horas despues de empezar,
// el mismo margen que usan Direccion y Temporadas.
func funcionTerminada(startsAt, ahora time.Time) bool {
	return startsAt.Before(ahora.Add(-3 * time.Hour))
}

// lugares: los lugares de la funcion vistos desde el reparto (ver
// domain.Seats). Dentro de una transaccion con la funcion lockeada.
func (s *Server) lugares(ctx context.Context, q *sqlcgen.Queries, function sqlcgen.Function) (domain.Seats, error) {
	row, err := q.FunctionSeats(ctx, sqlcgen.FunctionSeatsParams{FunctionID: function.ID, OrganizationID: s.org(ctx)})
	if err != nil {
		return domain.Seats{}, err
	}
	return domain.Seats{
		Capacity:    int64(function.Capacity),
		Active:      row.Active,
		RepartoSold: row.RepartoSold,
		Assigned:    row.Assigned,
	}, nil
}

// noEntraElReparto: el mensaje cuando el reparto promete mas lugares de los
// que hay. Lo vendido por fuera se nombra porque es lo que no se ve en el
// tablero.
func noEntraElReparto(seats domain.Seats) string {
	if seats.Outside() == 0 {
		return fmt.Sprintf("Las asignaciones suman %d y el cupo de la función es %d.", seats.Assigned, seats.Capacity)
	}
	return fmt.Sprintf("No entra: la sala es de %d, ya hay %d vendidas por fuera del reparto y el reparto suma %d. Faltan %d lugares.",
		seats.Capacity, seats.Outside(), seats.Assigned, seats.Missing())
}

// handlePutAllocations: PUT /api/functions/{id}/allocations — upsert batch
// con los invariantes del modo estricto, validados en transaccion con la
// funcion lockeada (la misma serializacion que usa el capacity de ventas):
//  1. lo vendido por fuera del reparto + SUM(allocations) <= capacity
//     (allocation_exceeded): si direccion ya vendio 20 de 100, a las coristas
//     se les pueden dar 80, no 100. Si la funcion ya estaba pasada, se
//     acepta cualquier cambio que no la empeore, asi se puede ir bajando.
//  2. cada cupo >= lo ya vendido por esa corista  (allocation_below_sold)
//
// Las entradas con 50% cuentan en los dos: ocupan lugar en la funcion y no
// se pueden bajar de las que ya uso. Cantidad 0 de las dos borra la
// asignacion. Una funcion que ya paso no acepta cambios: su
// reparto es historia.
func (s *Server) handlePutAllocations(w http.ResponseWriter, r *http.Request) {
	functionID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		mapDomainError(w, domain.ErrFunctionNotFound)
		return
	}

	var req putAllocationsRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	for _, entry := range req.Allocations {
		if entry.Quantity < 0 || entry.Discounted < 0 {
			httpx.Error(w, http.StatusBadRequest, httpx.CodeValidation, "Las cantidades no pueden ser negativas.")
			return
		}
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := s.queries.WithTx(tx)

	function, err := q.GetFunctionForUpdate(ctx, sqlcgen.GetFunctionForUpdateParams{ID: functionID, OrganizationID: s.org(ctx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			mapDomainError(w, domain.ErrFunctionNotFound)
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	if funcionTerminada(function.StartsAt, time.Now()) {
		httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
			"Esa función ya pasó: no se pueden cambiar sus cupos.")
		return
	}

	before, err := s.lugares(ctx, q, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	// Invariante 2: ningun cupo por debajo de lo vendido por esa corista.
	for _, entry := range req.Allocations {
		seller, err := q.GetUserByID(ctx, sqlcgen.GetUserByIDParams{ID: entry.UserID, OrganizationID: s.org(ctx)})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				mapDomainError(w, domain.ErrUserNotFound)
				return
			}
			httpx.Internal(w, r, err)
			return
		}
		// Solo quien entra en el reparto de esta funcion: el tablero muestra
		// esas personas y solo esas se cuentan al validar. Un cupo para otra
		// quedaria invisible en pantalla.
		habilitada, err := q.IsAllocationEligible(ctx, sqlcgen.IsAllocationEligibleParams{
			FunctionID:     functionID,
			UserID:         entry.UserID,
			OrganizationID: s.org(ctx),
		})
		if err != nil {
			httpx.Internal(w, r, err)
			return
		}
		if !habilitada {
			httpx.Error(w, http.StatusConflict, httpx.CodeConflict,
				fmt.Sprintf("%s no entra en el reparto de esta función: no se le puede asignar cupo.", seller.Name))
			return
		}
		sold, err := q.SoldBySellerInFunction(ctx, sqlcgen.SoldBySellerInFunctionParams{
			OrganizationID: s.org(ctx),
			SellerID:       entry.UserID,
			FunctionID:     functionID,
		})
		if err != nil {
			httpx.Internal(w, r, err)
			return
		}
		if int64(entry.Quantity) < sold.Regular {
			httpx.Error(w, http.StatusConflict, httpx.CodeAllocationBelowSold,
				fmt.Sprintf("%s ya vendió %d: no podés bajar de %d.", seller.Name, sold.Regular, sold.Regular))
			return
		}
		if int64(entry.Discounted) < sold.Discounted {
			httpx.Error(w, http.StatusConflict, httpx.CodeAllocationBelowSold,
				fmt.Sprintf("%s ya vendió %d con 50%%: no podés bajar de %d.", seller.Name, sold.Discounted, sold.Discounted))
			return
		}
	}

	// Aplicar el batch y despues validar el invariante 1 sobre el resultado.
	for _, entry := range req.Allocations {
		if entry.Quantity == 0 && entry.Discounted == 0 {
			if err := q.DeleteAllocation(ctx, sqlcgen.DeleteAllocationParams{
				OrganizationID: s.org(ctx),
				UserID:         entry.UserID,
				FunctionID:     functionID,
			}); err != nil {
				httpx.Internal(w, r, err)
				return
			}
			continue
		}
		if _, err := q.UpsertAllocation(ctx, sqlcgen.UpsertAllocationParams{
			OrganizationID: s.org(ctx),
			UserID:         entry.UserID,
			FunctionID:     functionID,
			Quantity:       entry.Quantity,
			Discounted:     entry.Discounted,
		}); err != nil {
			httpx.Internal(w, r, err)
			return
		}
	}

	after, err := s.lugares(ctx, q, function)
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}
	if domain.Worsens(before, after) {
		// El rollback del defer descarta el batch completo.
		httpx.Error(w, http.StatusConflict, httpx.CodeAllocationExceeded, noEntraElReparto(after))
		return
	}

	if err := tx.Commit(ctx); err != nil {
		httpx.Internal(w, r, err)
		return
	}

	httpx.JSON(w, http.StatusOK, map[string]any{
		"total_assigned": after.Assigned,
		"remaining":      after.Capacity - after.Committed(),
	})
}

// handleMyAllocations: GET /api/me/allocations — el cupo de la corista
// logueada por funcion, con vendido y restante (?function_id= filtra).
func (s *Server) handleMyAllocations(w http.ResponseWriter, r *http.Request) {
	user := auth.MustUserFrom(r.Context())

	rows, err := s.queries.MyAllocations(r.Context(), sqlcgen.MyAllocationsParams{UserID: user.ID, OrganizationID: s.org(r.Context())})
	if err != nil {
		httpx.Internal(w, r, err)
		return
	}

	functionID, ok := parseOptionalID(w, r, "function_id")
	if !ok {
		return
	}

	type myAllocation struct {
		sqlcgen.MyAllocationsRow
		Remaining int64 `json:"remaining"`
		// DiscountedRemaining: las con 50% que todavia puede vender.
		DiscountedRemaining int64 `json:"discounted_remaining"`
	}
	out := make([]myAllocation, 0, len(rows))
	for _, row := range rows {
		if functionID != nil && row.FunctionID != *functionID {
			continue
		}
		remaining := max(int64(row.Assigned)-row.Sold, 0)
		out = append(out, myAllocation{
			MyAllocationsRow:    row,
			Remaining:           remaining,
			DiscountedRemaining: max(int64(row.Discounted)-row.DiscountedSold, 0),
		})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"allocations": out})
}

// handlePublicTicket: la pagina publica de UNA entrada (/t/{code}), para que
// el comprador reenvie cada QR a la persona que va a usarlo.
func (s *Server) handlePublicTicket(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")

	row, err := s.queries.GetPublicTicket(r.Context(), code)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, http.StatusNotFound, httpx.CodeNotFound, "Esta entrada no existe.")
			return
		}
		httpx.Internal(w, r, err)
		return
	}

	resp := map[string]any{
		"code":          row.Code,
		"status":        row.Status,
		"buyer_name":    row.BuyerName,
		"seller_name":   row.SellerName,
		"is_comp":       row.IsComp,
		"voided":        row.VoidedAt != nil || row.Status == string(domain.TicketVoid),
		"ticket_index":  row.TicketIndex,
		"discounted":    row.Discounted,
		"sale_quantity": row.SaleQuantity,
		"function": map[string]any{
			"name":      row.FunctionName,
			"venue":     row.Venue,
			"starts_at": row.StartsAt,
		},
	}
	if row.VoidedAt == nil && row.Status != string(domain.TicketVoid) {
		resp["payload"] = s.signer.Payload(row.Code)
	}
	httpx.JSON(w, http.StatusOK, resp)
}
