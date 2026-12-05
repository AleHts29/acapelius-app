-- Entradas con 50% de descuento. Solo direccion las crea: se las da a una
-- corista para una funcion, aparte de su cupo normal, y ella las usa al
-- vender (por ejemplo, la entrada del hijo de quien compra). Cada una ocupa
-- un lugar en la funcion igual que una entera.
--
-- allocations.discounted: cuantas con 50% le dio direccion. Puede tener solo
-- esas, sin cupo comun (quantity 0).
-- tickets.discounted: esta entrada se vendio con 50%.
-- sales.discounted_qty: cuantas de la venta van con 50%. El monto ya las
-- tiene en cuenta; esto es para mostrar el desglose sin contar tickets.

-- +goose Up

ALTER TABLE tickets ADD COLUMN discounted BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE sales ADD COLUMN discounted_qty INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sales ADD CONSTRAINT sales_discounted_qty_check
  CHECK (discounted_qty >= 0 AND discounted_qty <= quantity);

ALTER TABLE allocations ADD COLUMN discounted INTEGER NOT NULL DEFAULT 0;
ALTER TABLE allocations DROP CONSTRAINT allocations_quantity_check;
ALTER TABLE allocations ADD CONSTRAINT allocations_quantity_check
  CHECK (quantity >= 0 AND discounted >= 0 AND (quantity > 0 OR discounted > 0));

-- +goose Down

DELETE FROM allocations WHERE quantity = 0;
ALTER TABLE allocations DROP CONSTRAINT allocations_quantity_check;
ALTER TABLE allocations ADD CONSTRAINT allocations_quantity_check CHECK (quantity > 0);
ALTER TABLE allocations DROP COLUMN discounted;
ALTER TABLE sales DROP CONSTRAINT sales_discounted_qty_check;
ALTER TABLE sales DROP COLUMN discounted_qty;
ALTER TABLE tickets DROP COLUMN discounted;
