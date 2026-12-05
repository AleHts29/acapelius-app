package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestEntradasConDescuento: direccion le da a una corista entradas con 50%,
// aparte de su cupo. Ella vende a una madre una entera y la del hijo con 50%;
// sin las que le dio direccion, no puede.
func TestEntradasConDescuento(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 5)
	corista := createSellerClient(t, env, admin, "Sofi", "sofi@acapelius.test") // user 2
	allocations := fmt.Sprintf("/api/functions/%.0f/allocations", fnID)

	// Solo cupo comun: no puede vender con 50%.
	assignQuota(t, admin, fnID, 2, 2)
	assertErrorCode(t, corista.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Mariana López", "buyer_email": "mariana@prueba.test", "quantity": 2, "discounted": 1,
	}), http.StatusConflict, "allocation_exceeded")

	// Direccion le da 1 con 50%, aparte de sus 2.
	assertStatus(t, admin.do(http.MethodPut, allocations, map[string]any{
		"allocations": []map[string]any{{"user_id": 2, "quantity": 2, "discounted": 1}},
	}), http.StatusOK)

	assertErrorCode(t, corista.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "X", "buyer_email": "x@prueba.test", "quantity": 1, "discounted": 2,
	}), http.StatusBadRequest, "validation_error")

	before := len(env.emailLog.String())
	created := corista.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Mariana López", "buyer_email": "mariana@prueba.test", "quantity": 2, "discounted": 1,
	})
	assertStatus(t, created, http.StatusCreated)
	sale := created.Body["sale"].(map[string]any)
	if sale["amount_cents"] != float64(1200000) || sale["discounted_qty"] != float64(1) {
		t.Fatalf("una entera y una con 50%%: $12.000 y 1 con 50%%: %v", sale)
	}
	tickets := created.Body["tickets"].([]any)
	if tickets[0].(map[string]any)["discounted"] != false || tickets[1].(map[string]any)["discounted"] != true {
		t.Fatalf("la con 50%% va ultima: %v", tickets)
	}
	if mail := env.emailLog.String()[before:]; !strings.Contains(mail, "1 con 50%") {
		t.Fatalf("el mail no dice cual es con 50%%:\n%s", mail)
	}

	// La pagina publica marca la del descuento.
	public := admin.get("/api/public/sales/" + sale["code"].(string)).Body["tickets"].([]any)
	if public[1].(map[string]any)["discounted"] != true {
		t.Fatalf("la pagina publica no marca la entrada con 50%%: %v", public)
	}

	// Ya uso la con 50% y le queda 1 comun.
	mine := corista.get("/api/me/allocations").Body["allocations"].([]any)[0].(map[string]any)
	if mine["remaining"] != float64(1) || mine["discounted_remaining"] != float64(0) {
		t.Fatalf("le queda 1 comun y 0 con 50%%: %v", mine)
	}
	board := admin.get(allocations).Body["allocations"].([]any)[0].(map[string]any)
	if board["sold"] != float64(1) || board["discounted"] != float64(1) || board["discounted_sold"] != float64(1) {
		t.Fatalf("el tablero cuenta por separado: %v", board)
	}

	// No se le puede sacar la que ya vendio.
	assertErrorCode(t, admin.do(http.MethodPut, allocations, map[string]any{
		"allocations": []map[string]any{{"user_id": 2, "quantity": 2, "discounted": 0}},
	}), http.StatusConflict, "allocation_below_sold")

	// Las con 50% ocupan lugar: 2 + 1 asignadas de 5, y no se puede pasar.
	assertErrorCode(t, admin.do(http.MethodPut, allocations, map[string]any{
		"allocations": []map[string]any{{"user_id": 2, "quantity": 2, "discounted": 4}},
	}), http.StatusConflict, "allocation_exceeded")

	// Sumar entradas tambien acepta con 50%: la corista ya no tiene.
	path := fmt.Sprintf("/api/sales/%.0f/tickets", sale["id"].(float64))
	assertErrorCode(t, corista.post(path, map[string]any{"quantity": 1, "discounted": 1}),
		http.StatusConflict, "allocation_exceeded")
}

// TestDireccionVendeConDescuento: direccion vende con 50% sin que nadie se
// las asigne. Una cortesia no lleva descuento.
func TestDireccionVendeConDescuento(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 5)

	created := admin.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Ana", "buyer_email": "ana@prueba.test", "quantity": 3, "discounted": 2,
	})
	assertStatus(t, created, http.StatusCreated)
	sale := created.Body["sale"].(map[string]any)
	if sale["amount_cents"] != float64(1600000) {
		t.Fatalf("1 × $8.000 + 2 × $4.000 = $16.000: %v", sale["amount_cents"])
	}

	sumada := admin.post(fmt.Sprintf("/api/sales/%.0f/tickets", sale["id"].(float64)), map[string]any{"quantity": 1, "discounted": 1})
	assertStatus(t, sumada, http.StatusOK)
	if s := sumada.Body["sale"].(map[string]any); s["amount_cents"] != float64(2000000) || s["discounted_qty"] != float64(3) {
		t.Fatalf("sumar una con 50%%: $20.000 y 3 con 50%%: %v", s)
	}

	assertErrorCode(t, admin.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Prensa", "buyer_email": "prensa@prueba.test", "quantity": 1, "is_comp": true, "discounted": 1,
	}), http.StatusBadRequest, "validation_error")
}
