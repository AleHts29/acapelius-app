package domain

import (
	"errors"
	"strings"
)

// PaymentStatus es el estado del pago del comprador a la vendedora.
type PaymentStatus string

const (
	PaymentPending PaymentStatus = "pending"
	PaymentPaid    PaymentStatus = "paid"
)

// PaymentMethod es como pago el comprador.
type PaymentMethod string

const (
	MethodCash     PaymentMethod = "cash"
	MethodTransfer PaymentMethod = "transfer"
)

// TicketStatus es el estado de una entrada.
type TicketStatus string

const (
	TicketIssued    TicketStatus = "issued"
	TicketCheckedIn TicketStatus = "checked_in"
	TicketVoid      TicketStatus = "void"
)

// Errores de ventas y tickets.
var (
	ErrBuyerNameRequired    = errors.New("el nombre del comprador es obligatorio")
	ErrBuyerEmailRequired   = errors.New("falta el mail de quien compra: ahí le llega el QR")
	ErrQuantityInvalid      = errors.New("la cantidad tiene que ser mayor a cero")
	ErrDiscountedInvalid    = errors.New("las entradas con 50% no pueden ser más que las entradas")
	ErrDiscountedComp       = errors.New("una cortesía no lleva entradas con 50%")
	ErrCapacityExceeded     = errors.New("no queda cupo suficiente en esta funcion")
	ErrSaleNotFound         = errors.New("la venta no existe")
	ErrTicketNotFound       = errors.New("la entrada no existe")
	ErrSaleVoided           = errors.New("la venta esta anulada")
	ErrTicketCheckedIn      = errors.New("la entrada ya tiene ingreso registrado y no se puede anular")
	ErrPaymentMethodMissing = errors.New("falta el metodo de pago (efectivo o transferencia)")
	ErrPaymentMethodInvalid = errors.New("el metodo de pago no es valido")
	ErrPaymentStatusInvalid = errors.New("el estado de pago no es valido")
	ErrCompHasNoPayment     = errors.New("una cortesia no lleva pago")
	ErrBuyerEmailMissing    = errors.New("esta venta no tiene email cargado")
	ErrNotYourSale          = errors.New("esta venta no es tuya")
)

// ValidateNewSale valida el alta de una venta. El email es opcional; si viene,
// tiene que ser valido.
func ValidateNewSale(buyerName, buyerEmail string, quantity int32) error {
	if strings.TrimSpace(buyerName) == "" {
		return ErrBuyerNameRequired
	}
	if quantity <= 0 {
		return ErrQuantityInvalid
	}
	// El mail es obligatorio: es por donde le llega el QR al comprador.
	if strings.TrimSpace(buyerEmail) == "" {
		return ErrBuyerEmailRequired
	}
	return ValidateEmail(buyerEmail)
}

// SaleAmount calcula el monto congelado de la venta: precio vigente por
// cantidad, con discounted de esas a mitad de precio, o cero para una
// cortesia.
func SaleAmount(priceCents int64, quantity, discounted int32, isComp bool) int64 {
	if isComp {
		return 0
	}
	return priceCents*int64(quantity-discounted) + DiscountedPrice(priceCents)*int64(discounted)
}

// DiscountedPrice: lo que vale una entrada con 50%. Con centavos impares se
// redondea para abajo, a favor de quien compra.
func DiscountedPrice(priceCents int64) int64 {
	return priceCents / 2
}

// ValidateDiscounted: cuantas de la venta van con 50%. No puede ser mas que
// las entradas, y una cortesia no tiene precio que descontar.
func ValidateDiscounted(quantity, discounted int32, isComp bool) error {
	if discounted < 0 || discounted > quantity {
		return ErrDiscountedInvalid
	}
	if discounted > 0 && isComp {
		return ErrDiscountedComp
	}
	return nil
}

// FitsCapacity decide si una venta nueva entra en el cupo de la funcion.
func FitsCapacity(capacity int32, activeTickets int64, quantity int32) bool {
	return activeTickets+int64(quantity) <= int64(capacity)
}

// ValidatePaymentChange valida un cambio de estado de pago. Devuelve el metodo
// a persistir: el elegido cuando pasa a paid, nil cuando vuelve a pending.
func ValidatePaymentChange(isComp bool, status PaymentStatus, method PaymentMethod) (*string, error) {
	if isComp {
		return nil, ErrCompHasNoPayment
	}
	switch status {
	case PaymentPaid:
		switch method {
		case MethodCash, MethodTransfer:
			s := string(method)
			return &s, nil
		case "":
			return nil, ErrPaymentMethodMissing
		default:
			return nil, ErrPaymentMethodInvalid
		}
	case PaymentPending:
		// Volver a pendiente borra el metodo: no hubo pago.
		return nil, nil
	default:
		return nil, ErrPaymentStatusInvalid
	}
}

// Errores propios de los cobros parciales.
var (
	ErrPaymentAmountInvalid = errors.New("el monto del cobro tiene que ser mayor a cero")
	ErrPaymentOverBalance   = errors.New("el cobro es mayor a lo que falta pagar")
	ErrPaymentNotFound      = errors.New("ese cobro no existe")
)

// ValidateSalePayment valida un cobro contra lo que la venta todavia debe.
// `balance` es amount_cents - paid_cents. No se aceptan cobros de mas: si el
// comprador pago de mas, eso es una vuelta, no un cobro de esta venta.
func ValidateSalePayment(isComp bool, amountCents, balance int64, method PaymentMethod) error {
	if isComp {
		return ErrCompHasNoPayment
	}
	if amountCents <= 0 {
		return ErrPaymentAmountInvalid
	}
	if method != MethodCash && method != MethodTransfer {
		if method == "" {
			return ErrPaymentMethodMissing
		}
		return ErrPaymentMethodInvalid
	}
	if amountCents > balance {
		return ErrPaymentOverBalance
	}
	return nil
}

// Errores de anular una entrada suelta y devolver plata.
var (
	ErrLastTicket      = errors.New("es la única entrada que queda: anulá la venta entera")
	ErrNoTicketToVoid  = errors.New("no queda ninguna entrada de ese tipo sin usar para anular")
	ErrRefundOverPaid  = errors.New("la devolución es mayor a lo que se cobró de más")
	ErrRefundAmount    = errors.New("el monto de la devolución tiene que ser mayor a cero")
	ErrPaymentNegative = errors.New("sin ese cobro quedaría devuelto más de lo cobrado: quitá primero la devolución")
)

// TicketShare: cuanto de la venta vale una entrada, para descontarla al
// anularla. Sale del monto congelado y no del precio de hoy, que puede haber
// cambiado. Se cuenta en medias entradas: una comun son dos medias y una con
// 50% es una.
func TicketShare(amountCents int64, quantity, discounted int32, isDiscounted bool) int64 {
	medias := int64(2*(quantity-discounted) + discounted)
	if medias <= 0 {
		return 0
	}
	if isDiscounted {
		return amountCents / medias
	}
	return amountCents * 2 / medias
}

// ValidateRefund: devolverle al comprador lo que pago de mas (paid -
// amount), no mas que eso.
func ValidateRefund(amountCents, overpaid int64, method PaymentMethod) error {
	if amountCents <= 0 {
		return ErrRefundAmount
	}
	if method != MethodCash && method != MethodTransfer {
		if method == "" {
			return ErrPaymentMethodMissing
		}
		return ErrPaymentMethodInvalid
	}
	if amountCents > overpaid {
		return ErrRefundOverPaid
	}
	return nil
}
