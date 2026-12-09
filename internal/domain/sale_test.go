package domain_test

import (
	"errors"
	"testing"

	"github.com/ale-hts/acapelius/internal/domain"
)

func TestValidateNewSale(t *testing.T) {
	t.Parallel()

	if err := domain.ValidateNewSale("Maria Dutra", "  ", 3); !errors.Is(err, domain.ErrBuyerEmailRequired) {
		t.Fatalf("sin email no se vende: %v", err)
	}
	if err := domain.ValidateNewSale("Maria Dutra", "maria@gmail.com", 1); err != nil {
		t.Fatalf("venta con email valido: %v", err)
	}
	if err := domain.ValidateNewSale("  ", "", 1); !errors.Is(err, domain.ErrBuyerNameRequired) {
		t.Fatalf("sin nombre: %v", err)
	}
	if err := domain.ValidateNewSale("Maria", "m@x.com", 0); !errors.Is(err, domain.ErrQuantityInvalid) {
		t.Fatalf("cantidad cero: %v", err)
	}
	if err := domain.ValidateNewSale("Maria", "no-es-email", 1); !errors.Is(err, domain.ErrEmailInvalid) {
		t.Fatalf("email invalido: %v", err)
	}
}

func TestSaleAmount(t *testing.T) {
	t.Parallel()

	if got := domain.SaleAmount(800000, 3, 0, false); got != 2400000 {
		t.Fatalf("3 entradas de $8000 = %d", got)
	}
	if got := domain.SaleAmount(800000, 2, 0, true); got != 0 {
		t.Fatalf("una cortesia siempre vale 0, dio %d", got)
	}
	if got := domain.SaleAmount(800000, 2, 1, false); got != 1200000 {
		t.Fatalf("una entera y una con 50%% = $12000, dio %d", got)
	}
	if got := domain.SaleAmount(800001, 1, 1, false); got != 400000 {
		t.Fatalf("con centavos impares redondea para abajo, dio %d", got)
	}
}

func TestValidateDiscounted(t *testing.T) {
	t.Parallel()

	if err := domain.ValidateDiscounted(2, 1, false); err != nil {
		t.Fatalf("1 de 2 con 50%%: %v", err)
	}
	if err := domain.ValidateDiscounted(2, 3, false); !errors.Is(err, domain.ErrDiscountedInvalid) {
		t.Fatalf("mas con 50%% que entradas: %v", err)
	}
	if err := domain.ValidateDiscounted(2, -1, false); !errors.Is(err, domain.ErrDiscountedInvalid) {
		t.Fatalf("negativo: %v", err)
	}
	if err := domain.ValidateDiscounted(2, 1, true); !errors.Is(err, domain.ErrDiscountedComp) {
		t.Fatalf("cortesia con 50%%: %v", err)
	}
}

func TestFitsCapacity(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		capacity int32
		active   int64
		quantity int32
		want     bool
	}{
		{"entra justo", 250, 247, 3, true},
		{"se pasa por una", 250, 248, 3, false},
		{"funcion vacia", 250, 0, 250, true},
		{"funcion llena", 250, 250, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := domain.FitsCapacity(tc.capacity, tc.active, tc.quantity); got != tc.want {
				t.Fatalf("FitsCapacity(%d, %d, %d) = %v", tc.capacity, tc.active, tc.quantity, got)
			}
		})
	}
}

func TestValidatePaymentChange(t *testing.T) {
	t.Parallel()

	method, err := domain.ValidatePaymentChange(false, domain.PaymentPaid, domain.MethodCash)
	if err != nil || method == nil || *method != "cash" {
		t.Fatalf("paid+cash: method=%v err=%v", method, err)
	}

	method, err = domain.ValidatePaymentChange(false, domain.PaymentPending, "")
	if err != nil || method != nil {
		t.Fatalf("volver a pending borra el metodo: method=%v err=%v", method, err)
	}

	if _, err := domain.ValidatePaymentChange(false, domain.PaymentPaid, ""); !errors.Is(err, domain.ErrPaymentMethodMissing) {
		t.Fatalf("paid sin metodo: %v", err)
	}
	if _, err := domain.ValidatePaymentChange(false, domain.PaymentPaid, "bitcoin"); !errors.Is(err, domain.ErrPaymentMethodInvalid) {
		t.Fatalf("metodo invalido: %v", err)
	}
	if _, err := domain.ValidatePaymentChange(false, "quizas", ""); !errors.Is(err, domain.ErrPaymentStatusInvalid) {
		t.Fatalf("estado invalido: %v", err)
	}
	if _, err := domain.ValidatePaymentChange(true, domain.PaymentPaid, domain.MethodCash); !errors.Is(err, domain.ErrCompHasNoPayment) {
		t.Fatalf("cortesia con pago: %v", err)
	}
}

func TestTicketShare(t *testing.T) {
	t.Parallel()

	// 5 a $40.000: cada una vale $40.000.
	if got := domain.TicketShare(20000000, 5, 0, false); got != 4000000 {
		t.Fatalf("5 × $40.000: %d", got)
	}
	// 1 entera + 1 con 50% a $8.000 = $12.000.
	if got := domain.TicketShare(1200000, 2, 1, false); got != 800000 {
		t.Fatalf("la entera vale $8.000: %d", got)
	}
	if got := domain.TicketShare(1200000, 2, 1, true); got != 400000 {
		t.Fatalf("la de 50%% vale $4.000: %d", got)
	}
	if got := domain.TicketShare(0, 3, 0, false); got != 0 {
		t.Fatalf("una cortesia no devuelve nada: %d", got)
	}
}

func TestValidateRefund(t *testing.T) {
	t.Parallel()

	if err := domain.ValidateRefund(4000000, 4000000, domain.MethodTransfer); err != nil {
		t.Fatalf("devolver lo cobrado de mas: %v", err)
	}
	if err := domain.ValidateRefund(4000001, 4000000, domain.MethodCash); !errors.Is(err, domain.ErrRefundOverPaid) {
		t.Fatalf("no se devuelve de mas: %v", err)
	}
	if err := domain.ValidateRefund(0, 4000000, domain.MethodCash); !errors.Is(err, domain.ErrRefundAmount) {
		t.Fatalf("monto cero: %v", err)
	}
	if err := domain.ValidateRefund(100, 4000000, ""); !errors.Is(err, domain.ErrPaymentMethodMissing) {
		t.Fatalf("sin metodo: %v", err)
	}
}
