import { plataOculta } from './plata'
// Formateo de plata y fechas para es-AR. La plata viaja siempre en centavos
// (enteros); los pesos con decimales solo existen en la UI.

const TIME_ZONE = 'America/Argentina/Buenos_Aires'

const money = new Intl.NumberFormat('es-AR', {
  style: 'currency',
  currency: 'ARS',
  minimumFractionDigits: 0,
  maximumFractionDigits: 2,
})

/** Centavos → "$ 8.000". Sin decimales cuando son ,00. */
export function formatMoney(cents: number): string {
  // Con el ojito cerrado, ningún monto se ve (ver lib/plata.ts).
  if (plataOculta()) return '$ •••••'
  return money.format(cents / 100)
}

/**
 * Pesos tipeados por una persona → centavos. Acepta "8000", "8000.50" y
 * "8000,50". Devuelve null si no es un numero valido o es negativo.
 */
export function pesosToCents(input: string): number | null {
  let t = input.trim()
  if (t.includes(',')) {
    // Con coma, la coma es el decimal y los puntos son los miles: "40.000,50".
    t = t.replace(/\./g, '').replace(',', '.')
  } else if (/^\d{1,3}(\.\d{3})+$/.test(t)) {
    // Sólo puntos de a tres cifras: son miles, como los escribe el campo ("40.000").
    t = t.replace(/\./g, '')
  }
  if (t === '' || !/^\d+(\.\d{1,2})?$/.test(t)) {
    return null
  }
  return Math.round(Number(t) * 100)
}

/**
 * Un monto mientras se escribe, con los puntos de miles puestos: "40000" se ve
 * "40.000". La coma es el decimal (hasta dos cifras); los puntos que escriba la
 * persona se ignoran, porque los pone el campo.
 */
export function escribirMonto(input: string): string {
  const limpio = input.replace(/[^\d,]/g, '')
  const coma = limpio.indexOf(',')
  const entero = (coma === -1 ? limpio : limpio.slice(0, coma)).replace(/^0+(?=\d)/, '')
  const miles = entero.replace(/\B(?=(\d{3})+(?!\d))/g, '.')
  if (coma === -1) return miles
  return `${miles || '0'},${limpio.slice(coma + 1).replace(/,/g, '').slice(0, 2)}`
}

/** Centavos como valor inicial de un campo de monto: 4000050 → "40.000,50". */
export function centavosAMonto(cents: number): string {
  const pesos = Math.floor(cents / 100)
  const resto = cents % 100
  return escribirMonto(resto === 0 ? String(pesos) : `${pesos},${String(resto).padStart(2, '0')}`)
}

const dateTime = new Intl.DateTimeFormat('es-AR', {
  weekday: 'long',
  day: 'numeric',
  month: 'long',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23', // las funciones se anuncian en 24 horas: "21:00"
  timeZone: TIME_ZONE,
})

/** ISO → "viernes, 5 de diciembre, 21:00" en hora de Buenos Aires. */
export function formatDateTime(iso: string): string {
  return dateTime.format(new Date(iso))
}

/**
 * ISO → valor para <input type="datetime-local"> en hora de Buenos Aires.
 * El input no maneja zonas, asi que la conversion es explicita.
 */
export function isoToLocalInput(iso: string): string {
  const parts = new Intl.DateTimeFormat('en-CA', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
    timeZone: TIME_ZONE,
  }).formatToParts(new Date(iso))
  const get = (type: string) => parts.find((p) => p.type === type)?.value ?? ''
  return `${get('year')}-${get('month')}-${get('day')}T${get('hour')}:${get('minute')}`
}

/**
 * Valor de <input type="datetime-local"> (hora de Buenos Aires) → ISO con
 * offset -03:00. Argentina no tiene horario de verano desde 2009, asi que el
 * offset fijo es correcto.
 */
export function localInputToISO(value: string): string {
  return `${value}:00-03:00`
}

/** ISO → "hoy" / "ayer" / "hace N días" (para "enviado hace…"). */
export function daysAgo(iso: string): string {
  const days = Math.floor((Date.now() - new Date(iso).getTime()) / 86400_000)
  if (days <= 0) return 'hoy'
  if (days === 1) return 'ayer'
  return `hace ${days} días`
}

/**
 * Días de calendario entre hoy y `iso`: negativo si ya pasó, 0 si es hoy.
 * Cuenta días, no horas: una función de hoy a las 21:00 mirada a las 14:00
 * está a 0 días, no a "casi 1". Con la resta de horas, la pantalla de Inicio
 * anunciaba "mañana" una función que era esa misma noche.
 */
export function calendarDaysUntil(iso: string): number {
  const strip = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  return Math.round((strip(new Date(iso)) - strip(new Date())) / 86400_000)
}

/** ISO → "Hoy · mar 25 ago" / "Ayer · lun 24 ago" / "Jue 21 ago". */
export function dayLabel(iso: string): string {
  const date = new Date(iso)
  const diff = -calendarDaysUntil(iso)
  const base = date
    .toLocaleDateString('es-AR', { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'America/Argentina/Buenos_Aires' })
    .replace(/[.,]/g, '')
  if (diff === 0) return `Hoy · ${base}`
  if (diff === 1) return `Ayer · ${base}`
  return base.charAt(0).toUpperCase() + base.slice(1)
}

/** ISO → "19:02" (hora compacta del historial). */
export function timeShort(iso: string): string {
  return new Date(iso).toLocaleTimeString('es-AR', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
}

const dayOfFunction = new Intl.DateTimeFormat('es-AR', {
  weekday: 'short',
  day: 'numeric',
  month: 'long',
  timeZone: TIME_ZONE,
})

/** ISO → "Dom 13 de septiembre". El renglón de fecha de una función. */
export function functionDay(iso: string): string {
  // es-AR devuelve "dom, 13 de septiembre": la coma sobra cuando abajo va la
  // hora en su propia línea, y el día arranca en mayúscula como título.
  const s = dayOfFunction.format(new Date(iso)).replace(',', '')
  return s.charAt(0).toUpperCase() + s.slice(1)
}

const dayShort = new Intl.DateTimeFormat('es-AR', {
  day: 'numeric',
  month: 'long',
  timeZone: TIME_ZONE,
})

/** ISO → "13 de septiembre". Para rangos: "del X al Y". */
export function dayAndMonth(iso: string): string {
  return dayShort.format(new Date(iso))
}

const hourOfDay = new Intl.DateTimeFormat('es-AR', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
  timeZone: TIME_ZONE,
})

/** ISO → "21:00" en hora de Buenos Aires. */
export function functionTime(iso: string): string {
  return hourOfDay.format(new Date(iso))
}

const dayShortMonth = new Intl.DateTimeFormat('es-AR', {
  day: 'numeric',
  month: 'short',
  timeZone: TIME_ZONE,
})

/** ISO → "22 ago". Para rangos que conviven con otras columnas. */
export function dayAndMonthShort(iso: string): string {
  // es-AR abrevia con punto ("22 ago."): sobra cuando va dentro de un rango.
  return dayShortMonth.format(new Date(iso)).replace('.', '')
}

const weekday = new Intl.DateTimeFormat('es-AR', { weekday: 'long', timeZone: TIME_ZONE })

/** ISO → "Sábado". La etiqueta de la tarjeta de función. */
export function weekdayLong(iso: string): string {
  const s = weekday.format(new Date(iso))
  return s.charAt(0).toUpperCase() + s.slice(1)
}

/** Una función se da por pasada tres horas después de empezar (igual que el server). */
export function funcionTerminada(startsAt: string): boolean {
  return new Date(startsAt).getTime() < Date.now() - 3 * 60 * 60 * 1000
}

/** Lo que el mensaje de WhatsApp necesita saber de la función. */
export interface FuncionMensaje {
  venue: string
  starts_at: string
  address?: string | null
  maps_url?: string | null
}


/** "2 entradas" o "2 entradas · 1 con 50%". */
export function cuantasEntradas(cantidad: number, conDescuento = 0): string {
  const base = `${cantidad} ${cantidad === 1 ? 'entrada' : 'entradas'}`
  return conDescuento > 0 ? `${base} · ${conDescuento} con 50%` : base
}
/**
 * El mensaje de WhatsApp con las entradas. WhatsApp no deja ponerle nombre a
 * un link, así que cada link va en su renglón con una etiqueta en negrita
 * adelante (*Cómo llegar:*, *Tus entradas:*). Siempre dice "para *Acapelius*",
 * no el nombre completo del coro.
 *
 * El "Cómo llegar" no es el link de Google sino el de las entradas + /mapa,
 * que lleva al mismo Maps: WhatsApp le arma la vista previa al primer link, y
 * con el de Google sale la foto del teatro arriba del mensaje.
 *
 *   Hola Ezequiel!
 *
 *   🎫 Acá están tus 2 entradas para *Acapelius*
 *
 *   📅 Viernes 11 de diciembre a las 20:00 en el Salón del Teatro del Globo
 *
 *   📍 Marcelo T. de Alvear 1155, CABA
 *   🗺️ *Cómo llegar:* https://…/k/K7QX9F3A/mapa
 *
 *   🎟️ Para ingresar presentá el QR en la entrada al salón
 *
 *   👉 *Tus entradas:* https://…/k/K7QX9F3A
 */
export function mensajeEntradas(
  comprador: string,
  url: string,
  fn?: FuncionMensaje,
  opts: { cantidad?: number; cortesia?: boolean; sumadas?: number } = {},
): string {
  const nombre = comprador.trim().split(/\s+/)[0] ?? ''
  const saludo = nombre ? `Hola ${nombre}!` : 'Hola!'
  const cuantas =
    opts.cantidad && opts.cantidad > 1 ? `tus ${opts.cantidad} entradas` : opts.cantidad === 1 ? 'tu entrada' : 'tus entradas'
  const cortesia = opts.cortesia ? ' de cortesía' : ''
  const verbo = opts.cantidad === 1 ? 'Acá está' : 'Acá están'

  // Si se le sumaron entradas a lo que ya tenía, el mensaje empieza por ahí:
  // el de antes decía otra cantidad.
  const encabezado = opts.sumadas
    ? `🎫 Te sumamos ${opts.sumadas} ${opts.sumadas === 1 ? 'entrada' : 'entradas'}: ahora tenés ${cuantas}${cortesia} para *Acapelius*`
    : `🎫 ${verbo} ${cuantas}${cortesia} para *Acapelius*`
  const lineas = [saludo, '', encabezado]
  if (fn) {
    lineas.push('', `📅 ${weekdayLong(fn.starts_at)} ${dayAndMonth(fn.starts_at)} a las ${functionTime(fn.starts_at)} en ${fn.venue}`)
    const donde = [
      fn.address ? `📍 ${fn.address}` : null,
      fn.maps_url ? `🗺️ *Cómo llegar:* ${url}/mapa` : null,
    ].filter((l): l is string => l !== null)
    if (donde.length > 0) lineas.push('', ...donde)
  }
  lineas.push('', '🎟️ Para ingresar presentá el QR en la entrada al salón', '', `👉 *Tus entradas:* ${url}`)
  return lineas.join('\n')
}
