-- allocations cuelga de users y functions (C17 §A.1): la organizacion sale de
-- la funcion (via su temporada) y, donde importa, de la persona.

-- name: UpsertAllocation :one
-- Solo si la funcion y la persona son de la organizacion; si no, no inserta y
-- devuelve ErrNoRows.
INSERT INTO allocations (user_id, function_id, quantity, discounted)
SELECT u.id, f.id, sqlc.arg(quantity)::integer, sqlc.arg(discounted)::integer
FROM users u, functions f
JOIN seasons se ON se.id = f.season_id
WHERE u.id = sqlc.arg(user_id)::bigint
  AND f.id = sqlc.arg(function_id)::bigint
  AND u.organization_id = sqlc.arg(organization_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint
ON CONFLICT (user_id, function_id)
DO UPDATE SET quantity = EXCLUDED.quantity, discounted = EXCLUDED.discounted
RETURNING *;

-- name: DeleteAllocation :exec
DELETE FROM allocations a
USING functions f, seasons se
WHERE f.id = a.function_id AND se.id = f.season_id
  AND a.user_id = sqlc.arg(user_id)::bigint
  AND a.function_id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint;

-- name: FunctionAllocationBoard :many
-- Tablero de asignacion (C8): todas las coristas activas con su cupo y lo
-- vendido. "Vendido" = tickets vivos de sus ventas no-cortesia: anular
-- devuelve el cupo automaticamente, sin contador desnormalizado. Las entradas
-- con 50% van aparte: assigned/sold son las comunes, discounted/
-- discounted_sold las de 50% que le dio direccion.
SELECT
  u.id AS user_id,
  u.name AS seller_name,
  COALESCE(a.quantity, 0)::integer AS assigned,
  (SELECT COUNT(*) FROM tickets t JOIN sales s ON t.sale_id = s.id
   WHERE s.seller_id = u.id AND s.function_id = sqlc.arg(function_id)::bigint
     AND NOT s.is_comp AND NOT t.discounted AND t.status <> 'void')::bigint AS sold,
  COALESCE(a.discounted, 0)::integer AS discounted,
  (SELECT COUNT(*) FROM tickets t JOIN sales s ON t.sale_id = s.id
   WHERE s.seller_id = u.id AND s.function_id = sqlc.arg(function_id)::bigint
     AND NOT s.is_comp AND t.discounted AND t.status <> 'void')::bigint AS discounted_sold
FROM users u
JOIN functions f ON f.id = sqlc.arg(function_id)::bigint
JOIN seasons se ON se.id = f.season_id
JOIN season_members m ON m.user_id = u.id AND m.season_id = f.season_id
LEFT JOIN allocations a ON a.user_id = u.id AND a.function_id = sqlc.arg(function_id)::bigint
WHERE m.left_at IS NULL
  AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
  AND se.organization_id = sqlc.arg(organization_id)::bigint
ORDER BY u.name;

-- name: SoldBySellerInFunction :one
-- Base del cupo consumido: tickets vivos de ventas no-cortesia, las comunes
-- y las de 50% por separado (cada una gasta su propio cupo).
SELECT
  COUNT(*) FILTER (WHERE NOT t.discounted)::bigint AS regular,
  COUNT(*) FILTER (WHERE t.discounted)::bigint AS discounted
FROM tickets t
JOIN sales s ON t.sale_id = s.id
JOIN functions f ON f.id = s.function_id
JOIN seasons se ON se.id = f.season_id
WHERE s.seller_id = sqlc.arg(seller_id)::bigint
  AND s.function_id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint
  AND NOT s.is_comp
  AND t.status <> 'void';

-- name: GetAllocationQty :one
-- Solo cuenta si la persona entra en el reparto de esa funcion: un cupo de
-- un rol que se saco del reparto no habilita a vender.
SELECT a.quantity, a.discounted FROM allocations a
JOIN functions f ON f.id = a.function_id
JOIN seasons se ON se.id = f.season_id
JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
WHERE m.left_at IS NULL
  AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
  AND a.user_id = sqlc.arg(user_id)::bigint
  AND a.function_id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint;

-- name: SumAllocations :one
-- Cuenta lo mismo que muestra el tablero: solo cupos de coristas activas. Si
-- a alguien le cambian el rol o la desactivan, su fila queda invisible en
-- pantalla; contarla aca hacia que el total validado no coincidiera con el
-- total en pantalla y que asignar el ultimo cupo fallara con numeros que no
-- estaban en ningun lado.
SELECT COALESCE(SUM(a.quantity + a.discounted), 0)::bigint
FROM allocations a
JOIN functions f ON f.id = a.function_id
JOIN seasons se ON se.id = f.season_id
JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
WHERE a.function_id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint
  AND m.left_at IS NULL
  AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id);

-- name: FunctionSeats :one
-- Los lugares de una funcion, para que el reparto no prometa mas de lo que
-- hay. active: entradas vivas (todas ocupan lugar, cortesias incluidas).
-- reparto_sold: de esas, las que cada persona del reparto vendio contra su
-- cupo. assigned: lo que el reparto tiene tomado, sin bajar de lo vendido.
-- Lo vendido por fuera del reparto (direccion, cortesias) es active -
-- reparto_sold, y la funcion tiene comprometidos eso + assigned.
WITH reparto AS (
  SELECT a.user_id, a.quantity, a.discounted
  FROM allocations a
  JOIN functions f ON f.id = a.function_id
  JOIN seasons se ON se.id = f.season_id
  JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
  WHERE a.function_id = sqlc.arg(function_id)::bigint
    AND se.organization_id = sqlc.arg(organization_id)::bigint
    AND m.left_at IS NULL
    AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
),
vivas AS (
  SELECT s.seller_id, s.is_comp, t.discounted
  FROM tickets t
  JOIN sales s ON t.sale_id = s.id
  JOIN functions f ON f.id = s.function_id
  JOIN seasons se ON se.id = f.season_id
  WHERE s.function_id = sqlc.arg(function_id)::bigint
    AND se.organization_id = sqlc.arg(organization_id)::bigint
    AND t.status <> 'void'
),
por_persona AS (
  SELECT r.quantity, r.discounted,
    (SELECT count(*) FROM vivas v WHERE v.seller_id = r.user_id AND NOT v.is_comp AND NOT v.discounted) AS sold,
    (SELECT count(*) FROM vivas v WHERE v.seller_id = r.user_id AND NOT v.is_comp AND v.discounted) AS discounted_sold
  FROM reparto r
)
SELECT
  (SELECT count(*) FROM vivas)::bigint AS active,
  COALESCE((SELECT SUM(p.sold + p.discounted_sold) FROM por_persona p), 0)::bigint AS reparto_sold,
  COALESCE((SELECT SUM(GREATEST(p.quantity, p.sold) + GREATEST(p.discounted, p.discounted_sold)) FROM por_persona p), 0)::bigint AS assigned;

-- name: DeleteAllocationsForUser :exec
-- Al salir del rol de corista (o al desactivarse) se le sueltan los cupos:
-- si no, quedan reservando lugares que nadie puede vender ni ver.
DELETE FROM allocations a
USING users u
WHERE u.id = a.user_id
  AND a.user_id = sqlc.arg(user_id)::bigint
  AND u.organization_id = sqlc.arg(organization_id)::bigint;

-- name: MyAllocations :many
-- Cupo y avance de la corista logueada, por funcion (C8: /api/me/allocations).
SELECT
  a.function_id,
  f.name AS function_name,
  f.venue,
  f.starts_at,
  a.quantity AS assigned,
  (SELECT COUNT(*) FROM tickets t JOIN sales s ON t.sale_id = s.id
   WHERE s.seller_id = a.user_id AND s.function_id = a.function_id
     AND NOT s.is_comp AND NOT t.discounted AND t.status <> 'void')::bigint AS sold,
  a.discounted,
  (SELECT COUNT(*) FROM tickets t JOIN sales s ON t.sale_id = s.id
   WHERE s.seller_id = a.user_id AND s.function_id = a.function_id
     AND NOT s.is_comp AND t.discounted AND t.status <> 'void')::bigint AS discounted_sold
FROM allocations a
JOIN functions f ON a.function_id = f.id
JOIN seasons se ON se.id = f.season_id
JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
WHERE a.user_id = sqlc.arg(user_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint
  AND m.left_at IS NULL
  AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
ORDER BY f.starts_at;

-- name: GetPublicTicket :one
-- Todo lo que necesita la pagina publica de UNA entrada (/t/{code}).
-- SIN organization_id a proposito: es publica, no hay sesion, y el codigo
-- firmado ya identifica la venta (C17 §A.2).
SELECT
  t.code,
  t.status,
  t.discounted,
  s.buyer_name,
  s.quantity AS sale_quantity,
  s.is_comp,
  s.voided_at,
  seller.name AS seller_name,
  f.name AS function_name,
  f.venue,
  f.starts_at,
  (SELECT count(*) FROM tickets t2 WHERE t2.sale_id = t.sale_id AND t2.id <= t.id)::bigint AS ticket_index
FROM tickets t
JOIN sales s ON t.sale_id = s.id
JOIN users seller ON s.seller_id = seller.id
JOIN functions f ON s.function_id = f.id
WHERE t.code = sqlc.arg(code)::text;

-- name: IsAllocationEligible :one
-- Si a esta persona se le puede asignar cupo en esta funcion: sigue en la
-- temporada y su rol esta en el reparto.
SELECT EXISTS (
  SELECT 1 FROM season_members m
  JOIN functions f ON f.season_id = m.season_id
  JOIN seasons se ON se.id = f.season_id
  WHERE f.id = sqlc.arg(function_id)::bigint
    AND m.user_id = sqlc.arg(user_id)::bigint
    AND se.organization_id = sqlc.arg(organization_id)::bigint
    AND m.left_at IS NULL
    AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
)::boolean;

-- name: SetFunctionAllocationRoles :exec
UPDATE functions f SET allocation_roles = sqlc.arg(roles)::text[]
FROM seasons se
WHERE se.id = f.season_id
  AND f.id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint;

-- name: IneligibleAllocationsWithSales :many
-- Quienes tienen cupo en la funcion, ya vendieron, y quedarian fuera del
-- reparto: a esas no se les puede sacar el cupo.
SELECT u.name, sold.n AS sold
FROM allocations a
JOIN users u ON u.id = a.user_id
JOIN functions f ON f.id = a.function_id
JOIN seasons se ON se.id = f.season_id
LEFT JOIN season_members m ON m.user_id = a.user_id AND m.season_id = f.season_id
CROSS JOIN LATERAL (
  SELECT COUNT(*)::bigint AS n FROM tickets t JOIN sales s ON t.sale_id = s.id
  WHERE s.seller_id = a.user_id AND s.function_id = f.id
    AND NOT s.is_comp AND t.status <> 'void'
) sold
WHERE a.function_id = sqlc.arg(function_id)::bigint
  AND se.organization_id = sqlc.arg(organization_id)::bigint
  AND NOT (m.id IS NOT NULL AND m.left_at IS NULL
           AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id))
  AND sold.n > 0
ORDER BY u.name;

-- name: DeleteIneligibleAllocations :exec
-- Suelta los cupos de quien ya no entra en el reparto (cambio de rol, rol
-- sacado del reparto, rol propio borrado). Si quedaran, volverian a aparecer
-- al reincluir el rol y podrian sumar mas que la capacidad. Con user_id o
-- function_id en NULL abarca a todas o a todas las funciones.
DELETE FROM allocations a
USING functions f, seasons se
WHERE f.id = a.function_id AND se.id = f.season_id
  AND se.organization_id = sqlc.arg(organization_id)::bigint
  AND (sqlc.narg(user_id)::bigint IS NULL OR a.user_id = sqlc.narg(user_id)::bigint)
  AND (sqlc.narg(function_id)::bigint IS NULL OR a.function_id = sqlc.narg(function_id)::bigint)
  AND NOT EXISTS (
    SELECT 1 FROM season_members m
    WHERE m.user_id = a.user_id AND m.season_id = f.season_id
      AND m.left_at IS NULL
      AND cupo_habilitado(f.allocation_roles, m.role, m.custom_role_id)
  );
