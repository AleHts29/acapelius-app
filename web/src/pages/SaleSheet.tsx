import { useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query'

import { ApiError, api, publicSaleURL, shortSaleURL, telefonoWhatsApp, whatsAppURL } from '../api/client'
import type { EmailStatus, PaymentMethod, Sale, SaleListItem, SalePayments } from '../api/client'
import {
  dayLabel,
  daysAgo,
  centavosAMonto,
  cuantasEntradas,
  escribirMonto,
  formatMoney,
  functionDay,
  functionTime,
  mensajeEntradas,
  pesosToCents,
} from '../lib/format'
import { useIsDesktop } from '../lib/viewport'
import { useSeason } from '../season/SeasonProvider'
import { Menu } from '../ui/Menu'
import { Button, Seg } from '../ui/Button'
import { DataList } from '../ui/DataList'
import { Figure } from '../ui/Figure'
import { Label } from '../ui/Label'
import { Row } from '../ui/Row'
import { Modal } from '../ui/Modal'
import { Sheet } from '../ui/Sheet'
import { SaleStatus } from '../ui/Status'
import { Stepper } from '../ui/Stepper'

/** La clave del listado: el detalle la invalida cuando cambia algo. */
export const salesQueryKey = ['sales'] as const

/**
 * El detalle de una venta (C19 §5.2): popup en escritorio, hoja en celular.
 * Si falta cobrar, eso va primero: cuánto falta y dos botones. Cobrar NO cierra
 * el popup: confirma en palabras, muestra el cobro y deja quitarlo si fue sin
 * querer. También: copiar el link, reenviar el QR y anular.
 */
export function SaleSheet({
  sale: saleInicial,
  isAdmin,
  onClose,
  sumarAlAbrir = false,
  onSumadas,
}: {
  sale: SaleListItem
  isAdmin: boolean
  onClose: () => void
  /** Abrir directo en "Sumar entradas" (el atajo de Nueva venta). */
  sumarAlAbrir?: boolean
  /** Avisa que se le sumaron entradas. */
  onSumadas?: () => void
}) {
  const escritorio = useIsDesktop()
  const queryClient = useQueryClient()
  // El detalle se queda con su propia copia de la venta: registrar o quitar un
  // cobro devuelve la venta ya recalculada, así que los números de acá se
  // actualizan sin esperar a que la lista de atrás se refresque.
  const [sale, setSale] = useState(saleInicial)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [confirmVoid, setConfirmVoid] = useState(false)
  const [parcialAbierto, setParcialAbierto] = useState(false)
  const [monto, setMonto] = useState('')
  const [metodo, setMetodo] = useState<PaymentMethod>('cash')
  const [editando, setEditando] = useState(false)
  // Si dirección la pasó de función: cuándo y entre cuáles, para mirar si la
  // puerta de cada una ya tiene el cambio.
  const [movida, setMovida] = useState<Movida | null>(null)
  // Viene con alguien más: sumarle entradas a esta misma venta.
  const [sumando, setSumando] = useState(sumarAlAbrir)
  // Cuántas se le sumaron con la ficha abierta: el WhatsApp lo cuenta.
  const [sumadas, setSumadas] = useState(0)
  // Alguien no viene: anular una entrada suelta (sólo dirección).
  const [anulando, setAnulando] = useState(false)

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: salesQueryKey })
    // "Te falta cobrar", "últimas ventas" y los badges salen de la home.
    void queryClient.invalidateQueries({ queryKey: ['home'] })
  }
  const fail = (err: unknown, fallback: string) =>
    setError(err instanceof ApiError ? err.message : fallback)

  const setPayment = useMutation({
    meta: { exito: 'Cobro guardado' },
    mutationFn: ({ paid, method }: { paid: boolean; method?: PaymentMethod }) =>
      api.updateSalePayment(sale.id, paid ? 'paid' : 'pending', method),
    onSuccess: ({ sale: actualizada }) => {
      setSale((prev) => ({
        ...prev,
        paid_cents: actualizada.paid_cents,
        payment_status: actualizada.payment_status,
        payment_method: actualizada.payment_method,
      }))
      setError(null)
      setNotice('La venta volvió a pendiente: se quitaron sus cobros.')
      void queryClient.invalidateQueries({ queryKey: ['sale-payments', sale.id] })
      refresh()
    },
    onError: (err) => fail(err, 'No se pudo actualizar el pago.'),
  })

  const payments = useQuery({
    queryKey: ['sale-payments', sale.id],
    queryFn: () => api.salePayments(sale.id),
    enabled: sale.voided_at === null && !sale.is_comp,
  })
  const cobros = payments.data?.payments ?? []

  const tomarRespuesta = (data: SalePayments) => {
    setSale((prev) => ({
      ...prev,
      paid_cents: data.sale.paid_cents,
      payment_status: data.sale.payment_status,
      payment_method: data.sale.payment_method,
    }))
    setError(null)
    void queryClient.invalidateQueries({ queryKey: ['sale-payments', sale.id] })
    refresh()
  }

  const addPayment = useMutation({
    meta: { exito: 'Cobro registrado' },
    mutationFn: ({ cents, method }: { cents: number; method: PaymentMethod }) =>
      api.addSalePayment(sale.id, cents, method),
    onSuccess: (data, { cents, method }) => {
      tomarRespuesta(data)
      const resta = data.sale.amount_cents - data.sale.paid_cents
      setNotice(
        `Cobro registrado: ${formatMoney(cents)} ${method === 'cash' ? 'en efectivo' : 'por transferencia'}. ` +
          (resta > 0 ? `Falta cobrar ${formatMoney(resta)}.` : 'La venta quedó paga.'),
      )
      setParcialAbierto(false)
      setMonto('')
    },
    onError: (err) => fail(err, 'No se pudo registrar el cobro.'),
  })

  const delPayment = useMutation({
    meta: { exito: 'Cobro quitado' },
    mutationFn: (paymentId: number) => api.deleteSalePayment(sale.id, paymentId),
    onSuccess: (data) => {
      tomarRespuesta(data)
      setNotice(`Cobro quitado. Falta cobrar ${formatMoney(data.sale.amount_cents - data.sale.paid_cents)}.`)
    },
    onError: (err) => fail(err, 'No se pudo quitar el cobro.'),
  })

  // Se anuló una entrada ya paga: registrar que se le devolvió su parte.
  const devolver = useMutation({
    meta: { exito: 'Devolución registrada' },
    mutationFn: ({ cents, method }: { cents: number; method: PaymentMethod }) =>
      api.refundSale(sale.id, cents, method),
    onSuccess: (data, { cents, method }) => {
      tomarRespuesta(data)
      setNotice(
        `Devolución registrada: ${formatMoney(cents)} ${method === 'cash' ? 'en efectivo' : 'por transferencia'}.`,
      )
    },
    onError: (err) => fail(err, 'No se pudo registrar la devolución.'),
  })

  const ocupado = setPayment.isPending || addPayment.isPending || delPayment.isPending || devolver.isPending

  function registrarParcial() {
    const cents = pesosToCents(monto)
    if (cents === null || cents <= 0) {
      setError('El monto no es válido. Ejemplo: 8.000 o 8.000,50.')
      return
    }
    addPayment.mutate({ cents, method: metodo })
  }

  const resend = useMutation({
    meta: { exito: false },
    mutationFn: () => api.resendSaleEmail(sale.id),
    onSuccess: ({ email_status }) => {
      refresh()
      if (email_status === 'sent') setNotice('Le volvimos a mandar el QR.')
      else if (email_status === 'preview') setNotice('En la demo no se mandan mails: abrí la entrada desde el link.')
      else setError('El email no salió. Probá de nuevo.')
    },
    onError: (err) => fail(err, 'No se pudo reenviar el email.'),
  })

  const voidSale = useMutation({
    meta: { exito: 'Venta anulada' },
    mutationFn: () => api.voidSale(sale.id),
    onSuccess: () => {
      refresh()
      onClose()
    },
    onError: (err) => fail(err, 'No se pudo anular la venta.'),
  })

  // El mismo mensaje que al vender, al número que quedó en la ficha. Sin
  // teléfono (o uno que no sirve), WhatsApp pregunta a quién mandarlo.
  const whatsapp = whatsAppURL(
    mensajeEntradas(
      sale.buyer_name,
      shortSaleURL(sale.code),
      {
        venue: sale.function_venue,
        starts_at: sale.function_starts_at,
        address: sale.function_address,
        maps_url: sale.function_maps_url,
      },
      { cantidad: sale.quantity, cortesia: sale.is_comp, sumadas: sumadas || undefined },
    ),
    sale.buyer_phone,
  )
  const conNumero = telefonoWhatsApp(sale.buyer_phone) !== ''

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(publicSaleURL(sale.code))
      setNotice('Link copiado.')
    } catch {
      setError('No se pudo copiar el link.')
    }
  }

  const viva = sale.voided_at === null
  // A una función que ya pasó no se le suman entradas (el server tampoco).
  const funcionPorVenir = new Date(sale.function_starts_at).getTime() >= Date.now() - 3 * 60 * 60 * 1000
  const cobrable = viva && !sale.is_comp
  const falta = sale.amount_cents - sale.paid_cents
  const debe = cobrable && falta > 0
  // Cobró de más: se anuló una entrada que ya estaba paga.
  const aDevolver = cobrable ? Math.max(sale.paid_cents - sale.amount_cents, 0) : 0
  const pago = cobrable && falta <= 0
  const metodoDe = (m: PaymentMethod | null) => (m === 'transfer' ? 'transferencia' : 'efectivo')

  const datos: Array<[string, ReactNode]> = [
    ['Mail', sale.buyer_email ?? 'Sin email'],
    ['Teléfono', sale.buyer_phone ?? 'Sin teléfono'],
    ['Vendió', sale.seller_name],
    ['Función', `${dayLabel(sale.function_starts_at)} · ${sale.function_name ?? sale.function_venue}`],
    ...(sale.is_comp ? [] : ([['Total', formatMoney(sale.amount_cents)]] as Array<[string, ReactNode]>)),
    ...(pago ? ([['Pagó', metodoDe(sale.payment_method)]] as Array<[string, ReactNode]>) : []),
    ['Ingreso', sale.entered === 0 ? 'todavía no' : `${sale.entered} de ${sale.quantity}`],
    ...(sale.over_capacity ? ([['Cupo', 'Sobre cupo: vendida con la función agotada']] as Array<[string, ReactNode]>) : []),
  ]

  const cuerpo = (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--s3)' }}>
      {error && (
        <p className="st st--bad" role="alert" style={{ margin: 0, whiteSpace: 'normal' }}>
          {error}
        </p>
      )}
      {notice && (
        <p className="st st--ok" role="status" style={{ margin: 0, whiteSpace: 'normal' }}>
          {notice}
        </p>
      )}

      {debe && (
        <section className="cobrar" aria-label="Cobrar">
          <Figure label="Falta cobrar" tone="warn">
            {formatMoney(falta)}
          </Figure>
          <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
            {sale.paid_cents > 0
              ? `Ya cobró ${formatMoney(sale.paid_cents)} de ${formatMoney(sale.amount_cents)}.`
              : 'Todavía no cobró nada de esta venta.'}
          </p>
          {!parcialAbierto && (
            <>
              <Label>¿Cómo pagó {formatMoney(falta)}?</Label>
              <div className="cobrar__b">
                <Button go disabled={ocupado} onClick={() => addPayment.mutate({ cents: falta, method: 'cash' })}>
                  En efectivo
                </Button>
                <Button go disabled={ocupado} onClick={() => addPayment.mutate({ cents: falta, method: 'transfer' })}>
                  Por transferencia
                </Button>
              </div>
              <button className="card__a" type="button" disabled={ocupado} onClick={() => setParcialAbierto(true)}>
                Pagó solo una parte
              </button>
            </>
          )}
          {parcialAbierto && (
            <div className="mini" style={{ padding: 'var(--s3)', display: 'flex', flexDirection: 'column', gap: 'var(--s2)' }}>
              <label className="field" style={{ margin: 0 }}>
                <span className="field__label">Cuánto cobró ($)</span>
                <input
                  className="field__input"
                  type="text"
                  inputMode="decimal"
                  value={monto}
                  onChange={(e) => setMonto(escribirMonto(e.target.value))}
                  placeholder={centavosAMonto(Math.floor(falta / 100) * 100)}
                  autoFocus
                />
              </label>
              <Seg<PaymentMethod>
                label="Método"
                value={metodo}
                onChange={setMetodo}
                options={[
                  { value: 'cash', label: 'Efectivo' },
                  { value: 'transfer', label: 'Transferencia' },
                ]}
              />
              <span className="rs">
                Falta {formatMoney(falta)} de {formatMoney(sale.amount_cents)}.
              </span>
              <div style={{ display: 'flex', gap: 'var(--s1)' }}>
                <Button onClick={() => setParcialAbierto(false)}>Cancelar</Button>
                <Button go disabled={ocupado} onClick={registrarParcial}>
                  {addPayment.isPending ? 'Registrando…' : 'Registrar cobro'}
                </Button>
              </div>
            </div>
          )}
        </section>
      )}

      {aDevolver > 0 && (
        <section className="cobrar" aria-label="Devolver">
          <Figure label="Hay que devolverle" tone="warn">
            {formatMoney(aDevolver)}
          </Figure>
          <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
            Se anuló una entrada que ya estaba paga: cobró {formatMoney(sale.paid_cents)} y ahora el total es{' '}
            {formatMoney(sale.amount_cents)}.
          </p>
          {isAdmin ? (
            <>
              <Label>¿Cómo se lo devolvieron?</Label>
              <div className="cobrar__b">
                <Button disabled={ocupado} onClick={() => devolver.mutate({ cents: aDevolver, method: 'cash' })}>
                  En efectivo
                </Button>
                <Button disabled={ocupado} onClick={() => devolver.mutate({ cents: aDevolver, method: 'transfer' })}>
                  Por transferencia
                </Button>
              </div>
            </>
          ) : (
            <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
              Cuando se lo devuelvan, dirección lo registra.
            </p>
          )}
        </section>
      )}

      {anulando ? (
        <AnularEntrada
          sale={sale}
          onCancel={() => setAnulando(false)}
          onDone={(s, devolverCents) => {
            setSale((prev) => ({
              ...prev,
              quantity: s.quantity,
              discounted_qty: s.discounted_qty,
              amount_cents: s.amount_cents,
              paid_cents: s.paid_cents,
              payment_status: s.payment_status,
              payment_method: s.payment_method,
            }))
            setAnulando(false)
            setError(null)
            setNotice(
              `Se anuló 1 entrada: ahora tiene ${s.quantity}. Su QR ya no sirve en la puerta.` +
                (devolverCents > 0 ? ` Hay que devolverle ${formatMoney(devolverCents)}.` : '') +
                (sale.buyer_email ? ' Reenviale el QR para que le queden sólo las que valen.' : ''),
            )
            void queryClient.invalidateQueries({ queryKey: ['sale-payments', sale.id] })
            void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
            void queryClient.invalidateQueries({ queryKey: ['functions'] })
            void queryClient.invalidateQueries({ queryKey: ['function-allocations', sale.function_id] })
            refresh()
          }}
        />
      ) : sumando ? (
        <SumarEntradas
          sale={sale}
          isAdmin={isAdmin}
          onCancel={() => setSumando(false)}
          onDone={(s, n, emailStatus) => {
            setSale((prev) => ({
              ...prev,
              quantity: s.quantity,
              amount_cents: s.amount_cents,
              paid_cents: s.paid_cents,
              payment_status: s.payment_status,
              payment_method: s.payment_method,
              over_capacity: s.over_capacity,
            }))
            setSumando(false)
            setSumadas((prev) => prev + n)
            setError(null)
            const mailAviso =
              emailStatus === 'sent'
                ? ' Le mandamos el mail con todas juntas.'
                : emailStatus === 'preview'
                  ? ' En la demo no se mandan mails.'
                  : emailStatus === 'failed'
                    ? ' El mail no salió: reenvialo con "Reenviar QR".'
                    : ''
            setNotice(
              `${n === 1 ? 'Se sumó 1 entrada' : `Se sumaron ${n} entradas`}. Ahora tiene ${s.quantity}.` + mailAviso,
            )
            refresh()
            onSumadas?.()
          }}
        />
      ) : editando ? (
        <EditarVenta
          sale={sale}
          onCancel={() => setEditando(false)}
          onSaved={(cambios, aviso, mov) => {
            if (mov) setMovida(mov)
            setSale((prev) => ({ ...prev, ...cambios }))
            setEditando(false)
            setError(null)
            setNotice(aviso)
            refresh()
          }}
        />
      ) : (
        <DataList rows={datos} />
      )}

      {movida && <PuertaAlDia movida={movida} />}

      {cobrable && cobros.length > 0 && (
        <div>
          <Label>Cobros</Label>
          <div className="mini" style={{ marginTop: 7 }}>
            {cobros.map((cobro) => (
              <Row
                key={cobro.id}
                title={
                  cobro.amount_cents < 0
                    ? `Devolución ${formatMoney(-cobro.amount_cents)} · ${metodoDe(cobro.method)}`
                    : `${formatMoney(cobro.amount_cents)} · ${metodoDe(cobro.method)}`
                }
                sub={`${dayLabel(cobro.created_at)} · ${cobro.by_name}`}
                status={
                  <button
                    className="card__a"
                    type="button"
                    disabled={ocupado}
                    aria-label={
                      cobro.amount_cents < 0
                        ? `Quitar la devolución de ${formatMoney(-cobro.amount_cents)}`
                        : `Quitar el cobro de ${formatMoney(cobro.amount_cents)}`
                    }
                    onClick={() => delPayment.mutate(cobro.id)}
                  >
                    Quitar
                  </button>
                }
              />
            ))}
          </div>
        </div>
      )}

      {viva && (
        <div>
          <Label>Más</Label>
          <div className="mini" style={{ marginTop: 7 }}>
            {isAdmin && funcionPorVenir && !sumando && !editando && !anulando && sale.quantity > 1 && (
              <Row
                title="Anular una entrada"
                sub="Alguien no viene: baja el total y su QR deja de servir"
                onClick={() => {
                  setNotice(null)
                  setError(null)
                  setAnulando(true)
                }}
              />
            )}
            {funcionPorVenir && !sumando && !editando && !anulando && (
              <Row
                title="Sumar entradas"
                sub="Viene con alguien más: mismo link, una entrada más"
                onClick={() => {
                  setNotice(null)
                  setError(null)
                  setSumando(true)
                }}
              />
            )}
            <Row
              title={sumadas > 0 ? 'Avisarle por WhatsApp' : 'Mandar por WhatsApp'}
              sub={
                (sumadas > 0 ? 'Con las que se sumaron · ' : '') +
                (conNumero ? `Al ${sale.buyer_phone}` : 'Sin teléfono: WhatsApp te pregunta a quién')
              }
              onClick={() => window.open(whatsapp, '_blank', 'noopener,noreferrer')}
            />
            <Row title="Copiar link de la entrada" onClick={() => void copyLink()} />
            {isAdmin && !editando && (
              <Row
                title="Editar datos"
                sub="Nombre, mail, teléfono o función"
                onClick={() => {
                  setNotice(null)
                  setEditando(true)
                }}
              />
            )}
            {pago && <Row title="Volver a pendiente" onClick={ocupado ? undefined : () => setPayment.mutate({ paid: false })} />}
            {isAdmin && (sale.entered > 0 || sale.paid_cents > 0) && (
              <Row
                title="Anular venta"
                sub={sale.entered > 0 ? 'Ya entró: no se puede anular' : 'Ya tiene cobros: quitalos antes de anular'}
                dim
              />
            )}
            {isAdmin && sale.entered === 0 && sale.paid_cents === 0 && (
              <Row
                title={confirmVoid ? '¿Seguro? Tocá de nuevo para anular' : 'Anular venta'}
                sub="Libera el cupo. No se puede deshacer"
                onClick={
                  voidSale.isPending ? undefined : () => (confirmVoid ? voidSale.mutate() : setConfirmVoid(true))
                }
              />
            )}
          </div>
        </div>
      )}
    </div>
  )

  const acciones = viva ? (
    <>
      <Button disabled={!sale.buyer_email || resend.isPending} onClick={() => resend.mutate()}>
        {resend.isPending ? 'Enviando…' : 'Reenviar QR'}
      </Button>
      {/* Mientras falte cobrar, lo naranja es cobrar. */}
      <Button go={!debe} onClick={() => window.open(publicSaleURL(sale.code), '_blank', 'noopener')}>
        Ver entrada
      </Button>
    </>
  ) : undefined

  const sub = `${cuantasEntradas(sale.quantity, sale.discounted_qty)}${
    sale.last_email_at ? ` · QR enviado ${daysAgo(sale.last_email_at)}` : ''
  }`

  return escritorio ? (
    <Modal open onClose={onClose} label="Venta" title={sale.buyer_name} sub={sub} footer={acciones}>
      {!debe && <SaleStatus sale={sale} />}
      {cuerpo}
    </Modal>
  ) : (
    <Sheet open onClose={onClose} title={sale.buyer_name} sub={sub} status={<SaleStatus sale={sale} />} actions={acciones}>
      {cuerpo}
    </Sheet>
  )
}

/** Lo que la ficha tiene que actualizar después de editar. */
type CambiosVenta = Pick<
  SaleListItem,
  | 'buyer_name'
  | 'buyer_email'
  | 'buyer_phone'
  | 'function_id'
  | 'function_name'
  | 'function_venue'
  | 'function_starts_at'
  | 'function_address'
  | 'function_maps_url'
  | 'over_capacity'
>

/**
 * Sólo dirección: corregir a nombre de quién está la venta o pasarla a otra
 * función. Las entradas y sus QR siguen siendo los mismos; si cambia la
 * función o el mail, al comprador le llega el mail de nuevo (con la fecha
 * nueva avisada). Con entradas ya ingresadas, la función no se puede cambiar.
 */
function EditarVenta({
  sale,
  onCancel,
  onSaved,
}: {
  sale: SaleListItem
  onCancel: () => void
  onSaved: (cambios: CambiosVenta, aviso: string, movida: Movida | null) => void
}) {
  const { seasonId } = useSeason()
  const [nombre, setNombre] = useState(sale.buyer_name)
  const [mail, setMail] = useState(sale.buyer_email ?? '')
  const [telefono, setTelefono] = useState(sale.buyer_phone ?? '')
  const [functionId, setFunctionId] = useState(sale.function_id)
  const [error, setError] = useState<string | null>(null)
  const [sinLugar, setSinLugar] = useState(false)

  const functions = useQuery({
    queryKey: ['functions', seasonId],
    queryFn: () => api.listFunctions(seasonId),
    enabled: seasonId !== undefined,
  })
  // Sólo las que todavía no pasaron, más la actual (aunque haya pasado).
  const limite = Date.now() - 3 * 60 * 60 * 1000
  const opciones = (functions.data?.functions ?? []).filter(
    (fn) => fn.id === sale.function_id || new Date(fn.starts_at).getTime() >= limite,
  )
  const elegida = opciones.find((fn) => fn.id === functionId)
  const yaEntro = sale.entered > 0
  const cambiaFuncion = functionId !== sale.function_id
  const cambiaMail = mail.trim().toLowerCase() !== (sale.buyer_email ?? '').toLowerCase()

  const guardar = useMutation({
    meta: { exito: false },
    mutationFn: (sobreCupo: boolean) =>
      api.updateSaleDetails(sale.id, {
        buyer_name: nombre.trim(),
        buyer_email: mail.trim(),
        buyer_phone: telefono.trim(),
        function_id: functionId,
        over_capacity: sobreCupo,
      }),
    onSuccess: ({ sale: s, email_status, changed_at }) => {
      const fn = elegida
      const mailAviso =
        email_status === 'sent'
          ? cambiaFuncion
            ? ' Le mandamos el mail con la fecha nueva: el QR es el mismo.'
            : ' Le mandamos el QR al mail nuevo.'
          : email_status === 'preview'
            ? ' En la demo no se mandan mails.'
            : email_status === 'failed'
              ? ' El mail no salió: reenvialo con "Reenviar QR".'
              : ''
      onSaved(
        {
          buyer_name: s.buyer_name,
          buyer_email: s.buyer_email,
          buyer_phone: s.buyer_phone,
          function_id: s.function_id,
          function_name: fn?.name ?? sale.function_name,
          function_venue: fn?.venue ?? sale.function_venue,
          function_starts_at: fn?.starts_at ?? sale.function_starts_at,
          function_address: fn ? fn.address : sale.function_address,
          function_maps_url: fn ? fn.maps_url : sale.function_maps_url,
          over_capacity: s.over_capacity,
        },
        'Datos guardados.' + mailAviso,
        cambiaFuncion
          ? {
              changedAt: changed_at,
              funciones: [
                { id: sale.function_id, label: `${dayLabel(sale.function_starts_at)} (la anterior)` },
                { id: s.function_id, label: fn ? `${functionDay(fn.starts_at)} · ${functionTime(fn.starts_at)} (la nueva)` : 'la nueva' },
              ],
            }
          : null,
      )
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === 'no_capacity') setSinLugar(true)
      setError(err instanceof ApiError ? err.message : 'No se pudieron guardar los datos.')
    },
  })

  const campo = (label: string, input: ReactNode) => (
    <label className="field" style={{ margin: 0 }}>
      <span className="field__label">{label}</span>
      {input}
    </label>
  )

  return (
    <form
      className="mini"
      style={{ padding: 'var(--s3)', display: 'flex', flexDirection: 'column', gap: 'var(--s2)' }}
      onSubmit={(e) => {
        e.preventDefault()
        setError(null)
        setSinLugar(false)
        guardar.mutate(false)
      }}
    >
      <Label>Editar datos</Label>
      {error && (
        <p className="st st--bad" role="alert" style={{ margin: 0, whiteSpace: 'normal' }}>
          {error}
        </p>
      )}
      {campo(
        'A nombre de',
        <input id="editar-nombre" className="field__input" value={nombre} onChange={(e) => setNombre(e.target.value)} required />,
      )}
      {campo(
        'Mail',
        <input
          id="editar-mail"
          className="field__input"
          type="email"
          value={mail}
          onChange={(e) => setMail(e.target.value)}
          autoCapitalize="none"
          autoCorrect="off"
          inputMode="email"
          required
        />,
      )}
      {campo(
        'Teléfono',
        <input
          id="editar-telefono"
          className="field__input"
          type="tel"
          value={telefono}
          onChange={(e) => setTelefono(e.target.value)}
          inputMode="tel"
          placeholder="Opcional"
        />,
      )}
      <div>
        <span className="field__label">Función</span>
        <div style={{ marginTop: 7 }}>
          {yaEntro ? (
            <span className="rs" style={{ whiteSpace: 'normal' }}>
              {dayLabel(sale.function_starts_at)} · ya entró alguien con esta venta: la función no se puede cambiar.
            </span>
          ) : (
            <Menu
              trigger="field"
              ariaLabel="Función"
              label={
                elegida
                  ? `${functionDay(elegida.starts_at)} · ${functionTime(elegida.starts_at)}`
                  : `${dayLabel(sale.function_starts_at)}`
              }
              value={String(functionId)}
              groups={[
                {
                  options: opciones.map((fn) => {
                    const libres = fn.capacity - fn.sold
                    return {
                      id: String(fn.id),
                      label: fn.name ?? fn.venue,
                      hint: `${functionDay(fn.starts_at)} · ${functionTime(fn.starts_at)}${
                        fn.id === sale.function_id ? ' · la actual' : ` · ${Math.max(libres, 0)} libres`
                      }`,
                      onSelect: () => {
                        setFunctionId(fn.id)
                        setSinLugar(false)
                      },
                    }
                  }),
                },
              ]}
            />
          )}
        </div>
      </div>
      {(cambiaFuncion || cambiaMail) && (
        <span className="rs" style={{ whiteSpace: 'normal' }}>
          {cambiaFuncion
            ? 'Al guardar le llega un mail avisando la fecha nueva. El QR es el mismo y deja de valer para la función anterior.'
            : 'Al guardar le mandamos el QR al mail nuevo.'}
        </span>
      )}
      <div style={{ display: 'flex', gap: 'var(--s1)', flexWrap: 'wrap' }}>
        <Button type="button" onClick={onCancel}>
          Cancelar
        </Button>
        {sinLugar ? (
          <Button go type="button" disabled={guardar.isPending} onClick={() => guardar.mutate(true)}>
            Pasarla igual, sobre cupo
          </Button>
        ) : (
          <Button go type="submit" disabled={guardar.isPending}>
            {guardar.isPending ? 'Guardando…' : 'Guardar'}
          </Button>
        )}
      </div>
    </form>
  )
}

/**
 * Viene con alguien más: sumarle entradas a la misma venta en vez de hacerle
 * otra. Sigue con un solo link y un solo mail (le llega de nuevo, con todas).
 * Las nuevas van al precio de hoy; lo cobrado no cambia, así que si estaba
 * paga queda debiendo las nuevas. La corista gasta su cupo, como al vender.
 */
function SumarEntradas({
  sale,
  isAdmin,
  onCancel,
  onDone,
}: {
  sale: SaleListItem
  isAdmin: boolean
  onCancel: () => void
  onDone: (sale: Sale, sumadas: number, emailStatus: EmailStatus) => void
}) {
  const queryClient = useQueryClient()
  const { seasonId } = useSeason()
  const [cantidad, setCantidad] = useState(1)
  const [medias, setMedias] = useState(0)
  const [error, setError] = useState<string | null>(null)
  const [sinLugar, setSinLugar] = useState(false)

  const functions = useQuery({
    queryKey: ['functions', seasonId],
    queryFn: () => api.listFunctions(seasonId),
    enabled: seasonId !== undefined,
  })
  const fn = functions.data?.functions.find((f) => f.id === sale.function_id)
  const usaCupo = !isAdmin && !sale.is_comp
  const myAllocations = useQuery({
    queryKey: ['my-allocations'],
    queryFn: () => api.myAllocations(),
    enabled: usaCupo,
  })
  const cupo = myAllocations.data?.allocations.find((a) => a.function_id === sale.function_id)

  // El tope: lo que queda en la función y, para la corista, en su cupo.
  // Sobre cupo no tiene tope de la función: lo decide dirección.
  // Las con 50% que le dio dirección también se pueden sumar, aparte del cupo.
  const libres = fn ? Math.max(fn.capacity - fn.sold, 0) : undefined
  const mediasQueLeQuedan = cupo?.discounted_remaining ?? 0
  const restoComun = usaCupo && myAllocations.data ? (cupo?.remaining ?? 0) : undefined
  const restoCupo = restoComun === undefined ? undefined : restoComun + mediasQueLeQuedan
  const tope = sinLugar ? 50 : restoCupo !== undefined && libres !== undefined ? Math.min(restoCupo, libres) : (restoCupo ?? libres)
  const sinCupo = usaCupo && restoCupo === 0

  const puedeMedias = !sale.is_comp && (isAdmin || mediasQueLeQuedan > 0)
  const minMedias = restoComun === undefined ? 0 : Math.max(cantidad - restoComun, 0)
  const maxMedias = isAdmin ? cantidad : Math.min(cantidad, mediasQueLeQuedan)
  const mediasSuma = puedeMedias ? Math.min(Math.max(medias, minMedias), maxMedias) : 0

  const precio = sale.is_comp ? 0 : fn?.price_cents
  const precioMedia = precio === undefined ? undefined : Math.floor(precio / 2)
  const queda = sale.quantity + cantidad
  const total =
    precio === undefined || precioMedia === undefined
      ? undefined
      : sale.amount_cents + precio * (cantidad - mediasSuma) + precioMedia * mediasSuma

  const sumar = useMutation({
    meta: { exito: false },
    mutationFn: (sobreCupo: boolean) => api.addTickets(sale.id, cantidad, sobreCupo, mediasSuma),
    onSuccess: ({ sale: s, email_status }) => {
      // El cupo y lo vendido de la función cambiaron.
      void queryClient.invalidateQueries({ queryKey: ['my-allocations'] })
      void queryClient.invalidateQueries({ queryKey: ['functions'] })
      onDone(s, cantidad, email_status)
    },
    onError: (err) => {
      if (isAdmin && err instanceof ApiError && err.code === 'no_capacity') setSinLugar(true)
      setError(err instanceof ApiError ? err.message : 'No se pudieron sumar las entradas.')
    },
  })

  const filas: Array<[string, ReactNode]> = [
    ['Ya tiene', cuantasEntradas(sale.quantity, sale.discounted_qty)],
    [
      'Suma',
      sale.is_comp
        ? `${cantidad} de cortesía`
        : precio === undefined || precioMedia === undefined
          ? '…'
          : [
              cantidad - mediasSuma > 0 ? `${cantidad - mediasSuma} × ${formatMoney(precio)}` : null,
              mediasSuma > 0 ? `${mediasSuma} con 50% × ${formatMoney(precioMedia)}` : null,
            ]
              .filter(Boolean)
              .join(' + '),
    ],
    ['Queda en', `${queda} entradas${sale.is_comp || total === undefined ? '' : ` · ${formatMoney(total)}`}`],
    ...(sale.is_comp || total === undefined
      ? []
      : ([
          ['Ya cobró', formatMoney(sale.paid_cents)],
          ['Va a faltar cobrar', formatMoney(Math.max(total - sale.paid_cents, 0))],
        ] as Array<[string, ReactNode]>)),
  ]

  return (
    <form
      className="mini"
      style={{ padding: 'var(--s3)', display: 'flex', flexDirection: 'column', gap: 'var(--s2)' }}
      onSubmit={(e) => {
        e.preventDefault()
        setError(null)
        sumar.mutate(sinLugar)
      }}
    >
      <Label>Sumar entradas</Label>
      {error && (
        <p className="st st--bad" role="alert" style={{ margin: 0, whiteSpace: 'normal' }}>
          {error}
        </p>
      )}
      {sinCupo ? (
        <span className="rs" style={{ whiteSpace: 'normal' }}>
          Llegaste a tu cupo para esta función. Si necesitás más, pedile a dirección.
        </span>
      ) : (
        <>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 'var(--s3)' }}>
            <span className="field__label">¿Cuántas más?</span>
            <Stepper
              value={cantidad}
              onChange={setCantidad}
              min={1}
              max={tope}
              maxReason={
                restoCupo !== undefined && restoCupo <= (libres ?? Infinity)
                  ? 'Llegaste a tu cupo. Si necesitás más, pedile a dirección.'
                  : 'No queda más lugar en la función.'
              }
            />
          </div>
          {puedeMedias && (
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 'var(--s3)' }}>
              <span className="field__label">
                De esas, con 50%
                {!isAdmin && (
                  <span className="rs" style={{ display: 'block' }}>
                    Te {mediasQueLeQuedan === 1 ? 'queda' : 'quedan'} {mediasQueLeQuedan} de dirección
                  </span>
                )}
              </span>
              <Stepper
                value={mediasSuma}
                onChange={setMedias}
                min={minMedias}
                max={maxMedias}
                maxReason={
                  maxMedias === cantidad ? 'No pueden ser más que las que sumás.' : 'No te quedan más con 50%: te las da dirección.'
                }
              />
            </div>
          )}
          <DataList rows={filas} />
          <span className="rs" style={{ whiteSpace: 'normal' }}>
            {sale.is_comp ? '' : 'Al precio de hoy: las que ya tenía no cambian. '}
            Le sirve el mismo link, y le llega el mail con todas juntas.
            {usaCupo && restoCupo !== undefined && ` Te quedan ${restoCupo} de tu cupo para esta función.`}
          </span>
        </>
      )}
      {sinLugar && (
        <span className="rs" style={{ whiteSpace: 'normal' }}>
          La función está llena: si igual tienen que entrar, sumalas sobre cupo.
        </span>
      )}
      <div style={{ display: 'flex', gap: 'var(--s1)', flexWrap: 'wrap' }}>
        <Button type="button" onClick={onCancel}>
          Cancelar
        </Button>
        {!sinCupo && (
          <Button go type="submit" disabled={sumar.isPending}>
            {sumar.isPending
              ? 'Sumando…'
              : `${sinLugar ? 'Sumar sobre cupo' : 'Sumar'} ${cantidad} ${cantidad === 1 ? 'entrada' : 'entradas'}`}
          </Button>
        )}
      </div>
    </form>
  )
}

/** Lo que vale una entrada de la venta, del monto congelado (como el server):
 *  en medias entradas, una común son dos y una con 50% es una. */
function parteDeUnaEntrada(amount: number, cantidad: number, conDescuento: number, esConDescuento: boolean) {
  const medias = 2 * (cantidad - conDescuento) + conDescuento
  if (medias <= 0) return 0
  return esConDescuento ? Math.floor(amount / medias) : Math.floor((amount * 2) / medias)
}

/**
 * Sólo dirección: alguien de la venta no viene. Se anula una entrada (la
 * última de ese tipo que todavía no entró), la venta queda con una menos y su
 * total baja en lo que valía esa. Si ya estaba paga, queda para devolver.
 */
function AnularEntrada({
  sale,
  onCancel,
  onDone,
}: {
  sale: SaleListItem
  onCancel: () => void
  onDone: (sale: Sale, devolverCents: number) => void
}) {
  const conDescuento = sale.discounted_qty ?? 0
  const comunes = sale.quantity - conDescuento
  const [media, setMedia] = useState(comunes === 0)
  const [error, setError] = useState<string | null>(null)

  const anular = useMutation({
    meta: { exito: 'Entrada anulada' },
    mutationFn: () => api.voidOneTicket(sale.id, media),
    onSuccess: ({ sale: s, refund_cents }) => onDone(s, refund_cents),
    onError: (err) => setError(err instanceof ApiError ? err.message : 'No se pudo anular la entrada.'),
  })

  const parte = sale.is_comp ? 0 : parteDeUnaEntrada(sale.amount_cents, sale.quantity, conDescuento, media)
  const total = sale.amount_cents - parte
  const devolver = Math.max(sale.paid_cents - total, 0)

  return (
    <section
      className="mini"
      aria-label="Anular una entrada"
      style={{ padding: 'var(--s3)', display: 'flex', flexDirection: 'column', gap: 'var(--s2)' }}
    >
      <Label>Anular una entrada</Label>
      {error && (
        <p className="st st--bad" role="alert" style={{ margin: 0, whiteSpace: 'normal' }}>
          {error}
        </p>
      )}
      {conDescuento > 0 && comunes > 0 && (
        <Seg<'comun' | 'media'>
          label="Cuál"
          value={media ? 'media' : 'comun'}
          onChange={(v) => setMedia(v === 'media')}
          options={[
            { value: 'comun', label: 'Común' },
            { value: 'media', label: 'Con 50%' },
          ]}
        />
      )}
      <p className="rs" style={{ margin: 0, whiteSpace: 'normal' }}>
        Pasa de {sale.quantity} a {sale.quantity - 1} entradas
        {sale.is_comp ? '' : ` y el total baja de ${formatMoney(sale.amount_cents)} a ${formatMoney(total)}`}.
        {devolver > 0 ? ` Ya pagó: hay que devolverle ${formatMoney(devolver)}.` : ''} El QR de esa entrada deja de
        servir en la puerta y su lugar queda libre. No se puede deshacer.
      </p>
      <div style={{ display: 'flex', gap: 'var(--s1)', flexWrap: 'wrap' }}>
        <Button type="button" onClick={onCancel}>
          Cancelar
        </Button>
        <Button go disabled={anular.isPending} onClick={() => anular.mutate()}>
          {anular.isPending ? 'Anulando…' : 'Anular 1 entrada'}
        </Button>
      </div>
    </section>
  )
}

interface Movida {
  /** Hora del server en que quedó el cambio. */
  changedAt: string
  funciones: Array<{ id: number; label: string }>
}

/**
 * Después de pasar una venta de función: ¿la puerta ya tiene el cambio? Mira
 * los celulares que tienen abierta la puerta de la función vieja y de la
 * nueva. Una función sin puerta abierta no tiene nada viejo: cuando la abran
 * baja la lista al día. Se refresca sola hasta que todas lo tengan.
 */
function PuertaAlDia({ movida }: { movida: Movida }) {
  // Cada 10 segundos mientras la ficha está abierta: es una consulta chica.
  const consultas = useQueries({
    queries: movida.funciones.map((fn) => ({
      queryKey: ['door-devices', fn.id],
      queryFn: () => api.doorDevices(fn.id),
      refetchInterval: 10_000,
    })),
  })

  const filas = movida.funciones.flatMap((fn, i) =>
    (consultas[i].data?.devices ?? []).map((d) => ({
      key: `${fn.id}-${d.device_id}`,
      funcion: fn.label,
      nombre: d.user_name,
      alDia: new Date(d.last_snapshot_at).getTime() >= new Date(movida.changedAt).getTime(),
      desde: d.last_snapshot_at,
    })),
  )
  if (filas.length === 0) return null

  return (
    <div>
      <Label>Puerta</Label>
      <div className="mini" style={{ marginTop: 7 }}>
        {filas.map((f) => (
          <Row
            key={f.key}
            title={f.alDia ? `${f.nombre} ya tiene el cambio` : `${f.nombre} todavía no tiene el cambio`}
            sub={
              f.alDia
                ? `Puerta de ${f.funcion}`
                : `Puerta de ${f.funcion} · su lista es de las ${new Date(f.desde).toLocaleTimeString('es-AR', {
                    hour: '2-digit',
                    minute: '2-digit',
                    hourCycle: 'h23',
                  })}. Si no se actualiza en un minuto, avisale que busque señal y toque "Actualizar ahora".`
            }
            status={f.alDia ? <span className="st st--ok">Al día</span> : <span className="st st--warn">Esperando</span>}
          />
        ))}
      </div>
    </div>
  )
}
