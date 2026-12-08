import { Fragment, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import { ApiError, api } from '../api/client'
import type { ShowFunction } from '../api/client'
import { repartirPorIgual } from '../lib/reparto'
import { Button } from '../ui/Button'
import { Stepper } from '../ui/Stepper'
import { Row } from '../ui/Row'
import { Status } from '../ui/Status'

/**
 * Tablero de asignacion de cupos de una funcion (C8; sistema B en C19):
 * a qué roles se les reparte (C22: coristas por defecto; se puede sumar
 * dirección o un rol propio), cuánto se repartió del cupo, una fila por
 * persona con stepper, y
 * guardado en batch. Debajo de cada persona, las entradas con 50% que le da
 * dirección: van aparte de su cupo pero ocupan lugar en la función. El "−" se frena en lo ya vendido.
 * Lo que dirección vendió por fuera del reparto también ocupa lugar: se
 * reparte lo que queda. Si el reparto no entra en la sala, avisa y ofrece
 * ampliar el cupo de la función (dirección sabe si entra más gente). Con `soloLectura` (la
 * función ya pasó) muestra el reparto como quedó, sin nada que tocar.
 * `onCambios` avisa si hay cambios sin guardar.
 */
export function AllocationsEditor({
  fn,
  soloLectura = false,
  onCambios,
}: {
  fn: Pick<ShowFunction, 'id'>
  soloLectura?: boolean
  onCambios?: (hay: boolean) => void
}) {
  const queryClient = useQueryClient()
  const [drafts, setDrafts] = useState<Record<number, number>>({})
  // Entradas con 50% por persona, sin guardar. `conMedias`: a quién se le
  // abrió la línea para darle, aunque todavía tenga 0.
  const [draftsMedias, setDraftsMedias] = useState<Record<number, number>>({})
  const [conMedias, setConMedias] = useState<number[]>([])
  const [error, setError] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  // El reparto anterior a "Repartir por igual", para poder deshacerlo.
  const [antesDeIgualar, setAntesDeIgualar] = useState<Record<number, number> | null>(null)

  const board = useQuery({
    queryKey: ['function-allocations', fn.id],
    queryFn: () => api.functionAllocations(fn.id),
  })

  const roles = useMutation({
    meta: { exito: 'Listo: cambió a quién se le reparte' },
    mutationFn: (keys: string[]) => api.putAllocationRoles(fn.id, keys),
    onSuccess: () => {
      setError(null)
      void queryClient.invalidateQueries({ queryKey: ['function-allocations', fn.id] })
      void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
      void queryClient.invalidateQueries({ queryKey: ['functions-summary'] })
      void queryClient.invalidateQueries({ queryKey: ['home'] })
      void queryClient.invalidateQueries({ queryKey: ['direccion'] })
      void queryClient.invalidateQueries({ queryKey: ['team'] })
      void queryClient.invalidateQueries({ queryKey: ['seasons-overview'] })
    },
    onError: (err) =>
      setError(err instanceof ApiError ? err.message : 'No se pudo cambiar a quién se le reparte.'),
  })

  const save = useMutation({
    meta: { exito: 'Reparto guardado' },
    mutationFn: (entries: Array<{ user_id: number; quantity: number; discounted: number }>) =>
      api.putAllocations(fn.id, entries),
    onSuccess: () => {
      setError(null)
      setDrafts({})
      setDraftsMedias({})
      setConMedias([])
      setAntesDeIgualar(null)
      setSaved(true)
      setTimeout(() => setSaved(false), 2500)
      void queryClient.invalidateQueries({ queryKey: ['function-allocations', fn.id] })
      void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
      // Repartir el cupo puede cerrar la alerta de Dirección (C9).
      void queryClient.invalidateQueries({ queryKey: ['attention'] })
      void queryClient.invalidateQueries({ queryKey: ['functions-summary'] })
      void queryClient.invalidateQueries({ queryKey: ['home'] })
      void queryClient.invalidateQueries({ queryKey: ['direccion'] })
      void queryClient.invalidateQueries({ queryKey: ['team'] })
      void queryClient.invalidateQueries({ queryKey: ['seasons-overview'] })
    },
    onError: (err) =>
      setError(err instanceof ApiError ? err.message : 'No se pudieron guardar las asignaciones.'),
  })

  // Ampliar el cupo de la función desde el aviso de límite. Después, si hay
  // cambios, se guarda el reparto.
  const ampliar = useMutation({
    meta: { exito: 'Cupo ampliado' },
    mutationFn: (capacity: number) => api.updateFunction(fn.id, { capacity }),
    onSuccess: () => {
      setError(null)
      void queryClient.invalidateQueries({ queryKey: ['function-allocations', fn.id] })
      void queryClient.invalidateQueries({ queryKey: ['functions'] })
      void queryClient.invalidateQueries({ queryKey: ['functions-summary'] })
      void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
      void queryClient.invalidateQueries({ queryKey: ['attention'] })
      void queryClient.invalidateQueries({ queryKey: ['home'] })
      void queryClient.invalidateQueries({ queryKey: ['direccion'] })
      void queryClient.invalidateQueries({ queryKey: ['seasons-overview'] })
      if (dirty) guardar()
    },
    onError: (err) => setError(err instanceof ApiError ? err.message : 'No se pudo ampliar el cupo.'),
  })

  // Solo cuentan los cambios de quien sigue en el tablero: si se sacó su rol
  // del reparto, su borrador ya no aplica.
  const pendientes = (board.data?.allocations ?? []).filter(
    (r) =>
      (drafts[r.user_id] !== undefined && drafts[r.user_id] !== r.assigned) ||
      (draftsMedias[r.user_id] !== undefined && draftsMedias[r.user_id] !== r.discounted),
  )
  const dirty = pendientes.length > 0
  useEffect(() => onCambios?.(dirty), [dirty, onCambios])

  if (board.isPending) return <p className="rs">Cargando el reparto…</p>
  if (!board.data) return <p className="st st--bad">No se pudo cargar el tablero.</p>

  const rows = board.data.allocations
  const elegidos = board.data.roles
  const opciones = board.data.role_options

  // A quién se le reparte: un botón por rol que vende. Se guarda al tocarlo;
  // quien queda afuera pierde su cupo (el server frena si ya vendió).
  function alternarRol(key: string) {
    const siguiente = elegidos.includes(key) ? elegidos.filter((k) => k !== key) : [...elegidos, key]
    if (siguiente.length === 0) return
    setAntesDeIgualar(null)
    roles.mutate(siguiente)
  }
  const selectorDeRoles = (
    <div className="reparto-roles">
      <span className="reparto-roles__t">Se reparte a</span>
      <div className="reparto-roles__ops" role="group" aria-label="Roles que reciben entradas">
        {opciones.map((o) => {
          const activo = elegidos.includes(o.key)
          const ultimo = activo && elegidos.length === 1
          return (
            <button
              key={o.key}
              type="button"
              aria-pressed={activo}
              disabled={soloLectura || roles.isPending || ultimo}
              title={ultimo ? 'Tiene que quedar al menos un rol' : undefined}
              onClick={() => alternarRol(o.key)}
            >
              {o.label}
            </button>
          )
        })}
      </div>
    </div>
  )

  if (rows.length === 0) {
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s3)' }}>
        {selectorDeRoles}
        {error && (
          <p className="st st--bad" role="alert">
            {error}
          </p>
        )}
        <p className="rs">Nadie activo en esta temporada tiene esos roles.</p>
      </div>
    )
  }

  const value = (userId: number, assigned: number) => drafts[userId] ?? assigned
  const medias = (userId: number, discounted: number) => draftsMedias[userId] ?? discounted
  // Lugar que tiene tomado cada una: su cupo, o lo vendido si dirección le
  // sumó entradas de más (como cuenta el server).
  const tomadoPor = (r: (typeof rows)[number]) =>
    Math.max(value(r.user_id, r.assigned), r.sold) + Math.max(medias(r.user_id, r.discounted), r.discounted_sold)
  const totalMedias = rows.reduce((acc, r) => acc + medias(r.user_id, r.discounted), 0)
  // Las con 50% ocupan lugar: cuentan en lo repartido de la función.
  const totalAssigned = rows.reduce((acc, r) => acc + tomadoPor(r), 0)
  const totalSold = rows.reduce((acc, r) => acc + r.sold + r.discounted_sold, 0)
  // Lo vendido por fuera del reparto (dirección, cortesías) ya ocupa lugar:
  // se reparte lo que queda de la sala.
  const capacity = board.data.capacity
  const fuera = board.data.sold_outside
  const paraRepartir = Math.max(capacity - fuera, 0)
  const tomados = fuera + totalAssigned
  const faltan = Math.max(tomados - capacity, 0)
  const overCapacity = faltan > 0
  // Si ya estaba pasada (dirección vendió después de repartir), se puede
  // guardar mientras no empeore: así se va bajando.
  const tomadosGuardados =
    fuera + rows.reduce((acc, r) => acc + Math.max(r.assigned, r.sold) + Math.max(r.discounted, r.discounted_sold), 0)
  const empeora = overCapacity && tomados > tomadosGuardados
  const unassigned = Math.max(paraRepartir - totalAssigned, 0)

  const iguales = repartirPorIgual(Math.max(paraRepartir - totalMedias, 0), rows.map((r) => r.sold))
  function guardar() {
    save.mutate(
      pendientes.map((r) => ({
        user_id: r.user_id,
        quantity: value(r.user_id, r.assigned),
        discounted: medias(r.user_id, r.discounted),
      })),
    )
  }
  const yaIgualado = rows.every((r, i) => value(r.user_id, r.assigned) === iguales[i])
  function repartirIgual() {
    setAntesDeIgualar(drafts)
    setDrafts(Object.fromEntries(rows.map((r, i) => [r.user_id, iguales[i]])))
    setSaved(false)
  }
  const menos = Math.min(...iguales)
  const mas = Math.max(...iguales)
  const resultadoIgual =
    menos === mas
      ? `${menos} para cada persona`
      : mas - menos === 1
        ? `Entre ${menos} y ${mas} para cada persona`
        : `Entre ${menos} y ${mas} para cada persona, porque nadie baja de lo que ya vendió`

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s3)' }}>
      {selectorDeRoles}
      <div>
        <div className="tile__meta">
          <span className="tile__q">
            {totalAssigned} <em>de {paraRepartir} repartidas{totalMedias > 0 ? ` (${totalMedias} con 50%)` : ''} · {totalSold} vendidas</em>
          </span>
          {soloLectura ? (
            <Status tone="mute">Ya pasó</Status>
          ) : overCapacity ? (
            <Status tone="bad">Te pasaste por {faltan}</Status>
          ) : unassigned > 0 ? (
            <Status tone="warn">Sin repartir · {unassigned}</Status>
          ) : (
            <Status tone="ok">Repartida</Status>
          )}
        </div>
        <div className="tile__bar" aria-hidden>
          <i className={overCapacity ? 'tk' : undefined} style={{ width: `${Math.min(100, (tomados / capacity) * 100)}%` }} />
        </div>
        {fuera > 0 && (
          <p className="rs" style={{ whiteSpace: 'normal', margin: 'var(--s1) 0 0' }}>
            La sala es de {capacity}: {fuera} ya se {fuera === 1 ? 'vendió' : 'vendieron'} por fuera del reparto
            (dirección y cortesías), así que quedan {paraRepartir} para repartir.
          </p>
        )}
      </div>

      {overCapacity && !soloLectura && (
        <div className="limite" role="alert">
          <p className="limite__t">Llegaste al límite de la sala</p>
          <p className="rs" style={{ whiteSpace: 'normal', margin: 0 }}>
            La función es para {capacity} personas y con este reparto harían falta {tomados}
            {fuera > 0 ? ` (${fuera} vendidas por fuera + ${totalAssigned} repartidas)` : ''}. Las coristas no van a
            poder vender {faltan === 1 ? 'la última entrada' : `las últimas ${faltan}`}.
          </p>
          <p className="rs" style={{ whiteSpace: 'normal', margin: 0 }}>
            Si en la sala entra más gente, ampliá el cupo. Si no, bajá alguna asignación.
          </p>
          <Button disabled={ampliar.isPending || save.isPending} onClick={() => ampliar.mutate(tomados)}>
            {ampliar.isPending ? 'Ampliando…' : `Ampliar el cupo a ${tomados}${empeora ? ' y guardar' : ''}`}
          </Button>
        </div>
      )}

      {soloLectura && (
        <p className="rs" style={{ whiteSpace: 'normal', margin: 0 }}>
          Esta función ya pasó: el reparto quedó así y no se puede cambiar.
        </p>
      )}

      {error && (
        <p className="st st--bad" role="alert">
          {error}
        </p>
      )}

      {!soloLectura && (
        <div className="reparto-igual">
          <Button disabled={yaIgualado} onClick={repartirIgual}>
            Repartir por igual
          </Button>
          {antesDeIgualar !== null && (
            <span className="rs">
              {resultadoIgual}. Falta guardar.{' '}
              <button
                type="button"
                className="card__a"
                onClick={() => {
                  setDrafts(antesDeIgualar)
                  setAntesDeIgualar(null)
                }}
              >
                Deshacer
              </button>
            </span>
          )}
        </div>
      )}

      <div className="mini">
        {rows.map((row) => {
          const current = value(row.user_id, row.assigned)
          const mediasActual = medias(row.user_id, row.discounted)
          const lineaMedias = mediasActual > 0 || row.discounted_sold > 0 || conMedias.includes(row.user_id)
          return (
            <Fragment key={row.user_id}>
              <Row
                title={row.seller_name}
                sub={
                  current > 0 ? (
                    <>
                      Vendió {row.sold} de {current}
                      <div className="tile__bar" aria-hidden>
                        <i style={{ width: `${Math.min(100, (row.sold / current) * 100)}%` }} />
                      </div>
                    </>
                  ) : (
                    'Sin cupo'
                  )
                }
                amount={soloLectura ? String(current) : undefined}
                status={
                  soloLectura ? undefined : (
                    <Stepper
                      value={current}
                      min={row.sold}
                      onChange={(n) => {
                        setDrafts({ ...drafts, [row.user_id]: n })
                        setAntesDeIgualar(null)
                      }}
                    />
                  )
                }
              />
              {lineaMedias ? (
                <div className="reparto-medias">
                  <div>
                    <span className="reparto-medias__t">Con 50%</span>
                    <span className="rs">
                      {row.discounted_sold > 0 ? `Usó ${row.discounted_sold} de ${mediasActual}` : 'Aparte de su cupo'}
                    </span>
                  </div>
                  {soloLectura ? (
                    <span className="rn">{mediasActual}</span>
                  ) : (
                    <Stepper
                      value={mediasActual}
                      min={row.discounted_sold}
                      onChange={(n) => setDraftsMedias({ ...draftsMedias, [row.user_id]: n })}
                    />
                  )}
                </div>
              ) : (
                !soloLectura && (
                  <button
                    type="button"
                    className="card__a reparto-medias__dar"
                    onClick={() => setConMedias([...conMedias, row.user_id])}
                  >
                    + Darle entradas con 50%
                  </button>
                )
              )}
            </Fragment>
          )
        })}
      </div>
      {!soloLectura && (
        <>
          <p className="rs" style={{ whiteSpace: 'normal', margin: 0 }}>
            El − se frena en lo ya vendido: no podés bajar un cupo por debajo de eso. Las entradas con 50% las
            puede vender sólo a quien se las des.
          </p>

          <Button
            go
            wide
            disabled={!dirty || empeora || save.isPending}
            onClick={guardar}
          >
            {save.isPending ? 'Guardando…' : saved ? 'Guardado' : 'Guardar el reparto'}
          </Button>
        </>
      )}
    </div>
  )
}
