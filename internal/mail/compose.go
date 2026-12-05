package mail

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

// Paleta de marca de Acapelius (ver Logos Final / paleta de color).
const (
	brandBordo = "#4E1200"
	brandCream = "#F8ECDE"
	brandInk   = "#1D1D1B"
)

// TicketEmailData es todo lo que necesita el email de la entrada.
type TicketEmailData struct {
	BuyerName    string
	BuyerEmail   string
	FunctionName string // opcional
	Venue        string
	StartsAt     time.Time
	Quantity     int
	IsComp       bool
	PublicURL    string   // BASE_URL/e/{sale_code}
	TicketCodes  []string // para los nombres de adjuntos y las imagenes
	// TicketDiscounted, a la par de TicketCodes: que entradas son con 50%.
	TicketDiscounted []bool
	BaseURL          string

	// Detalle de la compra: el comprador lo tiene a mano y, si algo esta mal
	// cargado, sabe exactamente que pedir que corrijan.
	SaleCode      string // el codigo publico; el mail muestra solo el final
	PriceCents    int64  // precio de la funcion, para "2 × $12.000"
	AmountCents   int64
	PaidCents     int64
	PaymentMethod string // cash | transfer | ""
	SellerName    string
	BuyerPhone    string

	// Donde queda el teatro (opcionales): la direccion y el link a Google
	// Maps para el "Como llegar".
	Address string
	MapsURL string

	// PreviousStartsAt, si viene, es que direccion paso la venta a otra
	// funcion: el mail arranca avisando el cambio. Los QR son los mismos.
	PreviousStartsAt *time.Time

	// Added, si es mayor a cero, es que se le sumaron entradas a una compra
	// que ya tenia: el mail arranca avisando y trae todas juntas. Las que ya
	// tenia siguen siendo las mismas.
	Added int
}

// discountedCount: cuantas de las entradas del mail son con 50%.
func (data TicketEmailData) discountedCount() int {
	n := 0
	for _, d := range data.TicketDiscounted {
		if d {
			n++
		}
	}
	return n
}

// ShortSaleCode es la referencia corta de la compra que ve el comprador: los
// ultimos 8 caracteres del codigo (la parte aleatoria del ULID). Es la misma
// que usa el link corto /k/{short}.
func ShortSaleCode(code string) string {
	if len(code) <= 8 {
		return strings.ToUpper(code)
	}
	return strings.ToUpper(code[len(code)-8:])
}

func metodoDePago(m string) string {
	switch m {
	case "cash":
		return "efectivo"
	case "transfer":
		return "transferencia"
	}
	return ""
}

var monthNames = [...]string{
	"enero", "febrero", "marzo", "abril", "mayo", "junio",
	"julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre",
}

var dayNames = [...]string{
	"domingo", "lunes", "martes", "miercoles", "jueves", "viernes", "sabado",
}

// formatStartsAt formatea en castellano sin depender del locale del sistema:
// "viernes 5 de diciembre, 21:00 hs".
func formatStartsAt(t time.Time) string {
	local := t.Local()
	return fmt.Sprintf("%s %d de %s, %02d:%02d hs",
		dayNames[local.Weekday()], local.Day(), monthNames[local.Month()-1],
		local.Hour(), local.Minute())
}

// ComposeTicketEmail arma el mensaje de la entrada (spec §7) con la identidad
// de Acapelius: cabecera bordó con el logo, tarjetas crema, una tarjeta por
// entrada con su QR y su link individual (para reenviarle a cada persona la
// suya), y el boton a la pagina publica como respaldo universal. Los QR van
// como imagen hosteada + adjuntos PNG.
func ComposeTicketEmail(data TicketEmailData, qrPNG func(code string) ([]byte, error)) (Message, error) {
	eventName := "Acapelius"
	if data.FunctionName != "" {
		eventName = data.FunctionName
	}

	plural := "entrada"
	subjectLead := "Tu entrada"
	conDescuento := ""
	if d := data.discountedCount(); d > 0 && !data.IsComp {
		conDescuento = fmt.Sprintf(" (%d con 50%%)", d)
	}
	if data.Quantity > 1 {
		plural = "entradas"
		subjectLead = fmt.Sprintf("Tus %d entradas", data.Quantity)
	}
	subject := fmt.Sprintf("%s para %s — %s", subjectLead, eventName, formatStartsAt(data.StartsAt))
	if data.PreviousStartsAt != nil {
		subject = "Cambio de fecha: " + strings.ToLower(subjectLead[:1]) + subjectLead[1:] +
			fmt.Sprintf(" para %s — %s", eventName, formatStartsAt(data.StartsAt))
	}
	sumadas := ""
	if data.Added > 0 {
		sumadas = fmt.Sprintf("Te sumamos %d %s", data.Added, map[bool]string{true: "entrada", false: "entradas"}[data.Added == 1])
		subject = sumadas + ": " + strings.ToLower(subjectLead[:1]) + subjectLead[1:] +
			fmt.Sprintf(" para %s — %s", eventName, formatStartsAt(data.StartsAt))
	}

	// --- Version texto plano -------------------------------------------------
	var textB strings.Builder
	fmt.Fprintf(&textB, "Hola %s:\n\n", data.BuyerName)
	if data.PreviousStartsAt != nil {
		fmt.Fprintf(&textB, "Cambiamos la fecha de tu entrada. Antes era el %s; ahora es el %s.\n",
			formatStartsAt(*data.PreviousStartsAt), formatStartsAt(data.StartsAt))
		fmt.Fprintf(&textB, "Tus QR siguen siendo los mismos: no hace falta que hagas nada.\n\n")
	}
	if sumadas != "" {
		fmt.Fprintf(&textB, "%s. Aca van las %d juntas: las que ya tenias siguen sirviendo.\n\n", sumadas, data.Quantity)
	}
	if data.IsComp {
		fmt.Fprintf(&textB, "Tenes %d %s de cortesia para %s.\n", data.Quantity, plural, eventName)
	} else {
		fmt.Fprintf(&textB, "Aca van tus %d %s%s para %s.\n", data.Quantity, plural, conDescuento, eventName)
	}
	fmt.Fprintf(&textB, "\nCuando:  %s\nDonde:   %s\n", formatStartsAt(data.StartsAt), data.Venue)
	if data.Address != "" {
		fmt.Fprintf(&textB, "         %s\n", data.Address)
	}
	if data.MapsURL != "" {
		fmt.Fprintf(&textB, "Como llegar: %s\n", data.MapsURL)
	}
	fmt.Fprintf(&textB, "\nEntrada general, sin numerar. Un QR por persona en la puerta.\n")
	fmt.Fprintf(&textB, "\nDetalle de tu compra\n")
	for _, f := range detalleCompra(data, eventName) {
		fmt.Fprintf(&textB, "  %-14s %s\n", f.k+":", f.texto)
	}
	fmt.Fprintf(&textB, "Si algun dato esta mal, responde este mail o avisale a quien te la vendio.\n")
	fmt.Fprintf(&textB, "\nTus entradas online:\n%s\n", data.PublicURL)
	if len(data.TicketCodes) > 1 {
		fmt.Fprintf(&textB, "\nPara reenviarle a cada persona la suya:\n")
		for i, code := range data.TicketCodes {
			fmt.Fprintf(&textB, "  Entrada %d: %s/t/%s\n", i+1, data.BaseURL, code)
		}
	}

	// --- Version HTML --------------------------------------------------------
	esc := html.EscapeString
	var b strings.Builder

	fmt.Fprintf(&b, `<div style="margin:0;padding:24px 12px;background:%s;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif">`, brandCream)
	fmt.Fprintf(&b, `<div style="max-width:520px;margin:0 auto">`)

	// Cabecera bordó con el logo.
	fmt.Fprintf(&b, `<div style="background:%s;border-radius:16px 16px 0 0;padding:22px 24px;text-align:center">`, brandBordo)
	fmt.Fprintf(&b, `<img src="%s/email-logo.png?v=bordo" alt="Acapelius" width="200" style="max-width:60%%;height:auto">`, data.BaseURL)
	fmt.Fprintf(&b, `</div>`)

	// Cuerpo.
	fmt.Fprintf(&b, `<div style="background:#ffffff;border-radius:0 0 16px 16px;padding:28px 24px;color:%s">`, brandInk)
	if data.PreviousStartsAt != nil {
		fmt.Fprintf(&b, `<div style="border:2px solid %s;background:#fff4ec;border-radius:12px;padding:12px 14px;margin:0 0 18px;font-size:14px;line-height:1.45">`, brandBordo)
		fmt.Fprintf(&b, `<strong style="color:%s">Cambiamos la fecha de tu entrada.</strong><br>Antes era el %s. Ahora es el <strong>%s</strong>. Tus QR siguen siendo los mismos: no hace falta que hagas nada.</div>`,
			brandBordo, esc(formatStartsAt(*data.PreviousStartsAt)), esc(formatStartsAt(data.StartsAt)))
	}
	if sumadas != "" {
		fmt.Fprintf(&b, `<div style="border:2px solid %s;background:#fff4ec;border-radius:12px;padding:12px 14px;margin:0 0 18px;font-size:14px;line-height:1.45">`, brandBordo)
		fmt.Fprintf(&b, `<strong style="color:%s">%s.</strong><br>Acá van las %d juntas: las que ya tenías siguen sirviendo.</div>`,
			brandBordo, esc(sumadas), data.Quantity)
	}
	fmt.Fprintf(&b, `<h1 style="margin:0 0 4px;font-size:22px">%s</h1>`, esc(eventName))
	fmt.Fprintf(&b, `<p style="margin:0 0 12px;color:#666">%s · %s</p>`, esc(formatStartsAt(data.StartsAt)), esc(data.Venue))

	// Donde: el lugar, la direccion y el boton "Como llegar" si hay link.
	fmt.Fprintf(&b, `<table style="width:100%%;border-collapse:collapse;margin:0 0 18px;background:%s;border-radius:12px"><tr>`, brandCream)
	fmt.Fprintf(&b, `<td style="padding:12px 14px;font-size:14px;line-height:1.4"><span style="font-size:12px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:%s">Dónde</span><br>%s`, brandBordo, esc(data.Venue))
	if data.Address != "" {
		fmt.Fprintf(&b, `<br><span style="color:#666">%s</span>`, esc(data.Address))
	}
	fmt.Fprintf(&b, `</td>`)
	if data.MapsURL != "" {
		fmt.Fprintf(&b, `<td align="right" style="padding:12px 14px;white-space:nowrap"><a href="%s" style="display:inline-block;border:2px solid %s;color:%s;text-decoration:none;font-weight:700;font-size:13px;padding:8px 12px;border-radius:10px">Cómo llegar →</a></td>`,
			esc(data.MapsURL), brandBordo, brandBordo)
	}
	fmt.Fprintf(&b, `</tr></table>`)

	fmt.Fprintf(&b, `<p style="margin:0 0 6px">Hola %s:</p>`, esc(data.BuyerName))
	if data.IsComp {
		fmt.Fprintf(&b, `<p style="margin:0 0 18px">Tenes <strong>%d %s de cortesia</strong>. ¡Te esperamos!</p>`, data.Quantity, plural)
	} else {
		fmt.Fprintf(&b, `<p style="margin:0 0 18px">Aca %s <strong>%d %s</strong>. ¡Te esperamos!</p>`,
			map[bool]string{true: "va tu", false: "van tus"}[data.Quantity == 1], data.Quantity, plural+esc(conDescuento))
	}

	// Una tarjeta por entrada, con su QR y su link individual.
	for i, code := range data.TicketCodes {
		fmt.Fprintf(&b, `<div style="border:2px solid %s;border-radius:14px;padding:18px 16px;margin:0 0 14px;text-align:center;background:%s">`, brandBordo, brandCream)
		etiqueta := ""
		if i < len(data.TicketDiscounted) && data.TicketDiscounted[i] {
			etiqueta = " · con 50%"
		}
		fmt.Fprintf(&b, `<p style="margin:0 0 10px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;font-size:12px;color:%s">Entrada %d de %d%s</p>`, brandBordo, i+1, data.Quantity, etiqueta)
		fmt.Fprintf(&b, `<img src="%s/api/public/tickets/%s.png" width="220" height="220" alt="QR de la entrada %d" style="background:#fff;border-radius:10px">`, data.BaseURL, esc(code), i+1)
		if data.Quantity > 1 {
			fmt.Fprintf(&b, `<p style="margin:12px 0 0;font-size:13px"><a href="%s/t/%s" style="color:%s">Reenviar solo esta entrada →</a></p>`, data.BaseURL, esc(code), brandBordo)
		}
		fmt.Fprintf(&b, `</div>`)
	}

	// Detalle de la compra.
	filas := detalleCompra(data, eventName)
	fmt.Fprintf(&b, `<div style="margin:22px 0 6px;padding:16px 16px 6px;border:1px solid #eadfd3;border-radius:14px">`)
	fmt.Fprintf(&b, `<p style="margin:0 0 6px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;font-size:12px;color:%s">Detalle de tu compra</p>`, brandBordo)
	fmt.Fprintf(&b, `<table style="width:100%%;border-collapse:collapse">`)
	for i, f := range filas {
		borde := "border-bottom:1px solid #eee;"
		if i == len(filas)-1 {
			borde = ""
		}
		peso := ""
		if f.fuerte {
			peso = "font-weight:700;"
		}
		fmt.Fprintf(&b, `<tr><td style="padding:7px 8px 7px 0;%scolor:#888;font-size:13px;vertical-align:top">%s</td><td align="right" style="padding:7px 0;%sfont-size:14px;%s">%s</td></tr>`,
			borde, esc(f.k), borde, peso, f.html)
	}
	fmt.Fprintf(&b, `</table></div>`)
	fmt.Fprintf(&b, `<p style="margin:0 0 4px;color:#888;font-size:12px">¿Algún dato está mal? Respondé este mail o avisale a quien te la vendió.</p>`)

	// Boton principal.
	fmt.Fprintf(&b, `<div style="text-align:center;margin:22px 0 8px">`)
	fmt.Fprintf(&b, `<a href="%s" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-weight:700;padding:14px 28px;border-radius:12px">Ver mis entradas online</a>`, data.PublicURL, brandBordo)
	fmt.Fprintf(&b, `</div>`)
	fmt.Fprintf(&b, `<p style="margin:0;text-align:center;color:#888;font-size:12px">Guarda este email: el boton sirve para mostrar o reenviar las entradas.<br>Entrada general, sin numerar. Un QR por persona en la puerta.</p>`)

	fmt.Fprintf(&b, `</div></div></div>`)

	msg := Message{
		To:      data.BuyerEmail,
		Subject: subject,
		HTML:    b.String(),
		Text:    textB.String(),
	}

	// Adjuntos: un PNG por entrada, por si el cliente bloquea imagenes remotas.
	for i, code := range data.TicketCodes {
		png, err := qrPNG(code)
		if err != nil {
			return Message{}, err
		}
		msg.Attachments = append(msg.Attachments, Attachment{
			Filename:    fmt.Sprintf("entrada-%d-de-%d.png", i+1, data.Quantity),
			ContentType: "image/png",
			Content:     png,
		})
	}
	return msg, nil
}

type filaDetalle struct {
	k      string
	texto  string // version texto plano
	html   string // ya escapado
	fuerte bool
}

// detalleCompra arma las filas del bloque "Detalle de tu compra", las mismas
// para la version HTML y la de texto. Una cortesia no muestra montos.
func detalleCompra(data TicketEmailData, eventName string) []filaDetalle {
	esc := html.EscapeString
	gris := func(s string) string { return `<span style="color:#888;font-size:12px">` + esc(s) + `</span>` }
	var filas []filaDetalle
	add := func(k, texto, htmlV string, fuerte bool) {
		filas = append(filas, filaDetalle{k: k, texto: texto, html: htmlV, fuerte: fuerte})
	}

	if data.SaleCode != "" {
		corto := ShortSaleCode(data.SaleCode)
		add("Compra", corto, `<span style="font-family:ui-monospace,Menlo,Consolas,monospace">`+esc(corto)+`</span>`, false)
	}
	cuando := formatStartsAt(data.StartsAt)
	add("Función", eventName+", "+cuando, esc(eventName)+"<br>"+gris(cuando), false)
	lugar, lugarHTML := data.Venue, esc(data.Venue)
	if data.Address != "" {
		lugar += ", " + data.Address
		lugarHTML += "<br>" + gris(data.Address)
	}
	if data.MapsURL != "" {
		lugarHTML += fmt.Sprintf(`<br><a href="%s" style="color:%s;font-size:12px">Ver en Google Maps →</a>`, esc(data.MapsURL), brandBordo)
	}
	add("Lugar", lugar, lugarHTML, false)

	n := len(data.TicketCodes)
	if data.IsComp {
		cant := fmt.Sprintf("%d de cortesía", n)
		add("Entradas", cant, esc(cant), false)
	} else {
		cant := fmt.Sprintf("%d", n)
		d := data.discountedCount()
		if d > 0 {
			cant = fmt.Sprintf("%d (%d con 50%%)", n, d)
		}
		// "2 × $12.000" solo si el total sale de ahi; si la venta se hizo con
		// otro precio (o se paso de funcion), la cuenta no cerraria.
		mitad := data.PriceCents / 2
		if data.PriceCents > 0 && data.PriceCents*int64(n-d)+mitad*int64(d) == data.AmountCents {
			switch {
			case d == 0:
				cant = fmt.Sprintf("%d × %s", n, Money(data.PriceCents))
			case d == n:
				cant = fmt.Sprintf("%d con 50%% × %s", d, Money(mitad))
			default:
				cant = fmt.Sprintf("%d × %s + %d con 50%% × %s", n-d, Money(data.PriceCents), d, Money(mitad))
			}
		}
		add("Entradas", cant, esc(cant), false)
		add("Total", Money(data.AmountCents), Money(data.AmountCents), true)

		metodo := metodoDePago(data.PaymentMethod)
		pagado, pagadoHTML := Money(data.PaidCents), Money(data.PaidCents)
		if data.PaidCents > 0 && metodo != "" {
			pagado += " (" + metodo + ")"
			pagadoHTML += " " + gris("· "+metodo)
		}
		add("Pagado", pagado, pagadoHTML, false)
		if falta := data.AmountCents - data.PaidCents; falta > 0 {
			add("Falta pagar", Money(falta), fmt.Sprintf(`<span style="color:%s">%s</span>`, brandBordo, Money(falta)), true)
		}
	}

	if data.SellerName != "" {
		add("Te la vendió", data.SellerName, esc(data.SellerName), false)
	}
	contacto := data.BuyerEmail
	if data.BuyerPhone != "" {
		contacto += " · " + data.BuyerPhone
	}
	add("A nombre de", data.BuyerName+" ("+contacto+")", esc(data.BuyerName)+"<br>"+gris(contacto), false)
	return filas
}

// InviteEmailData es lo que necesita el email de acceso al equipo (C7).
type InviteEmailData struct {
	Name         string
	Email        string
	RoleLabel    string // "Corista", "Puerta", "Direccion"
	TempPassword string
	BaseURL      string
	// Reset distingue el reseteo de contrasena de la invitacion inicial: el
	// cuerpo es casi el mismo, lo que cambia es el motivo.
	Reset bool
}

// ComposeInviteEmail arma la invitacion al equipo: quien la manda, con que
// email entra, la contrasena provisoria y el boton para entrar. Sin adjuntos
// ni QR — es un email de texto con la identidad de Acapelius.
func ComposeInviteEmail(data InviteEmailData) Message {
	subject := "Tu acceso a Acapelius"
	lead := fmt.Sprintf("Te damos acceso a Acapelius como <strong>%s</strong>. Con estos datos entras la primera vez:",
		html.EscapeString(data.RoleLabel))
	leadText := fmt.Sprintf("Te damos acceso a Acapelius como %s. Con estos datos entras la primera vez:", data.RoleLabel)
	if data.Reset {
		subject = "Tu nueva contrasena de Acapelius"
		lead = "Te generamos una contrasena provisoria nueva. Con estos datos entras:"
		leadText = "Te generamos una contrasena provisoria nueva. Con estos datos entras:"
	}

	// --- Version texto plano -------------------------------------------------
	var textB strings.Builder
	fmt.Fprintf(&textB, "Hola %s:\n\n%s\n\n", data.Name, leadText)
	fmt.Fprintf(&textB, "  Direccion: %s/entrar\n  Email:     %s\n  Clave:     %s\n",
		data.BaseURL, data.Email, data.TempPassword)
	fmt.Fprintf(&textB, "\nApenas entres te va a pedir elegir tu propia contrasena.\n")
	fmt.Fprintf(&textB, "Esta clave es provisoria: no se la pases a nadie.\n")

	// --- Version HTML --------------------------------------------------------
	esc := html.EscapeString
	var b strings.Builder

	fmt.Fprintf(&b, `<div style="margin:0;padding:24px 12px;background:%s;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif">`, brandCream)
	fmt.Fprintf(&b, `<div style="max-width:520px;margin:0 auto">`)

	fmt.Fprintf(&b, `<div style="background:%s;border-radius:16px 16px 0 0;padding:22px 24px;text-align:center">`, brandBordo)
	fmt.Fprintf(&b, `<img src="%s/email-logo.png?v=bordo" alt="Acapelius" width="200" style="max-width:60%%;height:auto">`, data.BaseURL)
	fmt.Fprintf(&b, `</div>`)

	fmt.Fprintf(&b, `<div style="background:#ffffff;border-radius:0 0 16px 16px;padding:28px 24px;color:%s">`, brandInk)
	fmt.Fprintf(&b, `<h1 style="margin:0 0 14px;font-size:22px">Hola %s:</h1>`, esc(data.Name))
	fmt.Fprintf(&b, `<p style="margin:0 0 18px">%s</p>`, lead)

	// Tarjeta con las credenciales, en monoespaciada para que se lean bien.
	fmt.Fprintf(&b, `<div style="border:2px solid %s;border-radius:14px;padding:18px 16px;margin:0 0 18px;background:%s">`, brandBordo, brandCream)
	fmt.Fprintf(&b, `<p style="margin:0 0 10px;font-size:12px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;color:%s">Tus datos de acceso</p>`, brandBordo)
	fmt.Fprintf(&b, `<p style="margin:0 0 6px;font-size:14px">Email<br><strong style="font-family:ui-monospace,Menlo,Consolas,monospace">%s</strong></p>`, esc(data.Email))
	fmt.Fprintf(&b, `<p style="margin:0;font-size:14px">Contrasena provisoria<br><strong style="font-family:ui-monospace,Menlo,Consolas,monospace;font-size:18px;letter-spacing:.04em">%s</strong></p>`, esc(data.TempPassword))
	fmt.Fprintf(&b, `</div>`)

	fmt.Fprintf(&b, `<div style="text-align:center;margin:22px 0 8px">`)
	fmt.Fprintf(&b, `<a href="%s/entrar" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-weight:700;padding:14px 28px;border-radius:12px">Entrar a Acapelius</a>`, data.BaseURL, brandBordo)
	fmt.Fprintf(&b, `</div>`)
	fmt.Fprintf(&b, `<p style="margin:0;text-align:center;color:#888;font-size:12px">Apenas entres te va a pedir elegir tu propia contrasena.<br>Esta clave es provisoria: no se la pases a nadie.</p>`)

	fmt.Fprintf(&b, `</div></div></div>`)

	return Message{
		To:      data.Email,
		Subject: subject,
		HTML:    b.String(),
		Text:    textB.String(),
	}
}

// ReminderSale es una venta cobrada que la corista todavia no rindio.
type ReminderSale struct {
	BuyerName    string
	FunctionName string
	Quantity     int32
	PaidCents    int64
	PaidAt       time.Time
}

// ReminderEmailData es lo que necesita el recordatorio de rendicion.
type ReminderEmailData struct {
	Name       string
	Email      string
	SeasonName string
	DebtCents  int64
	Sales      []ReminderSale
	BaseURL    string
	SenderName string
}

/*
ComposeReminderEmail arma el recordatorio de rendicion.

El mail lleva el detalle completo —que venta, de quien, cuando la cobro— y no
solo el total. Un "debes $112.000" a secas obliga a la corista a reconstruir de
memoria de donde sale, y en esa reconstruccion aparecen las discusiones. Con el
detalle enfrente, o esta de acuerdo o senala exactamente cual fila esta mal.
*/
func ComposeReminderEmail(data ReminderEmailData) Message {
	esc := html.EscapeString

	// --- Version texto plano -------------------------------------------------
	var textB strings.Builder
	fmt.Fprintf(&textB, "Hola %s:\n\n", data.Name)
	fmt.Fprintf(&textB, "Segun Acapelius tenes %s cobrados de la %s que todavia no rendiste.\n\n",
		Money(data.DebtCents), data.SeasonName)
	if len(data.Sales) > 0 {
		fmt.Fprintf(&textB, "De donde sale:\n")
		for _, s := range data.Sales {
			fmt.Fprintf(&textB, "  %-22s %-18s %s  (%s)\n",
				s.BuyerName, s.FunctionName, Money(s.PaidCents), s.PaidAt.Format("02/01"))
		}
		fmt.Fprintf(&textB, "\n  Total: %s\n", Money(data.DebtCents))
	}
	fmt.Fprintf(&textB, "\nSi algo no coincide, avisale a %s.\n", data.SenderName)

	// --- Version HTML --------------------------------------------------------
	var b strings.Builder
	fmt.Fprintf(&b, `<div style="margin:0;padding:24px 12px;background:%s;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif">`, brandCream)
	fmt.Fprintf(&b, `<div style="max-width:520px;margin:0 auto">`)
	fmt.Fprintf(&b, `<div style="background:%s;border-radius:16px 16px 0 0;padding:22px 24px;text-align:center">`, brandBordo)
	fmt.Fprintf(&b, `<img src="%s/email-logo.png?v=bordo" alt="Acapelius" width="200" style="max-width:60%%;height:auto">`, data.BaseURL)
	fmt.Fprintf(&b, `</div>`)

	fmt.Fprintf(&b, `<div style="background:#ffffff;border-radius:0 0 16px 16px;padding:28px 24px;color:%s">`, brandInk)
	fmt.Fprintf(&b, `<h1 style="margin:0 0 14px;font-size:22px">Hola %s:</h1>`, esc(data.Name))
	fmt.Fprintf(&b, `<p style="margin:0 0 18px">Tenes <strong>%s</strong> cobrados de la %s que todavia no rendiste.</p>`,
		Money(data.DebtCents), esc(data.SeasonName))

	if len(data.Sales) > 0 {
		fmt.Fprintf(&b, `<table style="width:100%%;border-collapse:collapse;font-size:14px;margin:0 0 18px">`)
		fmt.Fprintf(&b, `<tr><th align="left" style="padding:6px 0;border-bottom:2px solid %s;font-size:12px;text-transform:uppercase;letter-spacing:.06em;color:#888">De quien</th>`, brandCream)
		fmt.Fprintf(&b, `<th align="right" style="padding:6px 0;border-bottom:2px solid %s;font-size:12px;text-transform:uppercase;letter-spacing:.06em;color:#888">Cobraste</th></tr>`, brandCream)
		for _, s := range data.Sales {
			fmt.Fprintf(&b, `<tr><td style="padding:8px 0;border-bottom:1px solid #eee"><strong>%s</strong><br><span style="color:#888;font-size:12px">%s · %s</span></td>`,
				esc(s.BuyerName), esc(s.FunctionName), s.PaidAt.Format("02/01"))
			fmt.Fprintf(&b, `<td align="right" style="padding:8px 0;border-bottom:1px solid #eee;white-space:nowrap"><strong>%s</strong></td></tr>`,
				Money(s.PaidCents))
		}
		fmt.Fprintf(&b, `<tr><td style="padding:10px 0"><strong>Total a rendir</strong></td>`)
		fmt.Fprintf(&b, `<td align="right" style="padding:10px 0"><strong style="font-size:17px">%s</strong></td></tr>`, Money(data.DebtCents))
		fmt.Fprintf(&b, `</table>`)
	}

	fmt.Fprintf(&b, `<p style="margin:0;text-align:center;color:#888;font-size:12px">Si algo no coincide, avisale a %s.</p>`, esc(data.SenderName))
	fmt.Fprintf(&b, `</div></div></div>`)

	return Message{
		To:      data.Email,
		Subject: fmt.Sprintf("Rendicion pendiente: %s", Money(data.DebtCents)),
		HTML:    b.String(),
		Text:    textB.String(),
	}
}

// Money formatea centavos como "$112.000". Vive aca porque el email no puede
// pedirle el formato al frontend.
func Money(cents int64) string {
	pesos := cents / 100
	signo := ""
	if pesos < 0 {
		signo = "-"
		pesos = -pesos
	}
	s := strconv.FormatInt(pesos, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return signo + "$" + b.String()
}
