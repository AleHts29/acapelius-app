import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'

import { ApiError, api } from '../api/client'
import type { PaymentMethod, Sale, SalePayments } from '../api/client'
import { centavosAMonto, escribirMonto, formatMoney, pesosToCents } from '../lib/format'
import { Button, Seg } from '../ui/Button'

const comoPago = (m: PaymentMethod) => (m === 'cash' ? 'en efectivo' : 'por transferencia')

/**
 * El cobro en la misma pantalla de "Venta registrada": casi siempre el
 * comprador paga en el momento, y mandar a quien vende a buscar la ficha
 * para marcarlo era el paso que se olvidaba. Usa los mismos cobros que la
 * ficha; si no toca nada, la venta queda "Debe" como siempre.
 */
export function CobroAlVender({ sale, directoACaja }: { sale: Sale; directoACaja: boolean }) {
  const queryClient = useQueryClient()
  const [actual, setActual] = useState(sale)
  // Los cobros cargados acá, para poder deshacerlos sin ir a la ficha.
  const [cargados, setCargados] = useState<Array<{ id: number; cents: number; method: PaymentMethod }>>([])
  const [parcial, setParcial] = useState(false)
  const [monto, setMonto] = useState('')
  const [metodo, setMetodo] = useState<PaymentMethod>('cash')
  const [error, setError] = useState<string | null>(null)

  const falta = actual.amount_cents - actual.paid_cents

  function tomar(data: SalePayments) {
    setActual(data.sale)
    setError(null)
    void queryClient.invalidateQueries({ queryKey: ['sales'] })
    void queryClient.invalidateQueries({ queryKey: ['home'] })
    void queryClient.invalidateQueries({ queryKey: ['sale-payments', sale.id] })
  }

  const fallo = (err: unknown, texto: string) => setError(err instanceof ApiError ? err.message : texto)

  const add = useMutation({
    meta: { exito: 'Cobro registrado' },
    mutationFn: ({ cents, method }: { cents: number; method: PaymentMethod }) =>
      api.addSalePayment(sale.id, cents, method),
    onSuccess: (data, { cents, method }) => {
      const conocidos = new Set(cargados.map((c) => c.id))
      // El cobro nuevo es el de id más alto entre los que no teníamos.
      const nuevo = data.payments.filter((p) => !conocidos.has(p.id)).sort((a, b) => b.id - a.id)[0]
      if (nuevo) setCargados((prev) => [...prev, { id: nuevo.id, cents, method }])
      tomar(data)
      setParcial(false)
      setMonto('')
    },
    onError: (err) => fallo(err, 'No se pudo registrar el cobro.'),
  })

  const deshacer = useMutation({
    meta: { exito: 'Cobro quitado' },
    mutationFn: async () => {
      let ultimo: SalePayments | null = null
      for (const c of cargados) ultimo = await api.deleteSalePayment(sale.id, c.id)
      return ultimo
    },
    onSuccess: (data) => {
      setCargados([])
      if (data) tomar(data)
    },
    onError: (err) => fallo(err, 'No se pudo deshacer el cobro.'),
  })

  const ocupado = add.isPending || deshacer.isPending

  function registrarParcial() {
    const cents = pesosToCents(monto)
    if (cents === null || cents <= 0) {
      setError('El monto no es válido. Ejemplo: 8.000 o 8.000,50.')
      return
    }
    add.mutate({ cents, method: metodo })
  }

  const errorNode = error && (
    <p className="st st--bad" role="alert" style={{ margin: 0, whiteSpace: 'normal' }}>
      {error}
    </p>
  )

  if (falta <= 0) {
    const metodos = [...new Set(cargados.map((c) => c.method))]
    return (
      <section className="cobrado" aria-label="Cobro" role="status">
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden="true">
          <path d="M4 12.5l5 5L20 6.5" />
        </svg>
        <div className="cobrado__t">
          <b>
            Pagó {formatMoney(actual.amount_cents)}
            {metodos.length === 1 ? ` ${comoPago(metodos[0])}` : ''}
          </b>
          <span className="rs" style={{ whiteSpace: 'normal' }}>
            {directoACaja ? 'Entra directo a caja.' : 'Queda en tu caja para rendir.'}
          </span>
          {errorNode}
        </div>
        {cargados.length > 0 && (
          <button className="card__a" type="button" disabled={ocupado} onClick={() => deshacer.mutate()}>
            {deshacer.isPending ? 'Deshaciendo…' : 'Deshacer'}
          </button>
        )}
      </section>
    )
  }

  return (
    <section className="cobrar cobrar--caja" aria-label="Cobrar">
      <div className="cobrar__top">
        <span className="lbl">Falta cobrar</span>
        <span className="cobrar__monto">{formatMoney(falta)}</span>
      </div>
      {actual.paid_cents > 0 && (
        <span className="rs" style={{ whiteSpace: 'normal' }}>
          Ya pagó {formatMoney(actual.paid_cents)} de {formatMoney(actual.amount_cents)}.
        </span>
      )}
      {errorNode}
      {!parcial ? (
        <>
          <b style={{ fontSize: 'var(--t-body)' }}>¿Ya te pagó? ¿Cómo?</b>
          <div className="cobrar__b">
            <Button disabled={ocupado} onClick={() => add.mutate({ cents: falta, method: 'cash' })}>
              En efectivo
            </Button>
            <Button disabled={ocupado} onClick={() => add.mutate({ cents: falta, method: 'transfer' })}>
              Por transferencia
            </Button>
          </div>
          <div className="cobrar__pie">
            <button className="card__a" type="button" disabled={ocupado} onClick={() => setParcial(true)}>
              Pagó solo una parte
            </button>
            <span className="rs" style={{ whiteSpace: 'normal' }}>
              Si todavía no pagó, seguí: queda «Debe».
            </span>
          </div>
        </>
      ) : (
        <div className="mini" style={{ padding: 'var(--s3)', display: 'flex', flexDirection: 'column', gap: 'var(--s2)' }}>
          <label className="field" style={{ margin: 0 }}>
            <span className="field__label">Cuánto pagó ($)</span>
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
          <div style={{ display: 'flex', gap: 'var(--s1)' }}>
            <Button onClick={() => setParcial(false)}>Cancelar</Button>
            <Button go disabled={ocupado} onClick={registrarParcial}>
              {add.isPending ? 'Registrando…' : 'Registrar cobro'}
            </Button>
          </div>
        </div>
      )}
    </section>
  )
}
