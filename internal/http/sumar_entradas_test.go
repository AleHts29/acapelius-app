package httpapi_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestSumarEntradasAUnaVenta: la persona viene con alguien mas. Se le suman
// entradas a la misma venta: mismo link, las QR de antes siguen, el mail sale
// con todas y avisa, y lo nuevo queda por cobrar.
func TestSumarEntradasAUnaVenta(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 5)
	corista := createSellerClient(t, env, admin, "Carolina", "caro@acapelius.test") // user 2
	otra := createSellerClient(t, env, admin, "Martina", "martu@acapelius.test")    // user 3
	assignQuota(t, admin, fnID, 2, 3)

	created := corista.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Laura Gómez", "buyer_email": "laura@prueba.test", "quantity": 2,
	})
	assertStatus(t, created, http.StatusCreated)
	sale := created.Body["sale"].(map[string]any)
	saleID := sale["id"].(float64)
	primera := created.Body["tickets"].([]any)[0].(map[string]any)["code"].(string)
	path := fmt.Sprintf("/api/sales/%.0f/tickets", saleID)

	// Pago entera.
	assertStatus(t, corista.do(http.MethodPatch, fmt.Sprintf("/api/sales/%.0f", saleID),
		map[string]any{"payment_status": "paid", "payment_method": "transfer"}), http.StatusOK)

	assertErrorCode(t, corista.post(path, map[string]any{"quantity": 0}), http.StatusBadRequest, "validation_error")
	assertStatus(t, otra.post(path, map[string]any{"quantity": 1}), http.StatusForbidden)
	assertStatus(t, corista.post(path, map[string]any{"quantity": 1, "over_capacity": true}), http.StatusForbidden)

	before := len(env.emailLog.String())
	sumada := corista.post(path, map[string]any{"quantity": 1})
	assertStatus(t, sumada, http.StatusOK)
	s := sumada.Body["sale"].(map[string]any)
	if s["quantity"] != float64(3) || s["amount_cents"] != float64(2400000) {
		t.Fatalf("tendria que quedar en 3 entradas por $24.000: %v", s)
	}
	if s["paid_cents"] != float64(1600000) || s["payment_status"] != "pending" {
		t.Fatalf("lo cobrado no cambia y ahora debe la nueva: %v", s)
	}
	if sumada.Body["email_status"] != "sent" {
		t.Fatalf("sale el mail con todas: %v", sumada.Body["email_status"])
	}
	if mail := env.emailLog.String()[before:]; !strings.Contains(mail, "Te sumamos 1 entrada") {
		t.Fatalf("el mail no avisa lo que se sumo:\n%s", mail)
	}

	// El mismo link muestra las tres, y la primera QR sigue siendo la misma.
	tickets := admin.get("/api/public/sales/" + sale["code"].(string)).Body["tickets"].([]any)
	if len(tickets) != 3 {
		t.Fatalf("la pagina publica tendria que mostrar 3 entradas: %d", len(tickets))
	}
	payload := tickets[0].(map[string]any)["payload"].(string)
	if code, _ := env.signer.Verify(payload); code != primera {
		t.Fatalf("las entradas de antes no cambian")
	}

	// La corista gasta su cupo: ya vendio 3 de 3.
	assertErrorCode(t, corista.post(path, map[string]any{"quantity": 1}), http.StatusConflict, "allocation_exceeded")

	// Direccion suma sin cupo personal, hasta llenar la funcion.
	assertStatus(t, admin.post(path, map[string]any{"quantity": 1}), http.StatusOK)
	assertErrorCode(t, admin.post(path, map[string]any{"quantity": 2}), http.StatusConflict, "no_capacity")
	sobre := admin.post(path, map[string]any{"quantity": 2, "over_capacity": true})
	assertStatus(t, sobre, http.StatusOK)
	if s := sobre.Body["sale"].(map[string]any); s["quantity"] != float64(6) || s["over_capacity"] != true {
		t.Fatalf("sobre cupo: 6 entradas y marcada: %v", s)
	}
}

// TestSumarEntradasAUnaVentaAnulada: una venta anulada no revive sumandole.
func TestSumarEntradasAUnaVentaAnulada(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 5)

	created := admin.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Ana", "buyer_email": "ana@prueba.test", "quantity": 1,
	})
	assertStatus(t, created, http.StatusCreated)
	saleID := created.Body["sale"].(map[string]any)["id"].(float64)
	assertStatus(t, admin.post(fmt.Sprintf("/api/sales/%.0f/void", saleID), nil), http.StatusOK)

	assertErrorCode(t, admin.post(fmt.Sprintf("/api/sales/%.0f/tickets", saleID), map[string]any{"quantity": 1}),
		http.StatusConflict, "conflict")
}

// TestSumarEntradasACortesia: sigue siendo cortesia, sin monto.
func TestSumarEntradasACortesia(t *testing.T) {
	env := newTestEnv(t)
	admin := loginAdmin(t, env)
	fnID := setupCatalog(t, admin, 5)

	created := admin.post("/api/sales", map[string]any{
		"function_id": fnID, "buyer_name": "Prensa", "buyer_email": "prensa@prueba.test", "quantity": 1, "is_comp": true,
	})
	assertStatus(t, created, http.StatusCreated)
	saleID := created.Body["sale"].(map[string]any)["id"].(float64)

	sumada := admin.post(fmt.Sprintf("/api/sales/%.0f/tickets", saleID), map[string]any{"quantity": 1})
	assertStatus(t, sumada, http.StatusOK)
	if s := sumada.Body["sale"].(map[string]any); s["quantity"] != float64(2) || s["amount_cents"] != float64(0) {
		t.Fatalf("una cortesia sigue en $0: %v", s)
	}
}
