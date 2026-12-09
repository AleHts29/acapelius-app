package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
)

// TestAnularUnaEntrada: le compraron 5 a la corista, ya estan pagas, y una
// persona no viene. Direccion anula esa entrada: la venta queda en 4, su QR
// deja de servir, el lugar vuelve al cupo de la corista y queda la parte de
// esa entrada para devolver, que se registra como devolucion.
func TestAnularUnaEntrada(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 10) // $8.000 la entrada
	mora := createSellerClient(t, env, admin, "Mora", "mora@acapelius.test") // user 2
	assignQuota(t, admin, fnID, 2, 5)

	created := mora.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Florencia", "buyer_email": "flor@prueba.test", "quantity": 5,
	})
	assertStatus(t, created, http.StatusCreated)
	sale := created.Body["sale"].(map[string]any)
	path := fmt.Sprintf("/api/sales/%.0f", sale["id"].(float64))
	assertStatus(t, mora.post(path+"/payments", map[string]any{"amount_cents": 4000000, "method": "transfer"}), http.StatusOK)

	// La corista no anula: le avisa a direccion.
	assertStatus(t, mora.post(path+"/void-ticket", map[string]any{}), http.StatusForbidden)

	anulada := admin.post(path+"/void-ticket", map[string]any{})
	assertStatus(t, anulada, http.StatusOK)
	s := anulada.Body["sale"].(map[string]any)
	if s["quantity"] != float64(4) || s["amount_cents"] != float64(3200000) || anulada.Body["refund_cents"] != float64(800000) {
		t.Fatalf("4 entradas, $32.000 y $8.000 para devolver: %v", anulada.Body)
	}

	// La ultima entrada queda anulada en la pagina publica, y el lugar vuelve
	// al cupo de Mora.
	public := admin.get("/api/public/sales/" + sale["code"].(string)).Body["tickets"].([]any)
	if public[4].(map[string]any)["status"] != "void" || public[0].(map[string]any)["status"] != "issued" {
		t.Fatalf("se anula la ultima: %v", public)
	}
	mine := mora.get("/api/me/allocations").Body["allocations"].([]any)[0].(map[string]any)
	if mine["remaining"] != float64(1) {
		t.Fatalf("a Mora le vuelve 1 de cupo: %v", mine)
	}

	// La devolucion: no mas de lo cobrado de mas.
	assertErrorCode(t, admin.post(path+"/refunds", map[string]any{"amount_cents": 900000, "method": "transfer"}),
		http.StatusBadRequest, "validation_error")
	assertStatus(t, mora.post(path+"/refunds", map[string]any{"amount_cents": 800000, "method": "transfer"}), http.StatusForbidden)
	devuelta := admin.post(path+"/refunds", map[string]any{"amount_cents": 800000, "method": "transfer"})
	assertStatus(t, devuelta, http.StatusOK)
	if s := devuelta.Body["sale"].(map[string]any); s["paid_cents"] != float64(3200000) || s["payment_status"] != "paid" {
		t.Fatalf("queda cobrado $32.000 y paga: %v", s)
	}

	// Lo que Mora tiene que rendir es lo que le quedo.
	for _, raw := range admin.get("/api/reports/settlements?season_id=1").Body["rows"].([]any) {
		if row := raw.(map[string]any); row["seller_name"] == "Mora" && row["collected_cents"] != float64(3200000) {
			t.Fatalf("Mora cobro $32.000 netos: %v", row)
		}
	}

	// Quitar el cobro original dejando la devolucion no se puede.
	pagos := devuelta.Body["payments"].([]any)
	original := pagos[0].(map[string]any)["id"].(float64)
	assertErrorCode(t, admin.do(http.MethodDelete, fmt.Sprintf("%s/payments/%.0f", path, original), nil),
		http.StatusConflict, "conflict")

	// Se puede seguir anulando hasta dejar una; la ultima, no.
	for range 3 {
		assertStatus(t, admin.post(path+"/void-ticket", map[string]any{}), http.StatusOK)
	}
	assertErrorCode(t, admin.post(path+"/void-ticket", map[string]any{}), http.StatusConflict, "conflict")
	// Con 50% no tenia ninguna.
	assertErrorCode(t, admin.post(path+"/void-ticket", map[string]any{"discounted": true}), http.StatusConflict, "conflict")
}
