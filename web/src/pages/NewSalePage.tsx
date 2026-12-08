import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import { ApiError, api, publicSaleURL, shortSaleURL, whatsAppURL } from '../api/client'
import type { EmailStatus, Sale, SaleListItem, ShowFunction } from '../api/client'
import { useSession } from '../auth/session'
import { useSeason } from '../season/SeasonProvider'
import { formatMoney, functionDay, functionTime, mensajeEntradas } from '../lib/format'
import { normalizeText } from '../lib/search'
import { Button } from '../ui/Button'
import { Entrada, TalonCifra } from '../ui/Entrada'
import { Menu } from '../ui/Menu'
import { Stepper } from '../ui/Stepper'
import { CobroAlVender } from './CobroAlVender'
import { SaleSheet } from './SaleSheet'

interface CreatedSale {
  sale: Sale
  publicURL: string
  emailStatus: EmailStatus
}

function ShareLinkButton({ sale, fn }: { sale: Sale; fn?: ShowFunction }) {
  // Un link y no un botón con JS: así el navegador lo abre directo, sin que
  // un bloqueador de pop-ups se interponga.
  return (
    <a
      className="btn btn--go btn--w"
      href={whatsAppURL(
        mensajeEntradas(sale.buyer_name, shortSaleURL(sale.code), fn, { cantidad: sale.quantity, cortesia: sale.is_comp }),
        sale.buyer_phone,
      )}
      target="_blank"
      rel="noopener noreferrer"
    >
      Compartir por WhatsApp
    </a>
  )
}

export function NewSalePage({ onDone }: { onDone?: () => void } = {}) {
  const { user } = useSession()
  const isAdmin = user?.role === 'admin'
  const queryClient = useQueryClient()

  const [functionId, setFunctionId] = useState('')
  const [buyerName, setBuyerName] = useState('')
  const [buyerEmail, setBuyerEmail] = useState('')
  const [buyerPhone, setBuyerPhone] = useState('')
  const [quantity, setQuantity] = useState(1)
  // De esas, cuántas con 50%: la corista, sólo las que le dio dirección.
  const [medias, setMedias] = useState(0)
  const [isComp, setIsComp] = useState(false)
  // Sobre cupo (C21): con la función agotada, dirección vende igual.
  const [sobreCupo, setSobreCupo] = useState(false)
  // Quedan lugares, pero están repartidos entre las coristas: el server
  // frena la venta de dirección y se ofrece venderla sobre cupo.
  const [repartida, setRepartida] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [created, setCreated] = useState<CreatedSale | null>(null)
  // Ya compró para esta función: en vez de hacerle otra venta, sumarle a esa.
  const [sumarA, setSumarA] = useState<SaleListItem | null>(null)
  const [sumoAlgo, setSumoAlgo] = useState(false)
  const [descartadas, setDescartadas] = useState<number[]>([])

  // Sólo las funciones de la temporada en la que se está parado: mezclar años
  // en el selector es venderle a la función equivocada.
  const { seasonId } = useSeason()
  const functions = useQuery({
    queryKey: ['functions', seasonId],
    queryFn: () => api.listFunctions(seasonId),
    enabled: seasonId !== undefined,
  })
  // Cupos asignados por direccion (C8): la corista solo vende lo suyo.
  const myAllocations = useQuery({
    queryKey: ['my-allocations'],
    queryFn: () => api.myAllocations(),
    enabled: !isAdmin,
  })

  const create = useMutation({
    meta: { exito: 'Venta registrada' },
    mutationFn: (input: Parameters<typeof api.createSale>[0]) => api.createSale(input),
    onSuccess: (result) => {
      setCreated({
        sale: result.sale,
        publicURL: publicSaleURL(result.sale.code),
        emailStatus: result.email_status,
      })
      setError(null)
      // El cupo, el progreso del hero y el listado cambiaron.
      void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
      void queryClient.invalidateQueries({ queryKey: ['functions'] })
      void queryClient.invalidateQueries({ queryKey: ['sales'] })
      void queryClient.invalidateQueries({ queryKey: ['home'] })
    },
    onError: (err) => {
      setError(err instanceof ApiError ? err.message : 'No se pudo registrar la venta.')
      if (isAdmin && err instanceof ApiError && err.code === 'no_capacity') setRepartida(true)
    },
  })

  function handleSubmit(event: FormEvent) {
    event.preventDefault()
    const fnID = Number(functionId)
    if (!fnID) {
      setError('Elegí la función.')
      return
    }
    if (buyerName.trim() === '') {
      setError('Falta el nombre de quien compra.')
      return
    }
    // El mail es obligatorio: es por donde le llega el QR.
    if (buyerEmail.trim() === '') {
      setError('Falta el mail de quien compra: ahí le llega el QR.')
      return
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(buyerEmail.trim())) {
      setError('Ese mail no parece válido. Revisalo: ahí le llega el QR.')
      return
    }
    if (!isAdmin && !isComp && !allocationFor(fnID)) {
      setError('No tenés cupo asignado para esta función. Pedile a dirección que te asigne entradas.')
      return
    }
    create.mutate({
      function_id: fnID,
      buyer_name: buyerName.trim(),
      buyer_email: buyerEmail.trim(),
      buyer_phone: buyerPhone.trim() || undefined,
      quantity,
      discounted: mediasVenta || undefined,
      is_comp: isComp || undefined,
      over_capacity: sobre || undefined,
    })
  }

  const selectedFunction = functions.data?.functions.find((f) => f.id === Number(functionId))

  const allocationFor = (fnId: number) =>
    myAllocations.data?.allocations.find((a) => a.function_id === fnId)
  const selectedAllocation = selectedFunction ? allocationFor(selectedFunction.id) : undefined
  const remainingCapacity = selectedFunction
    ? Math.max(selectedFunction.capacity - selectedFunction.sold, 0)
    : undefined
  const agotada = selectedFunction !== undefined && (remainingCapacity === 0 || repartida)
  const sobre = isAdmin && agotada && sobreCupo
  // Tope del stepper: cupo personal (corista, salvo cortesia) y capacity.
  // Sobre cupo no tiene tope de la función: lo decide dirección.
  // Entradas con 50%: dirección las vende cuando quiere; la corista, sólo las
  // que dirección le dio para esta función. Las cortesías no llevan precio.
  const mediasQueLeQuedan = selectedAllocation?.discounted_remaining ?? 0
  const puedeMedias = selectedFunction !== undefined && !isComp && (isAdmin || mediasQueLeQuedan > 0)
  const maxQty = sobre
    ? 50
    : selectedFunction
    ? isAdmin || isComp
      ? remainingCapacity
      : Math.min((selectedAllocation?.remaining ?? 0) + mediasQueLeQuedan, remainingCapacity ?? 0)
    : undefined
  const quotaLimited =
    !isAdmin && !isComp && selectedAllocation !== undefined &&
    (selectedAllocation.remaining ?? 0) + mediasQueLeQuedan <= (remainingCapacity ?? Infinity)
  // Pasada su cuota común, las que siguen tienen que ser de las con 50%.
  const minMedias = isAdmin ? 0 : Math.max(quantity - (selectedAllocation?.remaining ?? 0), 0)
  const maxMedias = isAdmin ? quantity : Math.min(quantity, mediasQueLeQuedan)
  const mediasVenta = puedeMedias ? Math.min(Math.max(medias, minMedias), maxMedias) : 0
  const precio = selectedFunction?.price_cents ?? 0
  const precioMedia = Math.floor(precio / 2)
  const total = precio * (quantity - mediasVenta) + precioMedia * mediasVenta

  // Se busca por mail si ya parece completo, si no por nombre, y recién cuando
  // se deja de escribir. Coincide sólo con el mismo mail o el mismo nombre.
  const mailCompleto = /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(buyerEmail.trim())
  const buscar = useDemorado(
    mailCompleto ? buyerEmail.trim().toLowerCase() : buyerName.trim().length >= 4 ? buyerName.trim() : '',
  )
  const yaCompro = useQuery({
    queryKey: ['ya-compro', seasonId, functionId, buscar],
    queryFn: () => api.listSales({ seasonId, functionId: Number(functionId), q: buscar }),
    enabled: functionId !== '' && buscar !== '' && !isComp && created === null,
  })
  const coincide = yaCompro.data?.sales.find(
    (s) =>
      s.voided_at === null &&
      !s.is_comp &&
      !descartadas.includes(s.id) &&
      (normalizeText(s.buyer_name) === normalizeText(buyerName.trim()) ||
        (s.buyer_email ?? '').toLowerCase() === buyerEmail.trim().toLowerCase()),
  )

  function limpiar() {
    setBuyerName('')
    setBuyerEmail('')
    setBuyerPhone('')
    setQuantity(1)
    setMedias(0)
    setIsComp(false)
    setDescartadas([])
  }

  const fichaSumar = sumarA && (
    <SaleSheet
      sale={sumarA}
      isAdmin={isAdmin}
      sumarAlAbrir
      onSumadas={() => setSumoAlgo(true)}
      onClose={() => {
        setSumarA(null)
        // Si sumó, la venta nueva ya no hace falta: el formulario queda limpio.
        if (sumoAlgo) {
          setSumoAlgo(false)
          limpiar()
          onDone?.()
        }
      }}
    />
  )

  if (created) {
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s4)' }}>
        <div>
          <span className="lbl">Venta registrada</span>
          <h1 className="pgt" style={{ marginTop: 6 }}>
            Entradas de {created.sale.buyer_name}
          </h1>
        </div>
        <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }} role="status">
          {created.emailStatus === 'sent' && `El mail con los QR ya salió para ${created.sale.buyer_email}.`}
          {created.emailStatus === 'failed' && 'El mail no salió. Compartile el link, o reintentá desde Ventas.'}
          {created.emailStatus === 'preview' &&
            `En la demo no se mandan mails: la entrada que le llegaría a ${created.sale.buyer_email} es este link.`}
          {created.emailStatus === 'none' && 'Sin mail: compartile el link, o en la puerta la buscan por nombre.'}
        </p>
        {/* Cobrar acá mismo: el comprador casi siempre paga en el momento. */}
        {!created.sale.is_comp && <CobroAlVender sale={created.sale} directoACaja={isAdmin} />}
        <ShareLinkButton
          sale={created.sale}
          fn={functions.data?.functions.find((f) => f.id === created.sale.function_id)}
        />
        <div className="dl">
          <div className="dl__r">
            <span className="dl__k">Link</span>
            <span className="dl__v" style={{ wordBreak: 'break-all' }}>
              {created.publicURL}
            </span>
          </div>
        </div>
        <Button
          wide
          onClick={() => {
            setCreated(null)
            limpiar()
          }}
        >
          Registrar otra venta
        </Button>
        {/* Dentro del popup ya estamos en la lista: cerrar alcanza. */}
        {onDone ? (
          <Button wide onClick={onDone}>
            Volver a la lista
          </Button>
        ) : (
          <Button to="/ventas">Ir a mis ventas</Button>
        )}
      </div>
    )
  }

  return (
    <>
      <form noValidate onSubmit={handleSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s4)' }}>
        {/* En el popup de escritorio el título ya está en la cabecera. */}
        {!onDone && <h1 className="pgt">{isComp ? 'Nueva cortesía' : 'Nueva venta'}</h1>}
        {onDone && isComp && <span className="lbl">Cortesía</span>}

        {error && (
          <p className="alert" role="alert">
            {error}
          </p>
        )}

        {/* La entrada se va escribiendo mientras se carga la venta. */}
        <Entrada
          tono={selectedFunction ? 'ticket' : 'vacia'}
          label={
            selectedFunction
              ? `${functionDay(selectedFunction.starts_at)} · ${functionTime(selectedFunction.starts_at)}`
              : 'Entrada'
          }
          nombre={selectedFunction ? (selectedFunction.name ?? selectedFunction.venue) : 'Elegí la función'}
          datos={buyerName.trim() ? `Para ${buyerName.trim()}` : 'Para…'}
          talon={
            <TalonCifra
              label={`${quantity} ${quantity === 1 ? 'entrada' : 'entradas'}${mediasVenta > 0 ? ` · ${mediasVenta} −50%` : ''}`}
              valor={isComp ? 'Cortesía' : formatMoney(total)}
            />
          }
        />

        <div>
          <span className="lbl">Función</span>
          <div style={{ marginTop: 7 }}>
            <Menu
              trigger="field"
              ariaLabel="Función"
              label={
                selectedFunction
                  ? `${functionDay(selectedFunction.starts_at)} · ${functionTime(selectedFunction.starts_at)}`
                  : 'Elegí la función…'
              }
              value={functionId === '' ? undefined : functionId}
              groups={[
                {
                  options: (functions.data?.functions ?? []).map((fn) => {
                    const cupo = allocationFor(fn.id)
                    const cuando = `${functionDay(fn.starts_at)} · ${functionTime(fn.starts_at)}`
                    return {
                      id: String(fn.id),
                      label: fn.name ?? fn.venue,
                      // El cupo que le queda a la corista es lo que decide si
                      // puede vender: va como contexto de cada opción, no
                      // escondido detrás de un "disabled" sin explicación.
                      hint: isAdmin
                        ? cuando
                        : `${cuando} · te quedan ${cupo?.remaining ?? 0} de ${cupo?.assigned ?? 0}` +
                          (cupo?.discounted_remaining ? ` · ${cupo.discounted_remaining} con 50%` : ''),
                      disabled: !isAdmin && !cupo,
                      disabledReason: `${cuando} · dirección todavía no te asignó cupo`,
                      onSelect: () => {
                        setFunctionId(String(fn.id))
                        setRepartida(false)
                      },
                    }
                  }),
                },
              ]}
            />
          </div>
          {!isAdmin && selectedAllocation && !isComp && (
            <p className="rs" style={{ margin: '6px 0 0' }}>
              Te quedan {selectedAllocation.remaining} de {selectedAllocation.assigned} para esta función
              {mediasQueLeQuedan > 0 && ` · y ${mediasQueLeQuedan} con 50% que te dio dirección`}
            </p>
          )}
        </div>

        <div>
          <span className="lbl">Comprador</span>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s1)', marginTop: 7 }}>
            <input
              className="field__input"
              style={{ marginTop: 0 }}
              type="text"
              value={buyerName}
              onChange={(e) => setBuyerName(e.target.value)}
              placeholder="Nombre y apellido"
              aria-label="Nombre y apellido de quien compra"
            />
            <input
              className="field__input"
              style={{ marginTop: 0 }}
              type="email"
              value={buyerEmail}
              onChange={(e) => setBuyerEmail(e.target.value)}
              autoCapitalize="none"
              autoCorrect="off"
              inputMode="email"
              placeholder="Mail"
              required
              aria-required="true"
              aria-label="Mail de quien compra"
            />
            <input
              className="field__input"
              style={{ marginTop: 0 }}
              type="tel"
              value={buyerPhone}
              onChange={(e) => setBuyerPhone(e.target.value)}
              inputMode="tel"
              placeholder="Teléfono (opcional)"
              aria-label="Teléfono de quien compra (opcional)"
            />
          </div>
          <p className="rs" style={{ margin: '6px 0 0', whiteSpace: 'normal' }}>
            Al mail le llega el QR. Después también podés compartirle el link por WhatsApp.
          </p>
        </div>

        {coincide && (
          <div className="sobrecupo" role="status">
            <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
              <strong>
                {coincide.buyer_name} ya tiene {coincide.quantity} {coincide.quantity === 1 ? 'entrada' : 'entradas'}
              </strong>{' '}
              para esta función{isAdmin ? ` (vendió ${coincide.seller_name})` : ''}. Si viene con alguien más, sumale a esa
              venta: sigue con un solo link.
            </p>
            <div style={{ display: 'flex', gap: 'var(--s1)', flexWrap: 'wrap' }}>
              <Button go onClick={() => setSumarA(coincide)}>
                Sumarle a esa venta
              </Button>
              <Button onClick={() => setDescartadas((prev) => [...prev, coincide.id])}>Es otra persona</Button>
            </div>
          </div>
        )}

        <div>
          <span className="lbl">Cantidad</span>
          <div className="card" style={{ marginTop: 7, padding: 'var(--s2) var(--s3)', display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 'var(--s3)' }}>
            <Stepper
              value={quantity}
              onChange={setQuantity}
              min={1}
              max={maxQty}
              maxReason={quotaLimited ? 'Llegaste a tu cupo. Si necesitás más, pedile a dirección.' : 'No queda más cupo en la función.'}
            />
            <div style={{ textAlign: 'right' }} aria-live="polite">
              <span className="lbl">Total</span>
              <div className="rn" style={{ fontSize: 17 }}>
                {isComp ? 'Cortesía' : formatMoney(total)}
              </div>
            </div>
          </div>
          {puedeMedias && (
            <div className="card venta-medias">
              <div>
                <span className="venta-medias__t">De esas, con 50%</span>
                <span className="rs">
                  {formatMoney(precioMedia)} cada una
                  {!isAdmin && ` · te ${mediasQueLeQuedan === 1 ? 'queda' : 'quedan'} ${mediasQueLeQuedan} de dirección`}
                </span>
              </div>
              <Stepper
                value={mediasVenta}
                onChange={setMedias}
                min={minMedias}
                max={maxMedias}
                maxReason={
                  maxMedias === quantity ? 'No pueden ser más que las entradas.' : 'No te quedan más con 50%: te las da dirección.'
                }
              />
            </div>
          )}
          {mediasVenta > 0 && (
            <div className="dl" style={{ marginTop: 'var(--s1)' }}>
              {quantity - mediasVenta > 0 && (
                <div className="dl__r">
                  <span className="dl__k">
                    {quantity - mediasVenta} × {formatMoney(precio)}
                  </span>
                  <span className="dl__v">{formatMoney(precio * (quantity - mediasVenta))}</span>
                </div>
              )}
              <div className="dl__r">
                <span className="dl__k">
                  {mediasVenta} con 50% × {formatMoney(precioMedia)}
                </span>
                <span className="dl__v">{formatMoney(precioMedia * mediasVenta)}</span>
              </div>
            </div>
          )}
        </div>

        {isAdmin && agotada && (
          <div className={`sobrecupo${sobre ? ' sobrecupo--on' : ''}`}>
            <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
              {sobre
                ? `Va por encima de las ${selectedFunction?.capacity} entradas de la función: queda marcada como sobre cupo.`
                : repartida
                  ? 'Los lugares que quedan ya son de las coristas. Si igual tiene que entrar alguien, vendela sobre cupo.'
                  : `La función está agotada (${selectedFunction?.sold} de ${selectedFunction?.capacity}). Si igual tiene que entrar alguien, vendela sobre cupo.`}
            </p>
            <Button onClick={() => setSobreCupo(!sobreCupo)}>{sobre ? 'No vender sobre cupo' : 'Vender sobre cupo'}</Button>
          </div>
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s1)' }}>
          {isAdmin && (
            <Button wide onClick={() => setIsComp(!isComp)}>
              {isComp ? 'Volver a venta común' : 'Marcar como cortesía'}
            </Button>
          )}
          <Button go wide type="submit" disabled={create.isPending}>
            {create.isPending ? 'Registrando…' : isComp ? 'Emitir cortesía' : sobre ? 'Registrar sobre cupo' : 'Registrar venta'}
          </Button>
        </div>
      </form>
      {/* Fuera del form: los eventos de un portal suben por el árbol de React,
          y el submit de la ficha no tiene que registrar una venta. */}
      {fichaSumar}
    </>
  )
}

/** El valor, recién cuando deja de cambiar por un rato: no buscar por letra. */
function useDemorado(valor: string, ms = 400): string {
  const [demorado, setDemorado] = useState(valor)
  useEffect(() => {
    const t = setTimeout(() => setDemorado(valor), ms)
    return () => clearTimeout(t)
  }, [valor, ms])
  return demorado
}
