# DECISIONS

Decisiones tomadas donde los documentos (spec, design system, mockup) no
cubrian el caso o entraban en tension con el codigo ya existente.

- **CSS plano con tokens en vez de Tailwind.** El prompt del kit sugiere
  Tailwind para un build desde cero; la app ya estaba construida con CSS
  plano tokenizado. Los tokens del design system se implementaron 1:1 como
  custom properties en `web/src/styles.css` — el resultado visual es el del
  mockup y no se hardcodean hexas en componentes. Migrar a Tailwind queda
  como refactor mecanico opcional.
- **Fuentes self-hosted.** El design system pide Archivo/Inter "desde Google
  Fonts"; se descargaron los woff2 variables a `web/public/fonts/` para que
  el modo puerta offline y la PWA no pierdan la tipografia sin red (el SW las
  cachea). Mismas fuentes, mejor disponibilidad.
- **Tab "Vender" → /ventas/nueva.** El mockup muestra la pantalla de Nueva
  venta bajo esa tab; "Mis ventas" queda a un tap desde el home y desde la
  pantalla de exito.
- **Tab "Direccion" → /direccion (hub nuevo).** El mockup de Direccion mezcla
  KPIs + rendiciones; se creo esa pantalla como hub y las paginas de detalle
  (panel de ventas, rendiciones con registro, asistencia) siguen como rutas
  propias, restyladas al sistema.
- **Logo como PNG por fondo.** No hay SVG del isologo (falta exportar del
  .ai): se usan las variantes PNG correctas por fondo (azul sobre crema,
  crema sobre tinta) segun §4 del design system. TODO: reemplazar por SVG
  `currentColor` cuando este.
- **`GET /api/functions` ahora incluye `sold`** (entradas vivas): lo necesita
  la barra de progreso del hero y no expone montos.
- **Rol `door` entra directo a /puerta** y no ve tab bar (su unica area).
- **Busqueda sin acentos con `translate()` en SQL** (C3), no con la extension
  `unaccent`: cero dependencias del servidor Postgres (funciona igual en el
  docker local, el de test y Railway). El mismo mapa de caracteres vive en
  `normalizeText` del frontend para el resaltado de matches.
- **Cursor keyset `(function_starts_at, sale_id)`** para paginar ventas: los
  grupos por funcion quedan contiguos entre paginas, que es lo que el listado
  agrupado necesita. El contador por grupo solo se muestra cuando ya se cargo
  todo (con paginas pendientes seria mentirle al usuario).
- **`last_email_at` con centinela año 1** en SQL (COALESCE) porque sqlc no
  puede inferir la nulabilidad de la subquery; el handler lo convierte a null.
- **C8 endurece las allocations existentes** (antes eran "objetivo de venta"
  blando de una iteracion previa): misma tabla, sin migracion; ahora son cupo
  obligatorio validado en la transaccion de venta. "Vendido" se deriva de
  tickets vivos (anular un ticket suelto tambien devuelve cupo), sin contador
  desnormalizado. Se sumo el invariante simetrico: reducir el capacity de una
  funcion por debajo de la suma asignada tambien falla con
  allocation_exceeded.
- **La invitacion pendiente se mide con `users.last_login_at`** (C7), no con
  `must_change_password`: ese flag tambien queda en true despues de un reseteo
  de contrasena, asi que alguien que ya usa la app volveria a figurar como
  "nunca entro". El sello lo pone el propio login; si esa escritura falla, se
  registra pero no tumba el ingreso.
- **`reset-password` y `resend-invite` son el mismo mecanismo** (clave
  provisoria nueva + `must_change_password`) con dos textos distintos: uno es
  "todavia no entraste", el otro "te la olvidaste". El server rechaza reenviar
  la invitacion a alguien que ya entro, para que la UI no ofrezca las dos
  cosas a la vez.
- **La contrasena provisoria se sigue mostrando en pantalla** aunque el alta
  ya mande el email: mientras el SMTP de produccion este bloqueado es el unico
  camino real, y sirve igual de plan B cuando el envio falla (la tarjeta
  cambia de tono y lo dice). Nunca se guarda en claro ni se puede reconsultar.
- **Las alertas de Direccion (C9) las calcula el server, la copy la pone la
  UI**: `GET /api/reports/attention` devuelve `kind` + los datos (nombres,
  montos, ids, timestamps) y el frontend arma titulo, icono, etiqueta de
  accion y destino. Asi la logica de "que esta pendiente" vive en un solo
  lugar consultable, pero el server no conoce rutas del cliente ni duplica
  textos del design system. Los links llevan estado en la query
  (`/temporadas/{id}?fn=N`, `/usuarios?u=N`) para caer en la pantalla ya
  enfocada; cada pantalla limpia el parametro despues de usarlo.
- **"Cobro hace N dias" se aproxima con la venta paga mas reciente**: no
  guardamos fecha de cobro (marcar como paga no sella `paid_at`), asi que la
  alerta dice "ultima venta cobrada hace N dias", que es lo que el dato
  sostiene. Si en algun momento hace falta la fecha real, es una columna
  nueva en `sales`, no un cambio de la alerta.
- **El dia del ritmo de ventas se corta en la zona horaria de la app**
  (`AT TIME ZONE $tz` con el mismo `cfg.TZ` que usa el handler para la
  ventana): en UTC las ventas de la noche caerian en el dia siguiente y el
  grafico mostraria un ritmo que nadie vivio. El handler completa los dias
  sin ventas en cero para que las barras no mientan sobre el ritmo.

## Una sola temporada en curso

`seasons.is_active` existía en el esquema desde el día uno pero no lo leía ni
lo escribía nadie: "la temporada" era, en los hechos, la última creada
(`ORDER BY created_at DESC` y `seasons[0]` en el frontend). Crear una temporada
nueva dejaba dos activas y mandaba Inicio, Rendiciones y Dirección a la vacía:
Rendiciones decía "Nadie debe rendir" con $458.000 sin rendir en la base.

Se eligió hacer real el campo en vez de agregar un selector de temporada en
cada pantalla. El coro trabaja una temporada por vez; un selector obliga a
elegir en cada visita y deja la puerta abierta a mirar la temporada equivocada
sin darse cuenta. Ahora:

- crear una temporada la deja en curso y apaga la anterior, en una transacción;
- `POST /seasons/{id}/activate` vuelve a cualquier temporada guardada;
- `ListSeasons` devuelve la activa primera, y `activeSeason()` en el frontend
  es el único lugar que decide cuál es;
- el formulario de alta avisa que la nueva pasa a ser la que se ve.

La migración 00008 normaliza lo que ya esté cargado dejando activa la más
nueva. No se agregó un índice único parcial porque el UPDATE que activa una y
apaga el resto lo violaría fila por fila (los índices únicos no se difieren);
la garantía queda en la transacción del handler.

## Los cupos se sueltan al salir del rol de corista

El tablero de asignaciones lista coristas activas (`role='seller' AND
is_active`), pero `SumAllocations` sumaba todas las filas. Cambiarle el rol a
una corista, o desactivarla, dejaba su cupo en la base: invisible en pantalla
y contando en la validación. El tablero decía "quedan 36 sin asignar", se
asignaban 36 y saltaba "las asignaciones suman 81 y el cupo es 80" — dos
números que no aparecían en ninguna pantalla.

Se eligió soltar los cupos al salir del rol (`DeleteAllocationsForUser` desde
`UpdateUser`) en vez de mostrar las filas fantasma en el tablero: un cupo de
alguien que ya no vende no es información, es un lugar bloqueado. Volver al
rol de corista no devuelve el cupo viejo; hay que reasignarlo, que es lo que
dirección haría igual.

Además, todo lo que suma cupos cuenta lo mismo que muestra el tablero
(`SumAllocations`, `FunctionsSummary.assigned` y la alerta de entradas sin
repartir filtran por corista activa), y `PUT /allocations` rechaza con 409 un
cupo para alguien que no es corista activa: por API se le podía asignar cupo a
la puerta o a dirección.

## La puerta busca por comprador, no por entrada

La búsqueda por nombre listaba una fila por entrada: una compra de tres daba
tres renglones idénticos, sin forma de distinguirlos. Marcabas uno, la hoja se
cerraba, y al volver encontrabas dos filas iguales otra vez. Asistencia ya se
había resuelto por comprador (C6); la puerta seguía por entrada.

Ahora es una fila por compra, con "1 de 3 entraron" y dos acciones: la familia
entera ("Marcar las 3") o la persona que llegó sola ("Solo 1"). Marcar el
grupo muestra un solo cartel verde con la cantidad: repetir el verde tres
veces no le sirve a nadie con gente esperando. Si alguna entrada del grupo
falla, se muestra esa y no el verde.

El agrupado usa `sale_id`, que se agregó al snapshot de la puerta. Un
dispositivo que quedó offline con un snapshot viejo no lo trae: ahí se cae a
comprador+vendedora, que en la puerta alcanza.

## Cobros parciales: un historial, no un saldo

Una venta estaba paga o no. Si el comprador dejaba una seña, la corista no
tenía dónde anotarla y la venta figuraba debiendo todo. Se eligió modelar cada
cobro como un registro (`sale_payments`: monto, método, quién y cuándo) en vez
de un solo número `paid_cents` en la venta, por tres razones: una venta se
puede cobrar mitad en efectivo y mitad por transferencia y un campo único no
lo representa; se puede quitar un cobro mal cargado sin recalcular a mano; y
es el mismo modelo que ya tienen las rendiciones, así que la app no aprende
dos formas distintas de anotar plata.

`sales.paid_cents` queda igual, como caché de `SUM(sale_payments)`, junto a
`payment_status` que ya era caché de lo mismo. Se recalcula **entero** —nunca
sumando de a poco— dentro de la transacción del cobro, así el caché no puede
separarse del historial. Tenerlo en la fila deja todos los reportes de plata
en una suma simple, sin un join extra en cada consulta.

`payment_status` sigue siendo `pending`/`paid`, sin un tercer valor
`partial`: significa "¿terminó de pagar?", que es exactamente lo que necesitan
el filtro "Deben" y los chips. Lo parcial se lee del saldo.

No se aceptan cobros por encima del saldo: eso es una vuelta, no un cobro de
esa venta. Los dos botones de siempre ("Marcar pagó — efectivo/transferencia")
ahora registran un cobro por lo que falte, y "Volver a pendiente" borra los
cobros de la venta: no hay un camino paralelo que pudiera desincronizar.

## Escritorio: media queries, no una app aparte

En una pantalla grande la app se veía igual que en el celular: una columna de
480px al medio de 1440 y la barra de pestañas abajo. Se eligió resolverlo con
una media query en 1024px —la barra de abajo se convierte en columna lateral y
el contenido usa el ancho— en vez de una segunda interfaz para escritorio: el
celular es donde se vende y se entra a la puerta, y mantener dos capas de
pantallas en sincronía cuesta el doble por cada cambio.

La navegación vive una sola vez en `components/nav.ts`; `TabBar` (celular) y
`SideNav` (escritorio) la consumen. Las dos se renderizan siempre y el CSS
elige cuál se ve: ningún componente necesita saber el tamaño de la ventana, así
que no hay parpadeo al cargar ni estado duplicado.

El modo puerta no participa: es táctil y a pantalla completa se use donde se
use, así que no lleva navegación alrededor y en escritorio se centra en el
ancho de una tablet.

## Escritorio: una sola app, no dos

C11 se resolvió con media queries y un solo juego de componentes y rutas. Se
descartó una interfaz aparte para escritorio: el celular es donde se vende y
donde se abre la puerta, y mantener dos capas de pantallas en sincronía cuesta
el doble por cada cambio.

Casi todo es CSS. `useIsDesktop()` existe sólo para los tres lugares donde el
tamaño cambia **qué se monta**, no cómo se ve: la puerta no monta html5-qrcode
en una notebook, y Rendiciones y Asistencia eligen entre master-detail y una
sola columna.

Los agrupadores que sólo tienen sentido en escritorio (`.attngrid`, `.dirrow2`,
`.md`) son `display: contents` en celular: existen en el DOM pero no en el
layout, así que el markup es uno solo y el flujo de celular queda intacto.

Decisiones puntuales:

- **El sheet y el cajón son el mismo componente.** Se mantuvo el nombre
  `BottomSheet`: lo usan cinco pantallas y el comportamiento no cambia, sólo la
  presentación.
- **El FAB no existe en escritorio.** La acción se declara una vez en
  `PageHead`, que renderiza el botón del header y el FAB; el CSS muestra el que
  corresponde. Declararla dos veces por pantalla era la forma segura de que se
  desincronizaran.
- **Una sola URL para el master-detail.** `/panel/rendiciones/:id` abre lista +
  detalle en escritorio y sólo el detalle en el celular. Un link que alguien
  manda por WhatsApp abre lo mismo de los dos lados.
- **La puerta en escritorio no tiene cámara.** Nadie escanea un QR con la webcam
  de una notebook; la mesa de entrada resuelve búsquedas con el teclado y lo
  dice al pie. De paso, una superficie menos que probar contra webcams raras.

## La paleta vive sólo en los tokens

C11 cambió la paleta sin tocar lógica: todo salió del bloque `:root`. Los pocos
hexas sueltos que había —el ámbar del "sin conexión" nocturno, el fondo del
visor de la puerta, el resalte de búsqueda, el gris de los chips— eran deuda de
iteraciones anteriores y se convirtieron en tokens (`--night-warn`,
`--surface-alt`, `--mark`, `--ink-soft`). Hoy no queda un solo color fuera del
bloque de tokens en `styles.css`, ni ninguno en los componentes.

Se renombraron los tokens para que un color tenga un nombre: `--brand-blue` →
`--indigo`, `--blue-soft` → `--indigo-soft`, `--muted` → `--text-muted`. Dejar
"blue" apuntando a un índigo era garantía de confusión en la próxima lectura.

**Dos tokens de la spec no llegaban a AA** y se corrigieron:

- `--text-muted` #7C818C da 3.91 sobre blanco y 3.52 sobre el fondo. Es el
  color del texto de 11–12px de toda la app, así que necesita 4.5, no 3.0.
  Quedó en **#6B6F78** (5.04 y 4.54): el mínimo que pasa en los dos fondos.
- `--warn` #9C6A0C sobre `--warn-soft` da 4.06, y el chip es de 10px. Quedó en
  **#90620B** (4.62).

El resto de los pares se verificó por cálculo, incluido el modo nocturno de la
puerta sobre carbón: ninguno baja de 4.5 salvo los que son decorativos.

El crema queda reservado para lo que sale del producto. La entrada pública lo
pinta con `body:has(.ticket-page)`, así la página no necesita tocar el DOM ni
hay una clase que alguien pueda olvidarse de sacar. El email no se tocó.

Los PNG del isologo se recolorearon proyectando cada pixel sobre la recta entre
los dos colores de origen y reconstruyéndolo sobre la nueva: así el
antialiasing se mantiene en vez de aparecer un borde duro. El logo azul original
se conserva porque lo sigue usando la entrada pública.

## Un solo panel de acciones, dos presentaciones

C14 pedía un componente con modal en escritorio y sheet en celular. Había dos:
`BottomSheet` (que en escritorio era un cajón lateral) y `Modal` (centrado, para
la venta nueva). Quedó uno solo, `ActionPanel`, con un `size`: `panel` (420px,
acciones cortas) y `form` (560px, un formulario completo). El cajón lateral se
fue: la spec pide centrado y no vale la pena sostener tres presentaciones.

**El foco se anota en el render, no en un efecto.** Un campo con `autoFocus`
adentro del panel se lleva el foco durante el commit, antes de que corra
cualquier efecto: si el opener se capturara ahí, se guardaría ese campo en vez
del botón de afuera, y al cerrar el foco se iría al body. Leer
`document.activeElement` durante el render es de las pocas veces que mirar el
DOM ahí está justificado, porque es el único momento en que la respuesta
todavía es la correcta.

El scrim se llama `scrim` y no `dim`: en el mockup ese nombre chocaba con el
gris de texto.

Se usa `aria-label` en vez de `aria-labelledby`: el título del panel llega como
prop y no siempre existe como nodo con id. El nombre accesible es el mismo.

**Queda un conflicto declarado con la spec.** C14 dice que la venta nueva
completa no va en pop-up, pero es lo que pediste explícitamente en la iteración
anterior y quedó andando. Se mantuvo el modal de 560px; si preferís la regla de
la spec, es sacar tres líneas de SalesPage.

## La home la arma el server, no el frontend

C12 pedía una home por rol. Se resolvió con un `GET /api/home` que devuelve la
carga ya recortada según quién pregunta, en vez de que el frontend pida cinco
endpoints y esconda lo que no corresponde.

La razón no es la cantidad de requests: es que **la corista no recibe ni un
dato global**. Lo recaudado de la función, las ventas de las demás y las
alertas de dirección no viajan y después se ocultan — no se arman. Un bug de
render no puede filtrar lo que nunca estuvo en la respuesta.

La estructura de la pantalla es la misma para los dos roles (hero → lo
accionable → contenido propio → accesos): cambian los datos, no el layout. Los
campos del rol que no corresponde vienen en cero.

**Las alertas se arman una sola vez.** `attentionAlerts` salió del handler de
Dirección para que la home use exactamente la misma lista: dos armados
distintos era la forma segura de que las dos pantallas terminaran contando
cosas diferentes.

La alerta de rendición trae `collected_cents` y `settled_cents` para que el
pop-up de la home pueda mostrar su encabezado sin pedir el reporte entero.
Resolver ahí adentro invalida `['home']` y la alerta desaparece sola.

La lateral tiene dos niveles para dirección; la barra del celular sólo muestra
el primero y se reparte en tantas columnas como pestañas tenga el rol. Cuando
dos ítems coinciden con la ruta gana el más específico: parado en
`/panel/rendiciones` se prende Rendiciones, no Dirección.

`.card` ya existía como la tarjeta angosta del login, con un `max-width` de
400px. La de la home se llama `.hcard`: el choque de nombres del que avisaba
C14 pasó igual, y se resolvió con un nombre propio en vez de tocar el login.

## Dirección muestra conclusiones, no tablas

La versión anterior era un tablero: KPIs, alertas, funciones, chart y accesos.
Mucho dato y ninguna respuesta. Ahora responde una sola pregunta —"¿cómo viene
la temporada?"— con tres bloques, y la regla es explícita: **si un dato
necesita explicación, contexto o comparación para entenderse, no va en la
pantalla, va detrás de un click**.

La plata es un solo número —lo vendido— partido en los tres estados en que
puede estar: entregado a dirección, cobrado y sin rendir, y sin cobrar. Los
tres suman exactamente lo vendido, y hay un test que lo verifica: es la clase
de cuenta que se rompe callada.

Los hallazgos los arma el server, no la pantalla, porque son comparaciones
entre funciones y necesitan umbrales. Una asistencia baja se nombra sólo si
además quedó lejos del resto: si todas rondaron el 55%, eso no es un problema
de esa función, es cómo viene el coro, y decirlo de una sola sería mentir por
recorte. Si no hay nada que decir, no se inventa una tarjeta.

El detalle no desaparece: la comparación completa —ticket promedio, cortesías,
totales— y el reparto de cupos viven en pop-ups. Eso contradice a C14, que
ponía la asignación masiva fuera de los pop-ups; gana el documento más nuevo,
que es el que muestra esa pantalla.

El promedio se redondea al peso. En un promedio los centavos son ruido:
"$7.483,87" se lee peor que "$7.484" para la misma decisión.

## El detalle de rendición sirve para reclamar

La vista respondía "cuánto debe" pero no "de dónde sale esa deuda", que es lo
que hace falta para hablar con la corista. Un "$112.000" a secas la obliga a
reconstruir de memoria de dónde sale, y en esa reconstrucción aparecen las
discusiones. Ahora el panel lista las ventas que ya cobró —comprador, función,
monto y cuándo— y suma exactamente lo que debe, con test: si el origen no
cierra con el total, el detalle no sirve para nada.

**El recordatorio manda lo mismo que muestra la pantalla.** Por eso el armado
del detalle vive en una función y no en el handler: si el mail y la pantalla se
armaran por separado podrían discrepar, y esa discusión la pierde siempre
dirección.

Cada envío queda registrado con **cuánto debía en ese momento**. La deuda
cambia; sin ese número el historial no se puede leer más tarde. También se
registran los que fallan: un recordatorio que no salió es información.

"Recordar a las N" manda emails de verdad a varias personas, así que pide
confirmación antes. No es un pop-up: el botón se transforma en la pregunta, que
para una sola decisión alcanza y no tapa el ranking que la justifica.

El panel sin selección muestra el ranking con barras comparables en vez de una
caja vacía. La barra es lo que hace comparable una deuda con la de al lado; los
números solos obligan a hacer la cuenta de cabeza.

## Temporadas: una fila por función

La vista anterior gastaba ~180 px de alto por función para mostrar cuatro
datos, y ponía dos botones índigo a todo el ancho que pesaban más que los
nombres de las funciones. Ahora cada función es una fila de ~70 px con la
barra de ocupación, vendidas sobre cupo, asignadas y recaudado en columnas
alineadas: la temporada entera entra sin scrollear. El índigo vuelve a ser
sólo para acciones.

**Temporadas ya no es una lista de temporadas.** `/temporadas` abre
directamente la que está en curso, que es lo que dirección quiere ver casi
siempre; el selector del header cambia de temporada y trae "＋ Crear
temporada…" como última opción. Crear y activar dejaron de tener pantalla
propia: eran dos acciones sueltas sosteniendo una vista entera.

Cuando se mira una temporada que no es la que está en curso aparece una barra
que lo dice y ofrece activarla. Sin ese aviso, ver números viejos y creer que
son los de hoy es cuestión de tiempo.

**Próximas y Ya pasaron, con la más cercana destacada.** Mezcladas no se podía
distinguir dos funciones con el mismo nombre. El corte usa las mismas 3 horas
de gracia que Inicio: a las 21:00, la función de las 20:00 todavía no "pasó".

Las acciones son las mismas en todas las filas: Asignar (en ámbar cuando falta
repartir, con cuánto falta), Editar y ⋮ para duplicar. En las que ya pasaron no
se ofrece Asignar: repartir cupo de una función que ya fue no arregla nada. Por
eso "Sin asignar" de la franja cuenta sólo las próximas — si contara las
pasadas quedaría un número en ámbar que nunca se puede bajar.

**Duplicar deja la fecha en blanco.** Es el único dato que seguro cambia, y
prellenarlo con el de la función vieja es la forma segura de crear dos
funciones el mismo día sin darse cuenta.

**El precio arranca bloqueado si ya se vendió, pero se puede destrabar.** El
motivo va adentro del pop-up de edición, no suelto en la lista, porque se lee
justo cuando se intenta tocar el campo. La razón verdadera no es que se alteren
las ventas hechas: `sales.amount_cents` guarda el importe de cada venta y no
cambia nunca. Lo que pasa es que de ahí en adelante la misma función tiene dos
precios y lo recaudado deja de coincidir con cupo × precio. El candado es guía,
no regla: el server sigue aceptando el cambio. Un bloqueo duro dejaría sin
salida a quien cargó mal el precio y ya vendió dos entradas, y para salir de
ahí haría falta SQL.

El chip de bloqueo cambia de texto según el caso: "Cerrada" en una función que
ya pasó, "No se edita" en una que todavía se vende. "Cerrada" en una función
futura no se entiende; el chip tiene que decir qué es lo que no se puede hacer.

**"Cancelar función" no se implementó.** El mockup la lista en el ⋮, pero no
existe en el modelo: una función no se puede dar de baja sin decidir antes qué
pasa con las entradas vendidas, con lo que las coristas ya cobraron y con lo
que tienen que rendir. Eso es una decisión de negocio, no un botón.

## Los menús son de la app, no del sistema operativo

El `<select>` nativo se dibuja distinto en cada sistema y no puede mostrar más
que una línea de texto por opción. El componente `Menu` lo reemplaza en toda la
app —no queda ninguno— y cada opción lleva su contexto: la función con su fecha
y cuántas entradas vendió, la temporada con su estado, la corista con el cupo
que le queda.

Es un solo componente con dos presentaciones, igual que `ActionPanel`: en
escritorio es un panel anclado al disparador; en celular entra desde abajo,
donde una lista pegada al dedo se toca mejor que un popover de 260 px. Va en un
portal porque los disparadores viven adentro de tarjetas con `overflow: hidden`
—las filas de Temporadas— y ahí un panel absoluto queda cortado a la mitad.

El teclado se escucha en `document` y no en el panel: al abrir, el foco todavía
está en el disparador, que vive afuera del portal, y un `onKeyDown` del panel no
vería ni la primera flecha ni el Escape.

**Una opción deshabilitada dice por qué.** "Cancelar función" en gris no explica
nada; "Ya vendió 14 entradas: primero hay que resolver los reembolsos" cierra la
pregunta sin que haya que probar.

## Cancelar una función: sólo si nunca vendió

El mockup pone "Cancelar función" en el ⋮ y ahora existe, con un límite: sólo se
puede si la función no tiene ninguna venta, ni siquiera anulada. Eso cubre el
caso real —se cargó mal y hay que sacarla— sin meterse en el otro, que no es un
botón: una función con entradas vendidas no se da de baja sin decidir antes qué
pasa con los reembolsos, con lo que las coristas ya cobraron y con lo que tienen
que rendir. El ítem queda visible pero deshabilitado, con el motivo.

Las asignaciones se borran con la función en la misma transacción: sin función
no hay cupo que repartir.

## Temporadas vuelve a tener índice

`/temporadas` es de nuevo el listado —cada temporada con su resultado— y
`/temporadas/:id` el detalle de funciones. La versión anterior mandaba
directamente al detalle de la temporada en curso; eso deja sin lugar a las
temporadas viejas, que es donde se consulta el historial.

**Tres estados, no dos.** Una temporada que se carga para el año que viene no
está en curso, pero llamarla "cerrada" es exactamente al revés de lo que es:
`en curso` (la activa), `cerrada` (ya pasaron todas sus funciones) y
`preparándose` (todo lo demás). El renglón de contexto y la barra siguen ese
estado, no `is_active`.

## Alta de temporada: los dos atajos

**Copiar la estructura.** Cargar cinco funciones a mano cada año era el trabajo
que nadie quería hacer. La copia trae lugar, cupo y precio, sin ventas. El
mockup pedía copiarlas "sin fechas", pero `starts_at` es NOT NULL y hacerlo
nullable se propagaría a todo lo que ordena por fecha —Inicio, la puerta, la
próxima función—. En vez de eso las fechas se corren **364 días**: 52 semanas
exactas, así cada función cae el mismo día de la semana del año siguiente, que
para un coro que canta los sábados es la diferencia entre ajustar y rehacer.

**"Cerrar la temporada anterior" es opcional y arranca apagada.** Antes, crear
una temporada movía Inicio, Rendiciones y Dirección de una, sin preguntar. Ahora
la nueva se carga aparte y el resto de la app sigue mostrando la de ahora; la
casilla es la que decide el cambio. Es el caso de preparar el año que viene
mientras el actual todavía vende.

El endpoint acepta `activate` y `copy_from_season_id`, y hace las dos cosas en
una transacción: una temporada creada a medias, con la mitad de las funciones
copiadas, sería peor que un error.

## Modo puerta: la app sabe cuál es la función

La pantalla pedía "elegí la función de hoy" y mostraba las cinco de la
temporada, tres de hace tres semanas. La app conoce la fecha y los horarios: lo
resuelve sola. La función de hoy ocupa la pantalla —un bloque, un botón, cero
decisiones— y el resto queda abajo. A las 20:45, en la puerta, nadie busca en
una lista.

El bloque va en carbón, el mismo fondo del modo puerta al que lleva: no es
decoración, es la continuidad entre "estoy por empezar" y "estoy escaneando".
Trae emitidas, ingresadas y cortesías, que es lo que hace falta para operar;
"38 de 45 vendidas" no decía cuántos ya entraron.

**El día que no hay función —casi todos— se muestra la próxima** con su cuenta
regresiva, y abrir la puerta pasa a ser deliberado: "Abrir igual para probar",
diciendo que los ingresos que se marquen quedan registrados. Sin esa aclaración,
probar el escáner ensucia la asistencia de una función que todavía no pasó.

**El resto de las funciones vive en la columna de al lado**, en la misma
grilla asimétrica que usa Dirección: la de hoy a la izquierda, lo que puede
hacer falta comprimido a la derecha. Cada fila dice cuándo fue y cómo terminó
—"3 sept · 29 de 61 ingresaron"— y cuando ya no queda ninguna por delante, la
lista aclara para qué sirve abrirlas: corregir un ingreso mal marcado.

Al lado va también un recordatorio de con qué conviene abrir la puerta: el
celular escanea los QR con la cámara, la compu sirve para buscar por nombre y
marcar a mano. La app ya se comporta así en cada tamaño, pero eso sólo se
descubre entrando; decirlo antes evita que alguien se plante en la puerta con
la notebook.

**La copia local se baja acá, no al entrar.** El modo puerta ya funcionaba
offline, pero la primera bajada necesita conexión y se hacía recién al abrir la
puerta —adentro del teatro, que es justo donde puede no haber señal—. Ahora la
pantalla de selección prepara el snapshot de la función destacada y lo dice:
"Listo para trabajar sin conexión · sincronizado hace 2 min". Si nunca se pudo
bajar y no hay copia previa, lo avisa en ámbar en vez de dejarlo pasar.

`comp_tickets` y `sellers` se sumaron a `ListFunctions`, que leen todos los
roles. Son conteos, no plata: mantienen la regla de esa query, y en la puerta
importa saber cuántos de los que vienen no pagaron entrada.

"Ver quiénes compraron" aparece sólo para dirección: Asistencia es una pantalla
suya, y a la persona de la puerta el botón la mandaría a un redirect.

## Vender: una caja por función (C15)

La tabla larga con bandas adentro obligaba a repetir el nombre de la función en
cada fila. Ahora cada función es su propia caja, con acento lateral índigo si
todavía se vende y verde si ya pasó, y el nombre aparece una sola vez arriba.
Por eso **no existe columna "Función"**: sería la misma palabra cincuenta veces.

Los encabezados de columna se repiten adentro de cada bloque. En un scroll
largo, un encabezado único allá arriba deja de servir a la tercera función.

**El orden de los bloques lo decide el server.** Primero las que se venden (la
más cercana primero), después las que pasaron (la más reciente primero). Se
expresa como dos claves numéricas —`past_rank` y `fn_rank`— para que el keyset
de la paginación siga siendo monótono: si el orden lo decidiera el cliente,
cada página nueva insertaría bloques arriba de lo que estás leyendo.

### El chip dice el estado, nada más

`Pagó` · `Debe` · `Cortesía` · `Anulada`, todos con el mismo ancho mínimo y
pegados a la derecha, así el borde contra el ⋮ es una línea recta. El monto y
el método viven adentro de un `<small>` que la tabla esconde: ahí el monto ya
tiene su columna y el método está en el ⋮, y repetirlos era lo que producía
chips de 46 a 108px. En celular no hay columnas, así que el `<small>` se ve y
el saldo sigue en el chip.

### La acción rápida tiene su propia columna

Reservada siempre, aunque esté vacía. Si apareciera en el lugar del chip, el
estado desaparecería justo cuando se lo va a cambiar; si no tuviera columna
propia, la fila entera se movería al pasar el mouse. Verificado: con y sin
hover la fila mide 44px y el borde derecho del chip no se mueve un píxel.

### Estado de entrega: tres, no cuatro

`Enviada`, `No llegó` y `Sin email` salen de `email_sends`. **`Abierta` no
existe**: saber si el comprador abrió el mail necesita un webhook de Resend con
su secreto de firma y una tabla nueva, y un cuarto estado que la app no puede
distinguir sería decorativo. La spec lo contempla en §4.2.

### Ordenar carga todo primero

Ordenar por total sobre media lista y llamarlo "ordenado por total" es mentir
sobre lo que todavía no se cargó. Por eso ordenar es una acción explícita que
primero termina de traer las páginas que falten (con tope de 20, o sea 1.000
ventas) y recién después reordena. El orden es por bloque: entre funciones el
orden lo sigue mandando el server.

### Los subtotales los calcula el server

El encabezado de cada bloque dice la verdad de toda la función, no de las filas
que se alcanzaron a cargar. Lo mismo la franja de arriba, que además responde
al filtro activo: hay dos resúmenes, uno con el filtro de estado (la franja) y
otro sin él (los contadores de los chips, que tienen que seguir diciendo
cuántas hay de cada tipo aunque estés mirando una sola).

### Acciones en lote

`bulk-payment` cobra lo que falte de cada venta y saltea las anuladas, las
cortesías y las ya cobradas: en una selección de veinte, que una no aplique no
puede frenar al resto. Cada cobro entra al historial como cualquier otro —en
lote o de a una, la venta termina contando lo mismo—. Pide confirmación porque
mueve plata de verdad, y el método se elige en esa confirmación.

`bulk-resend` informa cuántas se omitieron por no tener email. El export es del
server y no del cliente para que salga **todo el filtro** y no las filas
cargadas; acepta `ids` para exportar solo una selección.

La selección múltiple es de escritorio: en un celular la barra flotante tapa la
lista y compite con la barra de pestañas.

### Lo que quedó afuera

**Virtualizar dentro de un bloque.** El listado paginado ya limita lo montado
(50 por página, más a medida que scrolleás) y una temporada real tiene decenas
o pocos cientos de ventas. Virtualizar por bloque recién importa arriba de unas
500 en una sola función; con la caja por función y el virtualizador de ventana
no componen sin acrobacias, así que se difiere hasta que haga falta.

**Anular desde el ⋮.** El ítem está, pero abre el drawer en vez de anular:
anular desde un menú, sin ver la venta entera, es demasiado fácil de hacer sin
querer. La confirmación vive donde están todos los datos.

## Quién es una persona y quién participa de una temporada

`users.role` + `users.is_active` mezclaban dos cosas distintas. No había forma
de decir "Norma cantó en 2025 pero no en 2026": desactivarla la borraba también
del año en que sí vendió, porque el rol vivía en la persona y no en su
participación.

Ahora `users` guarda identidad y credenciales, para siempre, y
**`season_members`** dice quién está en cada temporada y con qué rol. Las
ventas y las asignaciones ya colgaban de funciones, que cuelgan de temporadas,
así que el histórico quedó intacto sin tocar nada más.

**El rol es por temporada.** Alguien puede ser corista un año y estar en la
puerta al siguiente. Los permisos se resuelven contra la temporada en curso: el
rol efectivo sale de `season_members`, y con `left_at` puesto se apaga —dejó el
coro a mitad de año, no vende más, pero sus ventas y su deuda siguen contando—.

**Nunca se borra una persona.** Si este año no participa, simplemente no tiene
fila para esta temporada. Sigue existiendo, sigue apareciendo en los números de
los años en que estuvo, y se la reincorpora con un click.

**Sacar a alguien de la temporada ya no le saca la cuenta.** Antes,
`is_active = false` bloqueaba el login. Ahora entra igual pero sin rol, y sin
rol no puede hacer nada: lo único que le queda es mirar su propio historial de
ventas y su rendición. Eso es lo que habilita `RequireHistory`, que pasa a quien
es corista ahora o lo fue alguna vez —quien sólo estuvo en la puerta no tiene
ventas propias que mirar, así que no pasa—.

### El arranque

Con el rol adentro de `season_members`, sin temporada nadie tiene rol, y sin
rol nadie puede crear la primera temporada. Por eso `make seed` ahora crea el
admin **y** la primera temporada juntos. Y por las dudas, cuando no hay ninguna
temporada cargada el rol se cae a la membresía más reciente que la persona
tenga: es el único caso en que mirar el pasado es lo correcto.

**Crear una temporada te mete en ella como dirección**, y activar una temporada
que no tiene dirección también. Sin eso, cambiar de temporada era una forma de
quedarse afuera de la propia app.

### El backfill

Quien tuvo actividad en una temporada —ventas, asignaciones o rendiciones—
queda como miembro de esa temporada con el rol que tenía. Es la parte que
arregla el histórico. Y la temporada en curso se lleva a todo el que estaba
activo, tenga o no actividad todavía: ese es el equipo de ahora. Quien estaba
desactivado no entra en la temporada en curso, que es exactamente lo que era.

Verificado sobre los datos reales: 12 usuarios (1 dirección, 10 coristas, 1
puerta) → 12 membresías con su rol, y los $458.000 sin rendir siguen dando lo
mismo.

## Equipo: bloques por rol y las columnas que Eli necesita

La vista mostraba nombre y mail, nada más, con el chip "Corista" repetido once
veces debajo del encabezado "Coristas · 11". Ahora **el rol lo dice el bloque**
—con su acento lateral: carbón dirección, índigo coristas, verde puerta— y la
columna Estado dice lo que sí varía: activa, invitación pendiente o dejó el
coro. Son cosas distintas y ahora viven en lugares distintos: antes
"Invitación pendiente" pisaba el rol y de esas dos personas no se sabía qué
eran.

Las cuatro columnas nuevas responden por qué se entra a Equipo: **vendidas**,
**uso del cupo** —con barra, porque un 94% al lado de un 31% se compara de un
vistazo y los números solos obligan a leer fila por fila—, **sin rendir** con
enlace a Rendiciones, y **último acceso**. Arriba de 100% el porcentaje se
pinta en ámbar: no es que aprovechó bien el cupo, es que vendió más de lo que
tiene asignado, y eso hay que mirarlo.

**El avatar es siempre índigo.** El rol lo comunica el bloque; que Eli tuviera
avatar negro y el resto índigo hacía que el color de una persona pareciera
significar algo.

El selector de temporada manda también acá, y quienes no participan de este año
quedan en un bloque plegado abajo, con su historia y un botón para
reincorporarlas.

## El asistente de temporada pregunta quién sigue

Es el momento natural para resolverlo: al crear la temporada nueva, un segundo
paso trae a todo el equipo anterior **tildado y con su rol precargado**, y con
el dato que hace falta para decidir —cuánto vendió cada una y si debe rendir—.
Se destilda a las que se fueron y se les cambia el rol a las que pasan a la
puerta.

El pie no es decorativo: dice *"Seguirán 11 de 12 · Beatriz queda fuera con
deuda pendiente"*. Dejar afuera a alguien que todavía debe plata es una
decisión válida, pero no puede ser una que se tome sin verla; por eso el pie
vive fuera de la lista que scrollea.

## C16 · Fase 1 — el saldo de la corista y los accesos que sobraban

**El bug.** "Mi rendición" en la home de la corista apuntaba a
`/panel/rendiciones`, que está bajo `RequireAdmin`: tocaba y rebotaba al
inicio. El número no se veía en ningún lado, así que la única forma de saber
cuánto tenía que entregar era preguntárselo a Eli.

Ahora viaja en `GET /api/home` como `my_settlement` y se muestra en su home.
Sale de **la misma consulta que usa Plata** —`SettlementsReport` filtrada por
su fila— y no de un cálculo nuevo: dos cuentas del mismo saldo terminan
discrepando, y esa discusión la pierde siempre la corista. Hay un test que
compara los dos números y falla si divergen.

El bloque tiene dos estados, y el segundo importa tanto como el primero: con
saldo va en ámbar con el monto y cuántas ventas lo componen; sin saldo dice
**"Estás al día"** en verde. Un bloque que desaparece cuando no hay deuda deja
a la persona sin saber si está al día o si la app no se enteró.

**El panel de ventas se fue.** `SalesReportPage` mostraba la misma franja que
Ventas y agrupaba por corista o por función, que ya resuelven los filtros de
Ventas y la columna "Vendidas" de Equipo. Se eliminó la pantalla, el cliente,
el handler y la query `SalesReport`. Los dos tests que lo usaban ahora le
hacen la misma pregunta al listado (`GET /api/sales`), que es donde vive: la
invariante de que una venta anulada no cuenta sigue cubierta.

`/panel/ventas` queda como redirect a `/ventas`. Todas las rutas que C16
elimina quedan redirigiendo: hay links en emails y favoritos en celulares que
no se pueden romper.

**Una acción primaria por pantalla.** La home tenía tres botones de "Nueva
venta" —header, fila del celular y CTA del hero de la corista— y dos de "Modo
puerta". Queda uno de nueva venta por viewport: el del header en escritorio, el
de abajo del hero en celular. Es la misma acción declarada una vez por
breakpoint, no dos botones. "Modo puerta" salió de la home: es una pestaña de
la navegación.

Los "Accesos rápidos" se eliminaron enteros. Repetían la lateral, y uno de sus
cuatro links era justamente el que estaba roto.

**"Vender" pasa a "Ventas"** en la navegación: la pantalla es el listado;
vender es una acción adentro.

## C16 · Fase 2 — una sola temporada para toda la app

`SeasonPage`, `SettlementsPage`, `DireccionPage` y `UsersPage` llamaban cada
una a `listSeasons` y guardaban su propia elección. Cambiar de temporada en
Rendiciones no cambiaba Temporadas, y las cuatro podían estar mirando años
distintos a la vez sin que nada lo dijera.

Ahora hay un `SeasonProvider` y el selector vive **arriba de la navegación**,
no adentro de una pantalla: la temporada es contexto de todo lo que está
debajo, no una opción de una vista.

**La fuente de verdad es `?t=<id>` en la URL**, con `localStorage` como memoria
entre sesiones y la temporada en curso como default. La URL primero porque así
un link comparte lo que la persona está viendo; y si se eligió una que no es la
en curso, el provider la escribe en la URL aunque se haya llegado por un link
sin parámetro — recargar cae en la misma temporada.

**Que no sea la temporada en curso se ve sin abrir el menú**: un punto verde
cuando lo es, un chip "Cerrada" cuando no. Es la diferencia entre mirar el año
pasado y creer que estás mirando el de ahora.

Sólo dirección elige. La corista y la puerta operan siempre sobre la temporada
en curso: para ellas ni se pide la lista, y `GET /api/home?season_id=` ignora
el parámetro si no es admin.

### Dos cosas que el selector obligó a arreglar

**Ventas no estaba acotada a una temporada.** El listado mezclaba todos los
años: con una sola temporada cargada no se notaba, pero el selector lo habría
vuelto mentira al toque. `ListSalesPage` y sus tres agregados —el resumen, el
resumen filtrado y los subtotales por función— ahora filtran por
`f.season_id`, igual que el export y el menú de vendedoras.

**La home tampoco.** `GET /api/home` usaba siempre la temporada activa, así que
el selector podía decir 2025 mientras la home mostraba la próxima función de
2026. Acepta `season_id` para dirección. El subtítulo dejó de repetir el nombre
de la temporada: lo dice el selector, dos centímetros más arriba.

El asistente de alta salió de `SeasonsPage` a `season/NuevaTemporada.tsx`, para
que "Crear temporada…" se pueda abrir desde el selector sin pasar por el
índice. `SeasonsPage` lo importa; no hay dos formularios.

## C17 · Pieza A — una organización por grupo

Acapelius deja de ser la app de un coro: cada grupo es una `organization` y
todo lo que tiene dueño cuelga de ella. Backend puro; la app no cambia.

**La columna va sólo en `users` y `seasons`.** Lo demás —funciones, ventas,
entradas, ingresos, cupos, participación, rendiciones, cobros, recordatorios,
envíos— cuelga por FK de una de esas dos y se filtra por join a `seasons`. Un
join más por consulta es barato y no duplica la verdad; una columna repetida
en diez tablas es diez lugares donde puede quedar mal.

**El filtro es un parámetro de cada consulta, no Row-Level Security.** Se
evaluó RLS y se descartó: el rol con el que la app se conecta a la base local
es superusuario con `bypassrls`, así que las políticas se ignorarían en
silencio y el aislamiento sería un decorado. Con el parámetro no hay
ambigüedad: 99 consultas de sqlc reciben `organization_id`, y
`internal/db/isolation_guard_test.go` recorre por reflexión todos los métodos
de `Queries` y falla si alguno no lo lleva —salvo los que están en su lista
con motivo (las públicas, el login, y las hijas de una venta ya resuelta).
Agregar una consulta sin filtro no compila con los tests.

**La organización sale de la sesión, y fallar es cerrado.** `s.org(ctx)` lee
`OrganizationID` del usuario cargado en el contexto. Sin sesión vale 0, que no
coincide con ninguna organización: si a un handler se le escapara una
consulta, no vería nada en vez de ver todo. La cookie sigue guardando sólo
`user_id`; la organización viene de la fila del usuario, que nadie puede
falsificar desde afuera.

**Un recurso ajeno no existe: 404, nunca 403.** Las consultas por id llevan
el filtro en el `WHERE`, así que una venta, función, temporada o persona de
otra organización devuelve `ErrNoRows` y cae en el mismo 404 que un id
inventado. Un 403 confirmaría que el id existe en otro lado. Lo mismo para
los filtros `?season_id=` y `?function_id=`: pedir un listado "de la
temporada de otro" es pedir un recurso ajeno, y responde 404 en vez de una
lista vacía. `?seller_id=` de otra organización sí devuelve vacío: es un
filtro sobre lo propio, no un recurso.

**Escribir sobre algo ajeno tampoco inserta.** Los `INSERT` que reciben un
id (crear venta sobre una función, sumar a alguien a una temporada, asignar
cupo, rendir) están escritos como `INSERT … SELECT … WHERE` la función o la
temporada sea de la organización: con un id ajeno no insertan nada y el
handler recibe `ErrNoRows`. Las acciones masivas (`bulk-payment`,
`bulk-resend`) traen las ventas acotadas y comparan cuántas pidieron con
cuántas volvieron: si falta una, 404 y no se toca ninguna.

**El email es único por organización, no global.** La misma persona puede
cantar en dos grupos. El login prueba la contraseña contra cada cuenta con
ese email, empezando por la que entró más recientemente, y abre la primera
que coincide. Si alguien tiene exactamente la misma contraseña en dos
grupos entra al que usó último; puede cambiar una de las dos. Se anota como
límite conocido; la alternativa (elegir organización en el login) es una
pantalla más para un caso que todavía no existe.

**Una sola temporada en curso por organización, garantizado por la base.**
Índice parcial `seasons_one_active_per_org`. Obligó a partir "activar" en
dos pasos —apagar todas, encender una— dentro de una transacción: un solo
`UPDATE … SET is_active = (id = $1)` chocaba con el índice cuando Postgres
procesaba la nueva antes de apagar la vieja. Por lo mismo `CreateSeason`
recibe `is_active`: crear una inactiva y "restituir" la anterior ya no hace
falta.

**Migración.** `00012_organizations.sql` crea la tabla, agrega la columna a
`users` y `seasons`, y si hay datos crea "Coro Acapelius" (`choir`, slug
`acapelius`) y se los asigna: hoy hay un solo coro, el UPDATE no tiene
ambigüedad. En una base vacía no crea nada; la organización la crea `make
seed` (o, en la pieza B, el alta de cuenta). Verificado en la base local con
los datos del coro: 12 personas, 1 temporada, 48 ventas, 4 funciones, todos
en la organización 1, y cada endpoint devuelve exactamente lo mismo que
antes.

**Vocabulario (A.3).** `useTerms()` en `web/src/auth/terms.ts` lee el
`kind` de la sesión y devuelve corista/integrante, el coro/el elenco,
lugar/sala. Está listo para que ningún componente nuevo escriba "corista" a
mano. Los 17 archivos que hoy lo tienen escrito **no se tocaron** en esta
pieza: A es backend puro, y ese barrido es un cambio de UI que va con la
primera organización `theatre` real (pieza B o después), no antes.

**Pendiente que esto deja a la vista:** `cmd/seeddemo` genera SQL contra el
esquema viejo (`users.role`, `users.is_active`) y no corre desde
`season_members`; lo rehace la pieza C, que necesita sembrar la organización
demo de todas formas.

## C17 · Pieza B — la landing, el alta y la app en /app

**La app se mudó a `/app`; la raíz es de la landing.** `base: '/app/'` en
Vite y `basename` en el router. Las páginas públicas de entradas (`/e/`,
`/t/`) se quedan en la raíz —hay links en emails ya enviados— y son las
únicas rutas del SPA sin el prefijo: `main.tsx` elige el `basename` mirando
la URL. Las rutas viejas de la app (`/ventas`, `/puerta/3`, `/panel/…`)
responden 301 a `/app/…` conservando la query: es la regla del 404 de Go
para cualquier ruta sin extensión.

**El login salió de la app.** Sin sesión, `/app/*` manda a
`/entrar?next=…` (una página del sitio, no un componente); al entrar vuelve
a `next` sólo si empieza con `/app`. `LoginPage.tsx` se borró: un solo login,
en el lenguaje afiche. En desarrollo Vite proxea `/entrar`, `/crear-cuenta`,
`/demo` y `/site` al server Go, así que el flujo es el mismo que en
producción; el frontend se abre en `http://localhost:5173/app/`.

**El sitio público es HTML estático embebido en el binario, sin bundle.**
Vive en `web/src/public/` (landing, alta, login, demo, `afiche.css`,
`site.js`, fuentes y la imagen de Open Graph) y Go lo sirve con
`//go:embed`. Tokens propios (`--paper`, `--ink`, `--ticket`, `--indigo`);
nada de los tokens de la app, ni al revés. Las fuentes (Anton, JetBrains
Mono, Inter) se sirven desde `/site/fonts/` con `font-display: swap` y sólo
Anton se precarga: es la que dibuja el titular. Lighthouse local de la
landing: 99 rendimiento, 100 accesibilidad, 100 buenas prácticas, 100 SEO
(99/100 en mobile); la landing no descarga `/app/assets/*`.

**La imagen de Open Graph es una captura.** `og.png` se generó con Chrome a
partir de un HTML en el mismo lenguaje; no hay pipeline: si cambia el
titular, se vuelve a capturar. Las URLs absolutas de `og:image` y
`canonical` van escritas en el HTML (el dominio es uno solo).

**`POST /api/signup` hace todo en una transacción**: organización, su
dirección (sin contraseña provisoria: la acaba de elegir), la primera
temporada activa (`Temporada <año>`) y la membresía admin; después abre la
sesión (`auth.OpenSession`) y la página manda a `/app`. Contraseña ≥ 10
(`domain.MinSignupPasswordLength`, más alta que la de las coristas: es la
cuenta que administra todo). El slug sale del nombre (`domain.Slugify`) con
sufijo `-2`, `-3`… si choca. Límite de 5 requests por hora por IP —cuenta
también las que fallan la validación— y un campo `website` invisible: si
viene lleno, responde "listo" vacío y no crea nada.

**Sin verificación de email.** Deuda conocida (spec §B.3): hoy cualquiera
crea una cuenta con cualquier email. Va junto con "olvidé mi contraseña",
que tampoco existe: la página de login dice que se la pida a la dirección.

**Las PWAs instaladas antes de `/app` tenían un service worker con alcance
`/`.** Ese SW habría respondido la landing con la shell vieja cacheada.
`/sw.js` ahora sirve un worker de baja: borra los caches, se desregistra y
recarga las pestañas, que registran el nuevo en `/app/sw.js` con alcance
`/app/`. El manifest viejo (`/manifest.webmanifest`) sigue existiendo con
`start_url: /app/`, y los íconos y `email-logo.png` (que usan los mails ya
enviados) se siguen sirviendo en la raíz.

**`/demo` todavía no es la demo.** Hasta la pieza C es una página que lo
dice y ofrece crear la cuenta; los botones "Probar la demo" ya apuntan ahí
para no tocar la landing después. Términos, privacidad y contacto no
existen: el pie no los promete.

**Los mails de invitación apuntan a `/entrar`**, no a la raíz: con sesión la
raíz redirige a la app, pero sin sesión mostraba la landing a alguien que
sólo quería loguearse.

## C17 · Pieza C — la demo es una organización más

**Una organización con `is_demo`, no un sistema aparte.** `internal/demo`
la siembra: dirección, 10 integrantes (dos que nunca entraron), una persona
en la puerta, cuatro funciones (tres hechas, una en venta), 50 ventas con
los cuatro estados de pago más una anulada, cortesías, cupos derivados de lo
vendido (el cierre queda con 58 sin asignar a propósito), ingresos con
asistencia dispareja —la gala se vendió bien y fue el 25%: es el hallazgo
que Dirección tiene que mostrar— y rendiciones parciales. Nombres
inventados; mails en `@demo.acapelius.local`, que no rutea.

**`Reset` borra y vuelve a sembrar, en una transacción, sólo lo de esa
organización.** Como casi ninguna FK tiene `ON DELETE CASCADE`, el borrado
va en el orden que exigen las claves, siempre con un join a la organización
demo: el resto de la base ni se mira. El id de la organización se conserva
entre reinicios, así las sesiones abiertas siguen apuntando a ella. Lo
corren tres cosas: el server al arrancar si la demo no existe
(`EnsureSeeded`, para que un deploy nuevo la tenga sin pasos a mano), una
goroutine del server todas las noches a las 4 (hora de `TZ`; hay una sola
instancia, no hace falta un scheduler afuera), y `make demo-reset` /
`go run ./cmd/demoreset`. `DEMO_ENABLED=false` apaga las dos primeras.

**La sesión de invitado es una sesión común con vencimiento propio.**
`POST /api/demo/session` abre sesión como la dirección de la demo y guarda
`demo_until` (6 horas) en la sesión; `CurrentUser` la destruye pasada esa
hora aunque la cookie viva 30 días. Con el rate limit del login. `/demo` la
llama sola al cargar y manda a `/app`: en local, un segundo.

**En la demo no sale ningún mail: `email_status: preview`.** Los tres
puntos que mandan (entrada, invitación, recordatorio) preguntan
`auth.IsDemo(ctx)` y devuelven `preview` sin tocar el driver; el registro
(`email_sends`, `settlement_reminders`) queda con ese estado, que la
migración 00013 agrega a los `CHECK`. La app lo muestra donde diría
"enviada": "En la demo no se mandan mails" y el link de la entrada, que ya
estaba en pantalla. Se eligió no cambiar el driver por request: un driver
`preview` que devuelva éxito diría "enviada" y mentiría; uno que devuelva
error diría "no salió" y también.

**Lo bloqueado**: cambiar la contraseña (403: la cuenta es compartida y
dejaría afuera al siguiente). No hay "eliminar organización" que bloquear.
El resto está habilitado a propósito, incluso crear gente y anular ventas:
el reinicio lo deshace.

**La barra de la demo es la única concesión afiche adentro de `/app`**:
fija arriba, negra con el botón en `--ticket`, tipografía mono; la shell se
corre 34px y la navegación de escritorio también. Colores propios en el
CSS, no tokens de la app.

**`cmd/seeddemo` se borró.** Generaba SQL contra el esquema anterior a
`season_members` (ya no corría) y sembraba dentro del coro real; la demo lo
reemplaza con la misma idea en su propia organización.

## C17 · Pieza D — la entrada pública es un talón

`/e/{code}` y `/t/{code}` son lo único del producto que ve gente que no usa
la app, y son literalmente una entrada: el lenguaje afiche les queda mejor
que el de Papel pautado. Siguen siendo rutas del SPA (el QR se dibuja en el
browser con el payload firmado; eso no cambió), pero con su propio CSS
(`web/src/pages/entrada.css`) y sus propios tokens bajo `.ent`: no usan los
de la app ni la app usa los suyos. Las fuentes son las del sitio público,
servidas por Go en `/site/fonts` (Vite avisa que no las resuelve en el
build; es lo esperado: se resuelven en runtime).

El talón: cabecera negra con la función, la fecha en mono y la sala; "a
nombre de" con el comprador y el chip de cortesía; el troquel punteado con
las dos muescas; un QR por entrada con su etiqueta ("Entrada 2 de 3 · ya
ingresó") y el botón de reenviar cuando la compra tiene más de una. Una
venta anulada muestra el aviso en el lugar de los QR, en rojo. Pie con quién
la vendió. Se borró el bloque de estilos viejo de `styles.css`.

## C18 · Paso 1 — tokens y primitivos en lenguaje afiche

La app deja Papel pautado y pasa al sistema de la landing, con otra
intensidad: papel, bordes de 2px, cero radios, cero sombras, mono en
mayúsculas para etiquetas, Anton para cifras y títulos. Este paso reescribe
los tokens y los primitivos de `src/ui/` y deja `/app/dev/ui` como
inventario; las pantallas se van después, una por una.

**Los tokens viejos siguen existiendo como puente, apuntando a la paleta
nueva.** `styles.css` tiene 7.000 líneas que nombran `--bg`, `--surface`,
`--line`, `--indigo-soft`… en cientos de reglas que todavía no se
reescribieron. Borrarlos hoy dejaba media app sin color. Están en un bloque
marcado "PUENTE" al final de `:root`, apuntando cada uno a su equivalente
afiche (`--surface` → `--paper2`, `--indigo-soft` → `--paper3`, etc.), así
la app entera cambia de temperatura ya y ningún estilo nuevo los usa. El
bloque se borra en el paso 5, cuando el grep de tokens viejos dé cero.

**Radios y sombras se borraron de una, no rule por rule.** Las 140 líneas
`border-radius` y las 17 `box-shadow` del CSS eran declaraciones sueltas;
se eliminaron en bloque, más los dos estilos inline (menú de la cuenta,
formulario de venta). `grep -r "border-radius\|box-shadow" web/src
--exclude-dir=public` da cero. El foco pasa a `outline: 2px solid --ticket`
(la sombra era el anillo de foco). Las muescas del troquel de la entrada
pública, que eran círculos, ahora son cuadrados girados.

**Anton tiene un solo peso.** Las reglas viejas piden `font-weight: 800`
sobre `--font-display`; sin `font-synthesis: none` el browser fabrica una
negrita falsa. Con eso, cualquier `800` que quede sobre Anton rinde el peso
real. Hasta que cada pantalla se reescriba, algunas etiquetas chicas que
eran Archivo 10px uppercase salen en Anton en vez de mono: se ven como
etiqueta condensada, no rompen nada, y se corrigen pantalla por pantalla.

**Contraste (aceptación §8.4), calculado:** tinta/papel 16.3 · `--ink2`
sobre papel 6.5, sobre papel3 5.9, sobre papel2 7.3 · chips de contorno
sobre papel2: ok 6.5, warn 5.9, bad 7.1, índigo 7.8 · papel sobre
`--ticket` (botón primario) 4.54 · papel sobre `--warn` (filtro "Deben"
activo) 5.3. **Uno no llegaba**: el eyebrow del hero, `--ticket` sobre tinta,
da 3.6. Se agregó `--ticket-on-ink: #EC6E4C` (5.1:1) para texto naranja
sobre fondo tinta; `--ticket` sigue igual como fondo y acento. Es el único
hexa fuera de la lista del spec, y está documentado acá.

**Lo que cambió de forma sin cambiar de API:** Button (primary ticket,
ghost papel2 + borde tinta, ink, danger contorno; 44px, `--xs` 36px),
StatusChip (contorno 1.5px, mono 9.5px, `min-width: 74px`, anulada
tachada), Panel (2px tinta, `.panel__head` con borde inferior 2px y título
Anton), tabla de Ventas (thead papel3 mono 9px, filas 44px con 1px `--hair`,
hover papel3), tira de resumen (celdas con troquel punteado), hero de
función (tinta, eyebrow naranja), FilterChips (1.5px, activo tinta, "Deben"
activo ámbar), Input/Select/Search (2px tinta, foco naranja), Sheet/Modal
(2px tinta, scrim `rgba(20,20,20,.55)`), Avatar (cuadrado, 1.5px, Anton,
sin fondo), TabBar (borde superior 2px, activa en tinta, separadores 1px),
Sidebar (borde derecho 2px, temporada arriba separada por 1px, ítem activo
tinta con borde izquierdo ticket). Ningún componente cambió props ni
comportamiento; los 53 tests de front pasan sin tocar.

**`/app` con barra.** Vite en desarrollo sirve `/app/` pero no `/app`; el
login y la demo mandan ahora a `/app/`, que en producción Go resuelve igual.

## C18 · Paso 2 — Ventas

La pantalla más densa, y la prueba de que el sistema aguanta: casi todo
vino de los primitivos del paso 1. Lo que hubo que decidir a mano:

**Qué va en cada tipografía dentro de la fila.** Comprador y vendedora en
Inter (son nombres, se leen); cantidad y total en Anton 14px (son cifras,
se miran); fecha de venta y estado de entrega en mono 10px en mayúsculas
(son datos). El mockup pone a la vendedora en mono; el spec manda Inter
para nombres de personas, y el spec gana. En celular el renglón "3 entradas
· vendió Carolina Vega" vuelve a Inter por lo mismo: lleva un nombre.

**Las etiquetas chicas que heredaban Anton pasaron a mono de una vez, en
todo el CSS.** Toda regla con `--font-display`, mayúsculas y cuerpo ≤ 11.5px
era una etiqueta de Archivo; un script las cambió a `--font-mono` (15
reglas). Lo que queda en Anton (60 reglas) son títulos, cifras y
contadores. Se sacaron de Anton los dos únicos inputs que lo usaban (monto
de cobro y cupo por corista): un campo se lee mientras se escribe.

**La tira de resumen y el sheet.** `.tstrip` (la de Ventas y Temporadas) es
ahora el contenedor de 2px con troqueles punteados, igual que `.sumstrip`.
En la cabecera del sheet, la regla `.sheet-head span` alcanzaba también al
contenedor del nombre y lo pasaba a mono en mayúsculas; ahora solo el
renglón de datos es mono.

**La barra de selección** dejó el carbón redondeado: tinta con borde de
2px, título en Anton y acciones en mono con contorno papel. El aviso de
lote es papel2 con borde verde.

## C18 · Paso 3 — Inicio y Puerta

**El nocturno de la puerta pasa a obligatorio de noche (spec §6).** El papel
es más luminoso que el gris anterior y en una sala a oscuras encandila.
`nocturnoPorDefecto(starts_at)` en `door/logic.ts`: sin preferencia guardada,
una función que empieza a las 19 o más tarde arranca en nocturno. El toggle
sigue existiendo y guarda la preferencia por dispositivo
(`acapelius-door-night`); si la persona lo cambió alguna vez, manda su
elección. La preferencia se guarda como antes (`'1'`/`'0'`), así que a
quien ya la tenía no le cambia nada.

**El modo puerta declara sus variables una vez.** `--door-line`,
`--door-hair`, `--door-panel` y `--door-muted` se definen en `.door` y se
redefinen en `.door.night`; las reglas de adentro las usan y no hay más
pares `.door.night .x` para cada elemento. Primario: tinta de día, papel
con texto tinta de noche. Los paneles verde y rojo del resultado no cambian
con el modo: son semánticos. El "en línea" verde sobre tinta usa un verde
más claro (`#6dc79a`, 8.4:1) porque `--ok` sobre `--night-bg` da 3.1.

**Inicio**: hero con troqueles verticales y CTA de contorno papel; las
alertas con ícono de contorno y acción en mono subrayada; la tabla corta de
últimas ventas con el mismo thead papel3 de Ventas; "Tenés que rendir" con
borde ámbar de 2px sobre papel2 y la cifra en Anton 28px. El anillo de
marca del hero se apagó (`display: none` en vez de borrarlo del DOM: A no
toca marcado).

**Puerta (elegir función)**: el bloque de hoy en tinta con eyebrow
`--ticket-on-ink` y troqueles; próximas y anteriores en paneles de 2px; los
avisos con acento lateral de 6px. Los títulos de bloque (`.sectrule`) pasan
a Anton 12px con regla de 2px, igual que `.ghead` en Inicio.

## C18 · Pasos 4 y 5 — el resto de pantallas y la auditoría

**El puente se fue.** Los nombres de Papel pautado (`--bg`, `--surface`,
`--line`, `--indigo-soft`, `--danger`…) se reemplazaron en todo el CSS por
su equivalente afiche (256 usos) y el bloque "PUENTE" de `:root` se borró.
Como cada alias ya apuntaba al valor nuevo, ese reemplazo no cambió nada en
pantalla; lo que cambió vino después, regla por regla.

**Índigo sólo donde significa cortesía.** De 51 usos quedaron 13: chips,
íconos y puntos de cortesía, la barra "asignadas" y los avatares
`--blue`. Todo lo demás que era índigo por ser "acción" o "activo" pasó a
tinta (links, encabezados, selección de fila, checks) o a ticket (barras de
progreso, foco de fila en la mesa de entrada, tag "próxima", ítem de
acción del menú). El botón de marcar ingreso en la mesa de entrada pasó a
verde, como el de la puerta: es el mismo acto.

**Contenedores a 2px, filas-tarjeta a 1.5px.** Diecisiete paneles que
tenían borde de 1px `--line` (KPIs, tarjetas de rendición, mesa de
asistencia, tabla de funciones de Dirección, lista de temporadas…) pasaron
a `2px --ink`; trece filas que son tarjetas sueltas (persona, rendición,
ingreso, fila de la mesa de entrada) a `1.5px --ink`, para que una lista de
diez no sea diez marcos pesados. Las etiquetas de estado de función
(`.fntag`, `.fnpill`, `.season-pill`, "en curso", "hecha", "cerrada") pasan
de relleno a contorno mono, como los chips. La temporada en curso se marca
con el acento lateral ticket en vez de un fondo entero.

**Auditoría final (aceptación §8):** `grep -r "border-radius\|box-shadow"
web/src --exclude-dir=public` → 0. Hexas en `styles.css`: los 14 del spec
más los tres "sobre tinta" (`--ticket-on-ink #EC6E4C`, `--ok-on-ink
#6DC79A`, `--warn-on-ink #E8A33D`), todos como tokens en `:root`; ningún
hexa ni token viejo en los `.tsx`. Anton no aparece en ninguna regla de
párrafo, subtítulo, nota, input ni celda de texto (sí en cifras de tabla,
que es lo que pide el spec). Tests de front sin tocar: 54 verdes. La
landing (`web/src/public/`) no importa nada de la app ni al revés.

**Lo que no se hizo a propósito:** el marcado no cambió en ninguna
pantalla (ni siquiera para reproducir el listado en números romanos del
mockup de Inicio); es un reemplazo de estilo, como manda el spec. Y
`useTerms()` sigue sin barrer los "corista" escritos: es otra tarea.

## Modo claro / oscuro de la app

**Tres opciones, no dos: Claro, Oscuro y Sistema.** Vive en el menú de la
cuenta (abajo de la sidebar en escritorio, bajo el avatar en celular).
Sin elegir nada manda `prefers-color-scheme`; elegir guarda
`acapelius-theme` por dispositivo y fija `data-theme` en `<html>`. Se
aplica en `main.tsx` antes de que React pinte, para que no haya un flash del
modo equivocado. Es independiente del nocturno del modo puerta, que sigue
decidiéndose por la hora de la función.

**Es el mismo sistema, invertido.** Papel oscuro (`#141414`, paneles
`#1C1B19`, bandas `#26251F`, líneas `#3A3832`), tinta clara (`#F4F1EA`,
secundario `#B4B1A9`). Los semánticos usan sus variantes claras (`--ok
#6DC79A`, `--warn #E8A33D`, `--bad #E5736B`, `--indigo #9B9DF0`) porque los
del spec no llegan a AA sobre `#141414`. Cero radios, cero sombras, misma
tipografía; solo cambian los tokens.

**El naranja se partió en dos tokens.** Como fondo (botón primario, FAB,
acento lateral) `--ticket` no cambia y lleva `--on-ticket` (papel claro)
encima en los dos modos: texto oscuro sobre `#C4401E` daba 3.2. Como texto
(cifras en Dirección, eyebrows, tags "próxima") es `--ticket-text`, que en
oscuro pasa a `#EC6E4C`. Las 17 reglas con `color: var(--ticket)` usan ahora
`--ticket-text`.

**El hero y el bloque de la puerta son negros en los dos modos.** Son el
"talón" de la marca, no una superficie más; invertidos quedaban blancos con
los velos claros invisibles. Tienen tokens propios (`--hero-bg`, `--hero-fg`,
`--hero-fade`, `--hero-line`, `--hero-track`); en oscuro el fondo baja a
`#0A0A09` para despegarse del papel, y el borde de 2px los recorta.

**Lo que no cambia con el modo:** la landing y el alta (papel siempre: son
un afiche), la entrada pública, la barra de la demo y los paneles verde y
rojo de la puerta.

## C18.1 · Jerarquía de bordes

C18 puso 2px en todo y la app se leía como cajas dentro de cajas; en
oscuro, peor, porque un borde claro brilla. `docs/BORDES_C18-1.md`
reemplaza la sección 3 (Forma) de `AFICHE_APP_SPEC.md` con seis niveles.

**Los componentes no eligen grosor ni color: leen tokens de línea.** En
`:root` hay `--line-head` (nivel 1, la regla bajo el encabezado de página),
`--line-hero`, `--line-edge` (estructura: sidebar, tab bar, cabeceras de
panel), `--line-box` (paneles, bloques, modales, filas-tarjeta),
`--line-ui` (botones, inputs, filtros, segmentados) y `--line-mark`
(avatares). En claro valen `2px --ink` / `1px --edge` / `1.5px --ink`; en
oscuro `--line-box` es `1px transparent` (el panel se distingue por
superficie y no cambia de tamaño), `--line-ui` y `--line-mark` bajan a `1px
--edge`, y la regla del encabezado a `1px --edge`. Ninguna regla dice
"si es oscuro"; solo cambian los tokens.

**Tokens nuevos**: `--edge` (estructura y contenedores) y `--hair` más
claro para divisiones; `--ink2` pasa a `#6B6559` (5.1:1 sobre papel, 4.8
sobre papel3). Los nombres del spec (`--bg`, `--sur`, `--sur2`) existen
como alias de `--paper/2/3`, que siguen siendo los canónicos en el CSS.
El oscuro cambia entero a los valores del spec: fondo `#1A1815`,
superficies `#211E1A`/`#272420`, líneas en `rgba(244,241,234,.18/.10)`,
naranja `#E05A2B` con el texto del primario en `#17150F` (4.9:1; el papel
claro sobre ese naranja daba 3.3), semánticos `#4BBF8A/#E0A84A/#E5706E`,
índigo `#8A8DEA`.

**Los acentos laterales dejaron de ser borde.** Ítem activo de la
navegación, banda de bloque de función, temporada en curso, tarjetas de
alerta y avisos: `box-shadow: inset 3px 0 0 <color>`. Misma lectura, una
caja menos, y el padding no se mueve. Es una de las dos sombras que
permite el spec; la otra es la del modal en claro (`--modal-shadow`, que en
oscuro es `none`). El grep de `box-shadow` ya no da cero a propósito.

**Íconos de fila y badges: fondo tenue, sin contorno.** `color-mix(in
srgb, currentColor 14%, transparent)`: el mismo tono semántico del ícono,
al 14%, en los dos modos sin un token por color. Los chips de estado
siguen en contorno de 1.5px (§4 de C18).

**Auditoría**: `grep -rn "2px solid" web/src --exclude-dir=public` devuelve
los dos tokens de nivel 1 (`--line-head`, `--line-hero`), los `outline` de
foco (accesibilidad, no borde) y `pages/entrada.css`, que es la entrada
pública en lenguaje afiche, no una pantalla de la app. Nada más cambió:
mismas pantallas, tipografía, radios y densidad; 56 tests verdes.

## C19 · Fases 0 y 1 — tokens del sistema B y los once componentes

**Contraste: el spec gana sobre los mockups, y lo medido gana sobre el
spec.** Medí cada token de texto contra las tres superficies donde vive
(papel, card, card2), no sólo contra la card:

- `--ink3` claro pasa de `#7A7465` a **`#736D5F`**. El del spec da 4,7:1
  sobre la card pero 4,1:1 sobre el papel y 4,4:1 sobre `--card2`, y ahí
  viven `.lbl` (encabezado de grupo, sobre papel) y `.dl__k` (sobre card2).
  El nuevo da 4,5 / 4,8 / 5,1.
- `--ink3` oscuro pasa de `#8E887A` a **`#918B7C`**: el del spec da 4,4:1
  sobre `--card2` oscuro.
- **`--ticket-text`** (token nuevo): el naranja como texto. En claro es
  `--ticket`; en oscuro `#EC6E4C` (5,5:1), porque `#C4401E` sobre `#211E1A`
  da 3,2:1. Los rellenos naranjas siguen siendo `--ticket` en los dos modos.

/dev/ui recalcula estos contrastes en vivo desde los tokens de cada modo.

**La excepción 1 de §3.1 es un token, no una regla por modo.**
`--card-edge` vale `none` en claro y `0 0 0 1px var(--hair)` en oscuro, y
`.card, .tile, .fn` lo leen. Mismo resultado que el CSS del spec, pero
funciona en los tres caminos al modo oscuro (elegido, del sistema, y un
`[data-theme]` anidado, que es lo que usa /dev/ui para mostrar los dos modos
lado a lado).

**Los tokens se declaran sobre `:root` y sobre `[data-theme]`.** En la app
sólo `<html>` lleva el atributo; el selector extra deja que un bloque
anidado cambie de modo. Los alias de C18 (`--paper2`, `--line-*`,
`--font-*`, `--hero-*`…) quedan en un bloque marcado LEGADO para que las
pantallas sin migrar sigan andando; la fase 8 lo borra entero.

**Nombres que ya existían, renombrados del lado viejo** (el caso `.dim` de
§11): `.card` del formulario de contraseña → `.authcard`; `.sheet` del
ActionPanel → `.asheet`; `.door__counter .st` → `.door__st`. Así `.card`,
`.sheet` y `.st` quedan libres para el sistema nuevo. `.verdict` también
existe y se resuelve en la fase 7, cuando se reemplaza la puerta.

**Clases muertas: 64, no 100.** El grep de §8.1 da por muertas las clases
que se arman con template literal (`chip--${tone}`, `sheet-act--${tone}`…).
`web/scripts/dead-css.mjs` (`npm run css:dead`) reconoce esos prefijos;
las 36 de diferencia están vivas y se van con su familia.

**El popup y la hoja van en z-index 80**, no en 50: la tab bar y la lateral
viven en 60 y quedarían encima del scrim.

**Hoja y drawer llevan cabecera propia** (`.sheet__h/__t/__s/__acts`,
`.drawer__x/__t/__s/__acts`), tomada de `acapelius-B-referencia.html`: el
§4.13 sólo define el contenedor.

**`useDialog`**: el foco atrapado, Esc, el bloqueo de scroll y la vuelta del
foco salieron del ActionPanel a un hook. Lo usan el ActionPanel, el popup,
la hoja y el drawer; no hay una segunda implementación.

**El segmented es un radiogroup de `<button>`**, no de `<b>` como el
mockup: tiene que poder operarse con teclado y anunciar cuál está elegido.

**El CSS del sistema nuevo va compacto, una regla por línea**, como lo trae
el spec. El de C18 queda en su formato hasta que se borre.

## C19 · Fase 2 — Equipo

**Tarjetas y popup; los formularios no cambian.** Coristas, dirección y
puerta, y temporadas anteriores van en `.tile`. El clic abre el popup
(corista: Debe / Vendió, cupo función por función, cobró, ya rindió, última
rendición, cortesías; dirección y puerta: último ingreso, escaneos). Sumar y
editar siguen siendo el ActionPanel de siempre: salieron a
`pages/UserForms.tsx` sin cambios. `UsersPage.tsx` baja de 1.061 a ~710
líneas; los ~350 de formularios se mudaron, no se borraron.

**Datos, todos derivados de endpoints que ya existían** (§10): el cupo por
función sale del tablero de cada función (`/functions/{id}/allocations`,
la misma query que usa el editor); la última rendición, de
`/settlements?season_id=` agrupado por corista; las cortesías, del resumen
de `/sales?seller_id=`. No hay tope de cortesías modelado: se muestran sólo
las usadas.

**Lo que hacía la lista vieja y ahora vive en el popup.** "Sacar de la
temporada" (antes sólo desde la selección múltiple) va en "Cuenta", con
doble toque para confirmar; reenviar la invitación y resetear la clave
siguen en "Datos y acceso". Reincorporar a alguien de otra temporada se hace
desde su tarjeta. Se van el buscador, los filtros y la selección múltiple:
el mockup no los tiene y en un equipo de una docena de personas la grilla
se lee entera.

**"Cambiar cupo" y "Repartir cupos" abren el mismo popup**: elegir la
función y, adentro, el `AllocationsEditor`. El editor conserva su piel de
C18 hasta la fase 3, que lo comparte con Temporadas.

**`.pgh` / `.pgt` / `PageHeader`**: el encabezado de página que el spec
nombra en §5 pero no está entre los once componentes. **`SubFigs`** suma
`unit` ("/ 255") y `tone: 'warn'` para las subcifras que piden atención.

**Copy**: el porcentaje y la fecha de la última rendición de la tarjeta van
en `.rs`, no en `.lbl` como en el mockup: son metadatos, y §4.1 deja las
mayúsculas sólo para etiquetas.

## C19 · Fase 3 — Temporadas

**Funciones y temporadas en tarjeta, con popup.** El detalle de una
temporada agrupa sus funciones en "Vienen" y "Ya pasaron" (`.fn`, la fecha
en Anton). El popup de función trae Vendidas / Recaudado, el cupo por
corista con su barra y la banda "Sin repartir · N" (sólo si la función no
pasó), y capacidad, precio, cortesías usadas y anuladas, las dos últimas
del resumen de `/sales?function_id=` (con `status=void` para las anuladas).
El índice de temporadas y su alta se conservan: cada temporada es una
tarjeta, la en curso en negro (`.fn--on`), y el popup lleva lo que antes
estaba en el ⋮ ("Usar esta temporada", "Crear otra a partir de esta").

**Lo que estaba en el ⋮ de cada función** (duplicar, ver asistencia,
cancelar) pasa a un grupo "Más" dentro del popup. Cancelar con ventas
aparece apagado y dice por qué. El formulario de función (crear, editar,
duplicar) y la confirmación de cancelar no cambian.

**Agotada** (§4.9): la fecha grande dice AGOTADA y la fecha pasa a la
etiqueta ("Sábado 12 dic · en 3 días"), para no perderla.

**"Cambiar temporada" usa el `Menu` existente** con un disparador nuevo,
`trigger="btn"`, que toma la forma de `.btn`. Nunca un `<select>`.

**`AllocationsEditor` pasa al sistema B** (lo comparten Equipo, Temporadas y
Dirección): una barra de cuánto se repartió, el estado ("Sin repartir · N",
"Te pasaste por N") con `.st`, una fila por corista con el stepper, y el
botón de guardar. Misma lógica, mismas invalidaciones. El stepper pierde el
borde: fondo `--sunk` y radio `--rc`, como el segmented. "Repartir cupos"
es un componente compartido (`components/RepartirModal.tsx`).

**`.modal__b > *` y `.drawer > *` no se achican.** `.dl` y `.mini` llevan
`overflow: hidden`, y adentro de una columna flex que scrollea eso los
dejaba cortados en lugar de hacer scroll. Se veía en los popups largos.

**`Row warn`** (banda `--warn-soft`) y **`SubFigs tone="ok"`** ("Si se vende
todo") se suman a los componentes; los pide el mockup.

## C19 · Fase 4 — Ventas

**Una función por vez.** Arriba, la tira de funciones (`.fn`, la elegida en
negro, AGOTADA en lugar de "80 / 80"); abajo, en la grilla asimétrica, las
ventas de esa función y "Quién vendió". La función elegida vive en la URL
(`?fn=`), así que los links de Temporadas y Dirección siguen cayendo en la
función correcta. Sin `?fn=`, se abre la próxima (o la última, si ya
pasaron todas).

**La lista muestra 5 filas y "Ver todas"**; con todas a la vista, "Cargar
más" trae la página siguiente. Las filas son de dos líneas: comprador y
"corista · N entradas". El resto (mail, cobros, ingreso, link) va al
detalle. En celular el monto pasa a la segunda línea (`row--2`, como el
mockup).

**Buscar es por toda la temporada**, no sólo la función elegida: quien
busca a un comprador no siempre sabe a qué función fue. Con búsqueda, la
fila suma el día de la función.

**"Quién vendió"** sale del tablero de cupos de la función (vendidas sobre
asignadas por corista), ordenado por vendidas. Tocar una corista filtra la
lista por ella; reemplaza al menú "Todas las vendedoras". El pie "Sin
repartir · N" abre el reparto de esa función (sólo si no pasó).

**El detalle de una venta es un drawer en escritorio y una hoja en
celular**, no el popup: se trabaja la lista de corrido (§4.10). Conserva
todos los flujos del sheet anterior: cobrar en efectivo o transferencia,
cobrar una parte, ver y quitar cobros, volver a pendiente, copiar el link,
reenviar el QR, ver la entrada y anular (con doble toque).

**Lo que se fue, a confirmar con Eli:** la selección múltiple (cobrar,
reenviar y exportar en lote), el orden por columnas y las acciones rápidas
por fila (Cobrar, Reenviar, Copiar link, el ⋮). El mockup no las tiene y la
fila de dos líneas no tiene dónde ponerlas. Cada una sigue existiendo de a
una venta en el detalle; "Exportar" queda en el encabezado (escritorio,
dirección) y baja el CSV de lo que se está mirando.

**Columnas de la fila: monto 96px, estado 108px** (no 88): "Pagó (transf.)"
y "Debe $ 16.000" no entran en 88 a 11,5px. El orden es el del mockup:
monto, estado, chevron.

**Filtro "Anuladas"** en el segmented (`status=void`, que el backend ya
aceptaba).

## C19 · Fase 5 — Asistencia

**Talón en vivo, faltantes a la derecha, registro abajo.** El talón tiene
el contador (`aria-live`), "Entrando ahora · N / min" (los últimos 5
minutos, sólo durante la función), el ritmo y el pie con pico, faltan y
cortesías. Todo se deriva en el cliente de los check-ins que ya trae
`/reports/attendance` (§10): el ritmo con `lib/rhythm.ts`, que tiene su
test. La ventana del ritmo es una hora antes y una después del horario de
la función; quien entró antes o después cuenta en el tramo del borde.

**"En vivo" sólo dentro de esa ventana.** Fuera de ella el encabezado dice
"Fuera de horario" y el ritmo no tiene tramo "ahora". La pantalla se
refresca cada 15 segundos igual, como antes.

**"Marcar" pasa por la puerta.** El ingreso manual tiene su flujo (snapshot
en IndexedDB, cola idempotente, §11: no se toca) y no se duplica en
Asistencia. "Marcar" lleva a `/puerta/:id?buscar=<nombre>`, y la puerta
arranca la búsqueda con ese nombre: en escritorio queda listo para Enter;
en el celular se abre la hoja de búsqueda. Es el único cambio en
`DoorModePage` en esta fase.

**El registro agrupa:** las entradas de una compra que entraron en el
mismo minuto con la misma persona en la puerta son un renglón ("2
entradas"). Tocarlo abre el detalle entrada por entrada (quién, a qué hora,
escaneo o manual), que antes era el panel de la derecha.

**El botón "Marcar" no es `.btn--go`**: hay uno por faltante y §4.7 permite
un solo `.btn--go` por pantalla. El mockup lo pinta naranja; manda el spec.

**Sin "Exportar"** (el mockup lo tiene): no hay endpoint de exportación de
asistencia y §10 dice omitir lo que no existe.

## C19 · Fase 6 — Inicio, Dirección y Rendiciones

**Una cifra grande por pantalla, y cada una distinta.** Inicio de
dirección: "Falta cobrar" (lo que deben los compradores) con Recaudado,
Vendidas e Ingresaron; Inicio de la corista: "Tenés que rendir" con
Cobraste, Ya rendiste y Te quedan para vender. Rendiciones: "Sin rendir".
Dirección queda como pantalla aparte (§5.6 pide evaluarlo) pero no repite
Inicio: su cifra es "Vendido en la temporada" con dónde está esa plata (en
tu poder, sin rendir, sin cobrar), y suma "Quién todavía debe", cómo rindió
cada función (con la comparación completa en el popup) y lo que hay que
mirar. La próxima función y "falta cobrar" son de Inicio.

**La plata de Inicio sale de `/reports/direccion`**, la misma que usa
Dirección: el endpoint de la home no la trae y §10 dice derivar antes que
agregar backend.

**§7.2 no aplica: la tarjeta "Administración" no existe en este repo**, ni
en Dirección ni en ningún otro lado. El spec parece escrito contra otra
versión. Nada que borrar.

**Rendiciones es una sola pantalla con drawer.** `/panel/rendiciones/:id`
abre la lista con el detalle de esa corista al costado (o desde abajo en el
celular), así los links de Equipo, Inicio y los mails siguen funcionando.
Cerrar vuelve a `/panel/rendiciones`. Se va el master-detail de dos
columnas y el panel "Sin selección": su ranking es la lista misma, ordenada
por deuda, y sus dos acciones ("Recordar a las N", con confirmación, y
"Exportar") pasan al pie de "Con deuda". El historial pasa a grupos por día
con el filtro de corista en un `Menu`.

**Registrar una rendición es un popup** (se abre sobre el drawer o desde
Inicio): mismo monto precargado con la deuda, "Todo / Otra cifra" y el
método en segmented, la nota, y la línea "queda al día / le van a quedar".

**Diálogos apilados.** `useDialog` lleva una pila: con el registro abierto
sobre el drawer, Esc cierra sólo el de arriba. Y corrige un bug que venía
del ActionPanel: con StrictMode (desarrollo), el montar-desmontar-montar
devolvía el foco detrás del diálogo recién abierto. Ahora el foco vuelve
sólo si el diálogo de verdad se cerró.

**El drawer tiene cuerpo con scroll y acciones fijas abajo**: con una
deuda de muchas ventas, "Registrar rendición" quedaba al final del scroll.

**Lo que salió de Inicio:** "La temporada" / "Tu cupo por función" (la
lista lateral de funciones con barras). No está en el mockup; las funciones
viven en Ventas y en Temporadas.

## C19 · Fase 7 — Puerta, celular y Mi plata

**§7.1 — Mi plata.** Pestaña propia de la corista (`/mi-plata`, fuera de
lo de dirección): cifra "Tenés que rendir", cobraste / ya rendiste, "De
dónde sale" y "Ya rendiste". Todo de endpoints que la corista ya puede leer
y que el backend acota a lo suyo: `/home` (`my_settlement`), `/sales?mine=1`
(las ventas con algo cobrado: la misma regla que `SellerDebtSources`) y
`/settlements`. El detalle de rendición de dirección
(`/settlements/{id}/detail`) sigue siendo sólo de admin. La cifra dice
"Tenés que rendir" y no "Le tenés que dar a Eli": la app no conoce el
nombre de quien dirige.

**Quién entra a cada ruta, en un solo lugar.** `puedeEntrar(rol, ruta)` en
`components/nav.ts`; las rutas lo usan con `<Acceso>` (reemplaza a
`RequireAdmin` y `RequireSeller`) y los tests también. El test de §7.1
recorre todos los ítems de navegación de cada rol y verifica que ninguno
lleve a una pantalla que rebota: es el bug de "Mi rendición", como regla.

**Navegación (§6).** La lateral va sobre el papel, sin borde; el ítem
activo es una card; el contador va en mono naranja; el segundo nivel se
llama "Administración" con `.lbl`. La barra del celular, blanca, con la
pestaña activa en naranja. El selector de temporada y el de tema usan los
controles nuevos (`Menu trigger="btn"`, segmented).

**Puerta.** Celular: talón compacto con el contador (`aria-live`), visor,
y dos botones de 52px ("Buscar por nombre" / "Escanear", el único
naranja). Escritorio: el talón y la mesa de búsqueda a la izquierda,
"Últimos ingresos" y "Quién está en la puerta" (derivado de los check-ins)
a la derecha. Veredictos a pantalla completa, radio 0, con colores propios
(`--verdict-ok/--verdict-bad`) que no cambian en oscuro. Sin conexión: el
estado en el encabezado y la banda `--warn-soft` "Seguí escaneando", con
cuántos ingresos esperan para subir. **La lógica no se tocó**: cámara,
snapshot en IndexedDB, cola idempotente, intentos y wake lock son los
mismos; cambió sólo el marcado. Probado marcando ingresos reales en el demo
local.

**El modo nocturno es el modo oscuro de los tokens**, aplicado sólo al
contenedor de la puerta (`data-theme`), y sólo en el celular: en la mesa de
escritorio manda el modo de la app. Se van todas las reglas `.night`.

**"Dejarla pasar igual" no está** (el spec lo pone en el veredicto de "ya
usada"): ni el store ni el backend lo soportan, y sería una feature nueva.

**Un solo "Escanear" en pantalla**: el visor apagado ya no lleva su propio
botón, sólo explica cómo prenderlo.

**Nueva venta (celular)** sigue el mockup: función, comprador, cantidad con
el total en vivo y el botón ancho abajo. Los campos y el `Menu` de función
conservan la piel de C18 hasta la fase 8, que barre los formularios.

## C19 · Fase 8 — Barrido final

**Números.** `styles.css`: 7.256 → **612 líneas**. Clases definidas: 555 →
**184** contando elementos y modificadores BEM (68 bloques). Clases muertas:
0 (`npm run css:dead`). Tests: 56 → 67, todos verdes. El objetivo del spec
eran ~2.000 líneas: el sistema nuevo va compacto, una regla por línea, como
lo trae el propio spec.

**Se fue C18 entero.** El bloque de alias de tokens (`--paper2`, `--line-*`,
`--font-*`, `--hero-*`, `--night-*`…): nada lo lee. `ActionPanel`,
`StatusChip` y `controls.tsx` (el `Stepper`, lo único vivo, pasa a
`ui/Stepper.tsx`). Los triggers `pill` y `kebab` de `Menu`. Las clases que
el script daba por vivas sólo porque su nombre aparecía como palabra en el
código (`panel`, `hero`, `list`, `find`, `dot`…) se borraron a mano.

**Todos los diálogos son el popup del sistema.** Sumar y editar persona,
crear/editar/duplicar función, cancelar función, nueva temporada (con su
paso de equipo) y nueva venta en escritorio. Mismos campos, mismas
validaciones, mismas mutaciones e invalidaciones. Las acciones que eran
filas del ActionPanel (reenviar invitación, resetear clave, desactivar)
son filas del popup.

**Formularios.** `.field__input` es una superficie hundida sin borde, como
el buscador, a 16px: con menos, iOS hace zoom al enfocar (lo mismo para
`.search` en el celular). Los rótulos de campo son `.lbl`. `.alert` (error)
y `.banner` (aviso, `--warn-soft`) reemplazan a los avisos con borde;
`.note` es el texto secundario de párrafo, el que sí puede cortarse en
líneas (`.rs` es de una sola línea, para las filas).

**Los títulos no traen estilo propio.** La regla global `h1, h2, h3` de
C18 los hacía Anton en mayúsculas; ahora es un reset y el estilo lo pone
la clase. La entrada pública define los suyos en `entrada.css`.

**Bug arreglado:** el aviso flotante de Equipo se cerraba con
`onAnimationEnd`, y con prefers-reduced-motion la animación no corre: el
aviso no se iba nunca. Ahora lo cierra un temporizador.

**Auditoría.** Mayúsculas: sólo `.lbl`, el sello del veredicto (§4.14) y
la barra de la demo (el lenguaje de la landing, C17 §C). Bordes: sólo el
divisor `--hair` (pies de card, de tarjeta y de popup, el pie del talón) y
la regla negra del grupo (§4.3). Los tamaños de letra que no son token son
los que el CSS del spec escribe a mano (12,5px en fila y botón, 24px del
talón, 25px de la fecha, 26px del popup…).

**Pendiente, fuera de C19:** `docs/DESIGN_SYSTEM.md` y `docs/ui-inventory.md`
describen C18; la referencia vigente es `docs/C19_SPEC.md` más este archivo.

## C20 · Backstage

Pasada de presentación sobre `web/src` (2026-11-04). Nace de una revisión de
referencias minimalistas: el problema no era la paleta sino el peso (menú
siempre abierto, veinte cifras antes de la lista de Ventas, dos columnas con
el mismo peso, tres voces tipográficas). Se eligió la dirección "Backstage"
entre seis; los mockups canónicos quedan en `design/acapelius-C20-backstage.html`
(las cuatro pantallas de escritorio), `design/acapelius-C20-direcciones.html`
(las alternativas descartadas) y `design/acapelius-C20-referencias.html`.

- **Sin cajas.** `.card` dejó de pintar fondo: los grupos se delimitan con las
  reglas de sus filas (`.row` lleva `border-top: --hair`, al ras del título) y
  su pie. `--card` sigue existiendo pero igual al papel; las superficies que
  flotan (popup, hoja, drawer, menú) usan el token nuevo `--floor`.
- **Radio 0 en todo** (`--r`, `--rc`). Botones cuadrados con borde `--hair`;
  el único relleno es el naranja (`.btn--go`, texto `--on-ticket`). La hoja del
  celular conserva 12px arriba por gesto, no por estilo.
- **Oscuro como lenguaje, claro como opción.** Se mantienen los dos modos y el
  switch. La paleta oscura es la del mockup (#141311, naranja #EC6E4C también
  como relleno, texto oscuro sobre él). La clara dejó de ser el blanco tibio
  de C19 ("muy blanco todo"): papel arena #E8E3D7, divisores al 14% de tinta,
  y las superficies que flotan (`--floor` #F3EFE6) más claras que el fondo,
  para que tenga la misma profundidad que el oscuro. El naranja como texto va
  un paso más oscuro (#AD3518) porque el de relleno da 4,0:1 sobre arena.
- **`.rule`**: la fila de columnas separadas por hairlines (`ui/Rule.tsx`).
  Reemplaza a las cinco tarjetas de función en Ventas (la elegida va grande y
  naranja, con lo recaudado y el cupo sin repartir), al talón + cifras de
  Inicio y a la cifra + subfigs de Dirección. En el celular se apila de a dos.
- **Menú lateral de texto, colapsable a riel.** `SideNav` ya no muestra íconos
  abierto; colapsado (60px) muestra sólo íconos, los avisos como punto y el
  activo en naranja. Estado en `<html data-nav>` (`lib/sidenav.ts`), guardado
  por dispositivo, ⌘B / Ctrl+B o el botón junto a la marca. El switch de tema
  tiene una variante compacta de un botón para el riel.
- **La sala en Inicio (`ui/Sala.tsx`, `lib/sala.ts`).** Sólo para dirección. Cada
  entrada es una butaca de un teatro en filas curvas, con cuatro estados:
  entraron, vendidas sin entrar, repartidas sin vender y sin asignar. Se mira la
  temporada o una función; la sala se llena al aparecer y pasar por un dato de
  la leyenda prende sus butacas. Reemplaza a la cifra "Vendidas" de la regla.
- **Equipo: primero lo urgente, con recibo.** Las coristas que deben van en
  tarjetas con las cuentas como un talón (`receipt` en `Tile`): vendió, cobró,
  rindió y debe en Anton, ordenadas por deuda. Las demás van en una línea por
  grupo: al día, nunca entraron y dejaron el coro. El mail se fue de la tarjeta
  y queda en el detalle. Inicio usa el mismo recibo.
- **Movimiento.** La página entra suave (sólo opacidad en el celular: un
  transform rompería el fixed de la puerta), el título dibuja una raya naranja,
  la regla entra escalonada, las barras crecen, los popups emergen. Las filas se
  corren y su chevron se enciende al pasar; las tarjetas sólo muestran la sombra
  dura al pasar el mouse. Todo se apaga con prefers-reduced-motion.
- **Inicio, opción D.** La corista que debe rendir es una entidad: va en
  tarjeta (dos por fila) con su recibo y el botón "Registrar" que abre la hoja ahí mismo. Las otras alertas
  (cupo sin repartir, gente que nunca entró) siguen como filas debajo. Las
  últimas ventas son filas con monto y estado. Antes las dos listas usaban la
  misma fila y no se distinguían (`design/acapelius-C20-inicio-listas.html`).
- **Ventas a una columna.** `QuienVendio` se fue: filtrar por corista es el menú
  "Corista" de la barra (las que tienen cupo en la función, con "vendió N de
  M"); "repartir N" vive en la columna de la función elegida; el ranking por
  corista queda en Equipo, que ya lo tenía.
- **Sombra dura en lo que se toca.** De Fluxara (fluxara.com.ar): borde de
  1,5px en tinta y sombra sólida desplazada en diagonal, sin desenfoque
  (`--hard-edge`, `--hard-s`). Va en `.btn` (4px, se levanta al pasar y se
  hunde al apretar), `.search` (4px; naranja con foco) y el aviso flotante
  (4px en naranja). En tarjetas chicas el botón baja a 2px y borde de 1px. Lo
  que ya flota (popup, drawer, hoja, menú) NO la lleva en su contorno: en
  pantalla el borde crema con sombra de 10px se veía raro, así que esas
  superficies usan hairline con sombra difusa. Los botones de adentro sí
  conservan su sombra dura de 4px.
  Tampoco va en filas, tarjetas, regla de cifras ni menú lateral. Se partió de
  la intensidad 1 de `design/acapelius-C20-sombra-dura.html`.
- **Pestañas en lugar de segmented**: `.seg` es texto con raya naranja debajo.
- **Tarjetas de entidad: cada una es una pieza.** `.tile`/`.fn` llevan borde
  propio en `--hair`, sin fondo, con aire (`--s2`) entre ellas; al pasar el
  mouse el borde se oscurece. Las iniciales van en un cuadrado negro en Anton
  (`.mono-sq`): el ancla que distingue a una corista de la de al lado. Se
  probó y descartó una piel "afiche con tinte" (etiqueta naranja, nombre en
  Anton, inicial como marca de agua en un color por persona): en pantalla
  pesaba demasiado; queda en `design/acapelius-C20-tarjetas.html` (opción 5+4).
  Antes se probaron y descartaron dos grillas: fondo `--hair` en el
  contenedor con `gap: 1px` (en claro se veía gris detrás de las tarjetas
  atenuadas y rellenaba los huecos) y reglas compartidas sin aire (se leía
  como una sola tabla). Dirección muestra las funciones como `FnTile`
  (entidades, se comparan de un vistazo), no como filas.
- Título de página 40px y cifra 44px sólo en escritorio (`--t-page`,
  `--t-figure` dentro del media query); el celular no cambia de escala.
- `tiles--4` existía implícito en Dirección; ahora tiene regla propia.

- **El detalle de una rendición pasa de drawer a popup central** (pedido tras
  verlo en pantalla; reemplaza lo de "pantalla con drawer" de arriba sólo en
  la forma: `/panel/rendiciones/:id` sigue abriendo lo mismo). En celular sigue
  siendo hoja. Registrar reemplaza al detalle en vez de abrirse encima; al
  terminar o cancelar se vuelve al detalle. El
  detalle de una venta y el de un ingreso hicieron el mismo cambio: ninguna
  pantalla usa ya el drawer (queda sólo en el catálogo `/dev/ui`).

- **El historial de la corista es una línea de tiempo** (opción A de
  `design/acapelius-C20-historial.html`): cuadrado verde si rindió, naranja
  hueco si se le recordó, gris si es un cobro o un recordatorio que no salió.
  Se sacó la hora: no sirve para mirar una deuda.

- **Cobrar una venta no cierra el popup.** Antes "Pagó en efectivo" era una fila
  con flecha que cerraba sin avisar: parecía que no pasaba nada. Ahora arriba va
  "Falta cobrar", dos botones de verdad y la confirmación en palabras; el cobro
  queda en la lista con "Quitar". Cobrar todo usa el mismo alta de cobro que una
  parte, y la venta se actualiza sin salir.
- **Las funciones de Dirección son un carrusel de afiches** (opción A de
  `design/acapelius-C20-carrusel.html`), sin popup de comparación: una tarjeta por
  función, con un sello si se destaca ("Más recaudó", "Más asistencia",
  "Asistencia baja") y la temporada al final en negro. Se probó antes una tabla
  con barras y no gustó.
- **Una venta tocada en Inicio abre su popup en Ventas.** Va por el estado de la
  navegación, para no poner el nombre del comprador en la URL.

- **Una función que ya pasó no acepta cambios de cupo.** El server responde 409 y
  el popup de repartir la muestra de solo lectura. Se usa el mismo margen de tres
  horas que Dirección y Temporadas. El popup se titula con el nombre de la función.

- **Sale "Registrar una igual" de las coristas al día.** Dejaba saldos a favor que
  no se ven (el popup muestra $ 0) y no servía para corregir: una rendición no se
  puede anular ni editar.

- **Una temporada sin uso se puede renombrar o eliminar.** "Sin uso" es sin cupos,
  ventas (también anuladas), rendiciones ni recordatorios; el server lo revisa y
  responde 409 si no. Eliminar se lleva sus funciones y su equipo. La temporada en
  curso no se elimina.

- **Editar y eliminar están en la vista de la temporada, sin modo edición.** Si es
  un borrador, el nombre se edita en el mismo título y hay un botón "Eliminar
  temporada" (no en la que está en curso). Cada función muestra los botones Editar y Eliminar
  en su tarjeta, sólo si se pueden hacer: con ingresos no se edita, con ventas no se
  elimina; el popup de la función explica por qué.

- **Asignaciones es una pestaña de la temporada**, junto a Funciones
  (`/temporadas/:id?vista=asignaciones`): elegís la función a la izquierda y repartís a la
  derecha, con el mismo tablero del popup y guardado explícito. Abre en la próxima función con
  entradas sin repartir. Cambiar de función con cambios sin guardar pregunta antes; pasar a la
  pestaña Funciones no los pierde. El popup sigue para repartir desde Equipo, Ventas, Temporadas
  y Dirección.

- **"Repartir por igual" está en el tablero de reparto**, así que aparece en la pestaña y en
  el popup. Reparte todo el cupo entre las coristas de la función, pisando lo que hubiera: nadie
  baja de lo que ya vendió y lo que sobra va de a una a las primeras de la lista. No guarda solo:
  queda como cambio sin guardar, con Deshacer.

- **La temporada en curso pasa de negro a un tinte verde con una franja que dice "En curso".**
  Sobre negro no se veía la sombra dura del hover, y el color solo no explicaba por qué esa
  tarjeta era distinta. Todas las temporadas llevan la franja con su estado: En curso en verde,
  Preparándose en ámbar y Cerrada en gris.

- **Equipo muestra las fichas del equipo, no sus deudas.** Una ficha por persona, por orden
  alfabético: mail, cupo y ventas, si entró a la app y cuántas temporadas lleva. Las cuentas y el
  recordatorio viven en Rendiciones; el popup de la persona dice si debe y lleva ahí. Reemplaza
  a los recibos de "Te deben rendir" que estaban en Equipo.

Pendiente fuera de C20: Rendiciones, Asistencia, Equipo, Temporadas y el modo
puerta reciben el sistema por tokens y primitivos, pero no se les revisó la
composición pantalla por pantalla.

## C21 · La función es una entrada, y la app del celular

De cuatro direcciones mockeadas para el celular (`design/acapelius-C20-app-opciones.html`)
se eligió "Entrada", y se pidió llevarla también a la web. Una función deja de ser
una columna de cifras o una tarjeta y pasa a ser un boleto: cuerpo con el nombre,
línea troquelada y talón con los números (`ui/Entrada.tsx`). La naranja es la que
importa ahora: la próxima o la elegida.

El talón va abajo o al costado según el ancho de la propia entrada (container
query), no el de la pantalla: la misma pieza sirve en una tarjeta angosta y en
una tira ancha. Los huecos del troquel se pintan con `--hueco`, el color de lo que
hay detrás.

Las temporadas siguen en `FnTile` con su franja de estado: la entrada es de la
función, y una temporada no se compra. La regla de cifras queda sólo para plata.

Inicio ordena lo que viene primero y lo que pasó después, de la última para atrás:
así la próxima es siempre la primera que se ve, sin abrir la pantalla corrida.

En la puerta el veredicto conserva el panel de color a pantalla completa, porque se
lee de lejos, y adentro cae el sello sobre una entrada. Va siempre en papel claro,
también en modo nocturno, para que el sello se lea igual.

Otros cambios del celular: una sola sombra dura por pantalla (la de la acción
principal); "Nueva venta" sale de Inicio y queda en Ventas; sin la palabra ACAPELIUS
cuando está el selector de temporada, que así no se corta. Para dirección, la cuarta
pestaña es **Gestión** (`/gestion`), que reúne Resumen, Rendiciones, Asignaciones,
Asistencia, Temporadas y Equipo: varias no tenían entrada desde el celular. En
Rendiciones se saca el estado de la fila, repetido con el grupo y la unidad, para
que no se corten los nombres. Equipo en el celular va en filas; las fichas quedan
para el escritorio.

La barra del celular lleva escanear en un botón redondo al medio, como el QR de una
billetera. Es la única pieza redonda de la barra: tiene que encontrarse sin mirar. Con
función hoy abre directo la puerta; sin función, la pantalla de Puerta explica qué hay.
Para quedar centrado con dos de cada lado, dirección suma Rendiciones como pestaña; una
corista tiene una pantalla menos y queda Mi plata sola a la derecha.

## Sumar entradas a una venta que ya existe

Cuando alguien que ya compró avisa que viene con otra persona, se le suman
entradas a la misma venta (`POST /api/sales/{id}/tickets`) en vez de hacerle una
nueva. Así sigue con un solo link, un solo mail y una sola cuenta de lo que debe;
dos ventas a su nombre eran dos links, dos WhatsApp y dos filas en la puerta.

- Las nuevas van al **precio de hoy**; las que ya tenía quedan como se vendieron.
  Lo cobrado no se toca: si estaba paga, pasa a deber lo de las nuevas, y la
  ficha muestra el cobro arriba como al vender.
- Mismos controles que una venta: cupo de la función (dirección puede sumar
  sobre cupo) y, para la corista, su cupo personal. La corista suma sólo a sus
  ventas; dirección, a cualquiera y sin cupo personal. Las sumadas por dirección
  a la venta de una corista cuentan como vendidas por ella (la venta es suya).
- Las QR de antes no cambian y el link de siempre muestra todas. Sale un mail
  nuevo con todas juntas que arranca con "Te sumamos N entradas"; el WhatsApp de
  la ficha dice lo mismo. El mail y el mensaje viejos quedan como estaban.
- No a una venta anulada ni a una función que ya pasó.
- Nueva venta avisa si el nombre o el mail ya compró para esa función y ofrece
  "Sumarle a esa venta" o "Es otra persona".

## Ventas: toda la temporada junta

La regla de funciones de Ventas suma una última entrada, "Toda la temporada"
(`?fn=todas`): la lista trae las ventas de todas las funciones, cada fila con la
fecha de su función, como al buscar. La que se abre por defecto sigue siendo la
próxima función. Con toda la temporada, el filtro "Corista" ofrece a quienes
vendieron en la temporada (no hay un cupo que mirar), y "repartir" no aparece
porque es de una función.

## Entradas con 50% de descuento

Sólo dirección crea entradas con 50%. Se las da a una corista puntual para una
función, desde el reparto de cupos ("+ Darle entradas con 50%"), y ella las usa
al vender: por ejemplo, una madre compra dos, la suya entera y la del hijo con
50%. Dirección también las vende en sus propias ventas, sin que nadie se las dé.

- Van **aparte del cupo** de la corista (10 entradas + 1 con 50%), pero ocupan
  un lugar en la función: cuentan en lo repartido y en la capacidad.
- Cada tipo gasta lo suyo: lo común del cupo y las con 50% de las que le dio
  dirección. Como un cupo, no se pueden bajar por debajo de las que ya usó.
- 50% fijo, redondeado para abajo si el precio tiene centavos impares. La
  venta guarda el monto ya calculado y cuántas van con 50%; cada entrada sabe
  si es con 50%. Una cortesía no lleva descuento.
- La de 50% es la última de la venta. Se marca en el mail ("Entrada 2 de 2 · con
  50%" y el desglose), en el link de las entradas, en la ficha y en la puerta,
  para que quien controla sepa cuál es la del descuento.
- "Sumar entradas" también acepta con 50%, con las mismas reglas.

## Lo vendido por fuera del reparto ocupa lugar

Lo que vende dirección (y las cortesías) no sale de ningún cupo pero ocupa
butaca. Antes el reparto solo se comparaba con la sala: se podía repartir la
sala entera con ventas de dirección encima, y la corista después tenía cupo
pero no lugar ("no queda cupo"). Ahora la cuenta es una sola, `lugares
tomados` = vendido por fuera + el reparto (cada cupo sin bajar de lo que ya
vendió). La función SQL `lugares_tomados` la usan las pantallas, y
`FunctionSeats` la devuelve desglosada para validar.

- Repartir de más: el tablero avisa "Llegaste al límite de la sala" y ofrece
  ampliar el cupo de la función (dirección decide si entra más gente). Si la
  función ya estaba pasada, se aceptan cambios que no la empeoren, para poder
  ir bajando.
- Dirección no vende un lugar que ya es de una corista: le salta que el resto
  está repartido, y puede venderla sobre cupo o ampliar.
- Una venta contra el propio cupo no cambia lo tomado, así que a las coristas
  esto no les agrega ningún control.

## Anular una entrada suelta y devolver su parte

Alguien de una venta no viene. Dirección (sólo dirección, como anular una
venta) anula una entrada desde la ficha: la última de ese tipo que todavía no
entró. La venta queda con una menos y su monto baja en lo que valía esa
entrada, calculado del monto congelado y no del precio de hoy. Su QR deja de
servir en la puerta y el lugar vuelve al cupo de quien la vendió. La última
entrada no se anula sola: para eso está anular la venta.

Si la venta ya estaba paga, queda plata para devolver. La devolución se
registra en la ficha (efectivo o transferencia) como un cobro negativo: lo
cobrado baja solo, la venta sigue paga y la rendición de la corista cuenta lo
que de verdad le quedó. No se puede quitar el cobro original dejando la
devolución.
