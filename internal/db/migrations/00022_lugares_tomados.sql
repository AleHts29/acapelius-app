-- Lugares tomados de una funcion: lo vendido por fuera del reparto
-- (direccion, cortesias) mas lo que tiene el reparto, cada cupo sin bajar de
-- lo que esa persona ya vendio. Es lo que no se puede volver a repartir:
-- antes las pantallas hacian capacity - cupos y daban "sin repartir" lugares
-- que direccion ya habia vendido, y la corista despues no tenia donde vender.
-- La misma cuenta que FunctionSeats (queries/allocations.sql), que la
-- devuelve desglosada para validar y explicar.

-- +goose Up

-- +goose StatementBegin
CREATE FUNCTION lugares_tomados(fid BIGINT)
RETURNS BIGINT LANGUAGE sql STABLE AS $$
  WITH vivas AS (
    SELECT s.seller_id, s.is_comp, t.discounted
    FROM tickets t JOIN sales s ON t.sale_id = s.id
    WHERE s.function_id = fid AND t.status <> 'void'
  ),
  por_persona AS (
    SELECT a.quantity, a.discounted,
      (SELECT count(*) FROM vivas v WHERE v.seller_id = a.user_id AND NOT v.is_comp AND NOT v.discounted) AS sold,
      (SELECT count(*) FROM vivas v WHERE v.seller_id = a.user_id AND NOT v.is_comp AND v.discounted) AS discounted_sold
    FROM allocations a
    JOIN functions f ON f.id = a.function_id
    JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
    WHERE a.function_id = fid AND m.left_at IS NULL
      AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
  )
  SELECT (SELECT count(*) FROM vivas)
    - COALESCE((SELECT SUM(p.sold + p.discounted_sold) FROM por_persona p), 0)
    + COALESCE((SELECT SUM(GREATEST(p.quantity, p.sold) + GREATEST(p.discounted, p.discounted_sold)) FROM por_persona p), 0)
$$;
-- +goose StatementEnd

-- +goose Down

DROP FUNCTION lugares_tomados(BIGINT);
