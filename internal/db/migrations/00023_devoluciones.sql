-- Devoluciones: si se anula una entrada de una venta ya paga, al comprador se
-- le devuelve su parte. Se registra como un cobro negativo, asi
-- paid_cents (la suma de los cobros) baja sola y la rendicion de la corista
-- cuenta lo que de verdad le quedo.

-- +goose Up
ALTER TABLE sale_payments DROP CONSTRAINT sale_payments_amount_cents_check;
ALTER TABLE sale_payments ADD CONSTRAINT sale_payments_amount_cents_check CHECK (amount_cents <> 0);

-- +goose Down
DELETE FROM sale_payments WHERE amount_cents < 0;
ALTER TABLE sale_payments DROP CONSTRAINT sale_payments_amount_cents_check;
ALTER TABLE sale_payments ADD CONSTRAINT sale_payments_amount_cents_check CHECK (amount_cents > 0);
