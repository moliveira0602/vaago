package bookings

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/mailer"
)

// EmailService é uma linha de serviço na marcação.
type EmailService struct {
	Name       string
	Minutes    int
	PriceCents int
}

// EmailBooking reúne tudo o que os emails de marcação mostram.
type EmailBooking struct {
	Ref, Tenant, Slug, Professional, Customer, Phone, Email string
	TenantPhone, TenantEmail, Color, SiteURL                string
	StartsAt                                                time.Time
	TotalCents                                              int
	Services                                                []EmailService
}

func euros(cents int) string {
	return strings.Replace(fmt.Sprintf("%.2f €", float64(cents)/100), ".", ",", 1)
}

var (
	ptWeekdays = []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	ptShortWD  = []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
	ptMonths   = []string{"", "janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
	ptShortMo  = []string{"", "jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
)

func (b EmailBooking) totalMinutes() int {
	n := 0
	for _, s := range b.Services {
		n += s.Minutes
	}
	if n == 0 {
		n = 30
	}
	return n
}

func (b EmailBooking) whenLong(loc *time.Location) string {
	t := b.StartsAt.In(loc)
	return fmt.Sprintf("%s, %d de %s às %s", ptWeekdays[t.Weekday()], t.Day(), ptMonths[t.Month()], t.Format("15:04"))
}

func (b EmailBooking) whenShort(loc *time.Location) string {
	t := b.StartsAt.In(loc)
	return fmt.Sprintf("%s, %d %s às %s", ptShortWD[t.Weekday()], t.Day(), ptShortMo[t.Month()], t.Format("15:04"))
}

func (b EmailBooking) serviceNames() string {
	n := make([]string, 0, len(b.Services))
	for _, s := range b.Services {
		n = append(n, s.Name)
	}
	return strings.Join(n, ", ")
}

// calendarURL devolve uma ligação "Adicionar ao Google Calendar" (não leva dados pessoais).
func (b EmailBooking) calendarURL() string {
	end := b.StartsAt.Add(time.Duration(b.totalMinutes()) * time.Minute)
	const f = "20060102T150405Z"
	q := url.Values{}
	q.Set("action", "TEMPLATE")
	q.Set("text", b.serviceNames()+" · "+b.Tenant)
	q.Set("dates", b.StartsAt.UTC().Format(f)+"/"+end.UTC().Format(f))
	q.Set("details", "Marcação "+b.Ref+" com "+b.Professional+". Marcado com Vaago.")
	q.Set("location", b.Tenant)
	return "https://calendar.google.com/calendar/render?" + q.Encode()
}

func firstName(full string) string {
	if f := strings.Fields(full); len(f) > 0 {
		return f[0]
	}
	return full
}

func validColor(c string) string {
	if len(c) == 7 && c[0] == '#' {
		return c
	}
	return "#142C24"
}

func esc(s string) string { return html.EscapeString(s) }

// CustomerEmail é o email de confirmação enviado ao cliente, com a identidade da barbearia.
func CustomerEmail(b EmailBooking, loc *time.Location) (subject, text, htmlBody string) {
	return customerEmailKind(b, loc, "booking_confirmed")
}

// ReminderEmail é o lembrete enviado 24 h ou 1 h antes ("reminder_24h" | "reminder_1h").
func ReminderEmail(b EmailBooking, loc *time.Location, kind string) (subject, text, htmlBody string) {
	return customerEmailKind(b, loc, kind)
}

func customerEmailKind(b EmailBooking, loc *time.Location, kind string) (subject, text, htmlBody string) {
	t := b.StartsAt.In(loc)
	name := firstName(b.Customer)
	subject = fmt.Sprintf("%s, está marcado: %s", name, b.whenShort(loc))
	headline := "Está marcado, " + name + "."
	lead := "Guardámos o teu lugar na " + b.Tenant + ". Só tens de aparecer."
	textLead := "A tua marcação na " + b.Tenant + " está confirmada."
	switch kind {
	case "reminder_24h":
		subject = fmt.Sprintf("Amanhã, %s: %s", t.Format("15:04"), b.Tenant)
		headline = "É amanhã, " + name + "."
		lead = "Um lembrete: tens marcação na " + b.Tenant + " amanhã às " + t.Format("15:04") + ". Se não puderes, avisa com tempo."
		textLead = "Lembrete: tens marcação amanhã na " + b.Tenant + "."
	case "reminder_1h":
		subject = fmt.Sprintf("Daqui a 1 hora: %s", b.Tenant)
		headline = "Daqui a 1 hora, " + name + "."
		lead = b.Professional + " espera por ti às " + t.Format("15:04") + " na " + b.Tenant + "."
		textLead = "Lembrete: a tua marcação na " + b.Tenant + " é daqui a 1 hora."
	}

	var tx strings.Builder
	fmt.Fprintf(&tx, "Olá %s,\n\n%s\n\n", name, textLead)
	fmt.Fprintf(&tx, "Quando: %s\nCom: %s\n", b.whenLong(loc), b.Professional)
	for _, s := range b.Services {
		fmt.Fprintf(&tx, "  - %s (%d min) · %s\n", s.Name, s.Minutes, euros(s.PriceCents))
	}
	fmt.Fprintf(&tx, "Total a pagar na barbearia: %s\nCódigo da marcação: %s\n\n", euros(b.TotalCents), b.Ref)
	fmt.Fprintf(&tx, "Adicionar ao calendário: %s\n", b.calendarURL())
	if b.SiteURL != "" {
		fmt.Fprintf(&tx, "Ver, reagendar ou cancelar: %s (usa o código acima)\n", b.SiteURL)
	}
	if b.TenantPhone != "" {
		fmt.Fprintf(&tx, "Falar com a barbearia: %s\n", b.TenantPhone)
	}
	tx.WriteString("\nVemo-nos em breve.\n" + b.Tenant + "\n\nMarcado com Vaago.\n")
	text = tx.String()

	color := validColor(b.Color)
	var lines strings.Builder
	for _, s := range b.Services {
		lines.WriteString(fmt.Sprintf(`<tr><td style="padding:9px 0;font-size:15px;color:#142C24;border-bottom:1px solid #eef1ec">%s<br><span style="font-size:12px;color:#7a8b82">%d min</span></td><td align="right" style="padding:9px 0;font-size:15px;font-weight:700;color:#142C24;border-bottom:1px solid #eef1ec;white-space:nowrap">%s</td></tr>`,
			esc(s.Name), s.Minutes, esc(euros(s.PriceCents))))
	}
	btn := func(label, href, bg, fg string) string {
		return fmt.Sprintf(`<a href="%s" style="display:inline-block;background:%s;color:%s;text-decoration:none;font-weight:700;font-size:14px;padding:13px 20px;border-radius:999px;margin:0 8px 8px 0">%s</a>`, esc(href), bg, fg, esc(label))
	}
	buttons := btn("Adicionar ao calendário", b.calendarURL(), "#D6FA53", "#142C24")
	if b.SiteURL != "" {
		buttons += btn("Ver a minha marcação", b.SiteURL, "#142C24", "#ffffff")
	}
	contact := ""
	if b.TenantPhone != "" || b.TenantEmail != "" {
		parts := []string{}
		if b.TenantPhone != "" {
			parts = append(parts, esc(b.TenantPhone))
		}
		if b.TenantEmail != "" {
			parts = append(parts, esc(b.TenantEmail))
		}
		contact = `<p style="margin:0 0 6px;font-size:14px;color:#3f5248">Precisas de falar connosco? ` + strings.Join(parts, " · ") + `</p>`
	}

	htmlBody = `<!doctype html><html lang="pt-PT"><body style="margin:0;background:#F7F7F2;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif;-webkit-text-size-adjust:100%">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">` + esc(fmt.Sprintf("%s com %s. Código %s.", b.whenLong(loc), b.Professional, b.Ref)) + `</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#ffffff;border-radius:22px;overflow:hidden">
<tr><td style="background:` + color + `;padding:26px 30px;color:#ffffff;font-size:20px;font-weight:800;letter-spacing:-0.01em">` + esc(b.Tenant) + `</td></tr>
<tr><td style="padding:30px 30px 6px">
<h1 style="margin:0 0 10px;font-size:28px;line-height:1.15;letter-spacing:-0.025em;color:#142C24">` + esc(headline) + `</h1>
<p style="margin:0;font-size:16px;line-height:1.5;color:#3f5248">` + esc(lead) + `</p></td></tr>
<tr><td style="padding:22px 30px 6px"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#F7F7F2;border-radius:18px"><tr>
<td width="84" align="center" style="padding:18px 0 18px 18px"><div style="background:#142C24;border-radius:14px;padding:10px 0;width:68px"><div style="font-size:11px;letter-spacing:.06em;text-transform:uppercase;color:#D6FA53;font-weight:700">` + esc(ptShortMo[t.Month()]) + `</div><div style="font-size:30px;line-height:1;font-weight:800;color:#ffffff;margin-top:2px">` + fmt.Sprint(t.Day()) + `</div></div></td>
<td style="padding:18px 20px 18px 16px"><div style="font-size:22px;font-weight:800;color:#142C24;letter-spacing:-0.02em">` + esc(t.Format("15:04")) + `</div><div style="font-size:14px;color:#5d6f66;margin-top:2px">` + esc(ptWeekdays[t.Weekday()]) + ` · com ` + esc(b.Professional) + `</div></td>
</tr></table></td></tr>
<tr><td style="padding:14px 30px 0"><table role="presentation" width="100%" cellpadding="0" cellspacing="0">` + lines.String() + `<tr><td style="padding:14px 0 0;font-size:14px;color:#5d6f66">Total, a pagar na barbearia</td><td align="right" style="padding:14px 0 0;font-size:20px;font-weight:800;color:#142C24">` + esc(euros(b.TotalCents)) + `</td></tr></table></td></tr>
<tr><td style="padding:22px 30px 0"><div style="display:inline-block;border:1.5px dashed #b9c8bf;border-radius:12px;padding:10px 16px"><span style="font-size:12px;color:#7a8b82">Código da marcação</span><br><span style="font-size:20px;font-weight:800;letter-spacing:.04em;color:#142C24">` + esc(b.Ref) + `</span></div></td></tr>
<tr><td style="padding:24px 30px 4px">` + buttons + `</td></tr>
<tr><td style="padding:10px 30px 28px">` + contact + `<p style="margin:0;font-size:13px;line-height:1.5;color:#7a8b82">Para ver, reagendar ou cancelar, abre o site da barbearia e usa o código acima.</p></td></tr>
<tr><td style="padding:18px 30px;background:#F7F7F2;font-size:12px;color:#7a8b82">Marcado com <b style="color:#142C24">vaago</b> · mensagem automática</td></tr>
</table></td></tr></table></body></html>`
	return subject, text, htmlBody
}

// Eventos em que a barbearia cancela ou recusa uma marcação e o cliente tem de ser avisado.
const (
	EventDeclined        = "booking_declined"          // pendente que a barbearia não pôde aceitar
	EventCancelledByShop = "booking_cancelled_by_shop" // confirmada que a barbearia cancelou
)

func isShopCancellation(eventType string) bool {
	return eventType == EventDeclined || eventType == EventCancelledByShop
}

// CancellationEmail avisa o cliente de que a barbearia não pôde manter a marcação.
// Sem a hora da marcação nem calendário: o que importa é poder marcar outra vez.
func CancellationEmail(b EmailBooking, loc *time.Location, declined bool) (subject, text, htmlBody string) {
	name := firstName(b.Customer)
	headline := "A tua marcação foi cancelada, " + name + "."
	lead := "A " + b.Tenant + " teve de cancelar a marcação de " + b.whenLong(loc) + ". Pedimos desculpa pelo incómodo."
	subject = "Marcação cancelada: " + b.Tenant
	if declined {
		headline = "Não foi possível confirmar, " + name + "."
		lead = "A " + b.Tenant + " não conseguiu aceitar o teu pedido para " + b.whenLong(loc) + ". Podes escolher outro horário."
		subject = "Não foi possível confirmar a tua marcação: " + b.Tenant
	}
	var tx strings.Builder
	fmt.Fprintf(&tx, "Olá %s,\n\n%s\n\nCódigo da marcação: %s\n", name, lead, b.Ref)
	if b.SiteURL != "" {
		fmt.Fprintf(&tx, "\nMarcar outra vez: %s\n", b.SiteURL)
	}
	if b.TenantPhone != "" {
		fmt.Fprintf(&tx, "Falar com a barbearia: %s\n", b.TenantPhone)
	}
	tx.WriteString("\n" + b.Tenant + "\n\nMarcado com Vaago.\n")
	text = tx.String()

	button := ""
	if b.SiteURL != "" {
		button = `<a href="` + esc(b.SiteURL) + `" style="display:inline-block;background:#142C24;color:#ffffff;text-decoration:none;font-weight:700;font-size:14px;padding:13px 20px;border-radius:999px">Marcar outra vez</a>`
	}
	contact := ""
	if b.TenantPhone != "" {
		contact = `<p style="margin:14px 0 0;font-size:14px;color:#3f5248">Precisas de falar connosco? ` + esc(b.TenantPhone) + `</p>`
	}
	htmlBody = `<!doctype html><html lang="pt-PT"><body style="margin:0;background:#F7F7F2;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#ffffff;border-radius:22px;overflow:hidden">
<tr><td style="background:` + validColor(b.Color) + `;padding:26px 30px;color:#ffffff;font-size:20px;font-weight:800">` + esc(b.Tenant) + `</td></tr>
<tr><td style="padding:30px 30px 10px"><h1 style="margin:0 0 10px;font-size:26px;line-height:1.2;letter-spacing:-0.02em;color:#142C24">` + esc(headline) + `</h1>
<p style="margin:0;font-size:16px;line-height:1.5;color:#3f5248">` + esc(lead) + `</p></td></tr>
<tr><td style="padding:14px 30px 8px"><div style="display:inline-block;border:1.5px dashed #b9c8bf;border-radius:12px;padding:10px 16px"><span style="font-size:12px;color:#7a8b82">Código da marcação</span><br><span style="font-size:18px;font-weight:800;letter-spacing:.04em;color:#142C24">` + esc(b.Ref) + `</span></div></td></tr>
<tr><td style="padding:18px 30px 26px">` + button + contact + `</td></tr>
<tr><td style="padding:18px 30px;background:#F7F7F2;font-size:12px;color:#7a8b82">Marcado com <b style="color:#142C24">vaago</b> · mensagem automática</td></tr>
</table></td></tr></table></body></html>`
	return subject, text, htmlBody
}

// InternalEmail é a cópia enviada à Vaago a cada nova marcação.
func InternalEmail(b EmailBooking, loc *time.Location) (subject, text, htmlBody string) {
	contact := b.Phone
	if b.Email != "" {
		contact += " · " + b.Email
	}
	subject = fmt.Sprintf("Nova marcação · %s · %s · %s", b.Tenant, b.whenShort(loc), firstName(b.Customer))
	rows := [][2]string{
		{"Barbearia", b.Tenant + " (" + b.Slug + ")"},
		{"Cliente", b.Customer},
		{"Contacto", contact},
		{"Quando", b.whenLong(loc)},
		{"Profissional", b.Professional},
		{"Serviços", b.serviceNames()},
		{"Total", euros(b.TotalCents)},
		{"Código", b.Ref},
	}
	var tx, tr strings.Builder
	tx.WriteString("Nova marcação\n\n")
	for _, kv := range rows {
		tx.WriteString(kv[0] + ": " + kv[1] + "\n")
		tr.WriteString(`<tr><td style="padding:9px 0;width:34%;font-size:13px;color:#7a8b82;vertical-align:top;border-bottom:1px solid #eef1ec">` + esc(kv[0]) + `</td><td style="padding:9px 0;font-size:15px;font-weight:600;color:#142C24;border-bottom:1px solid #eef1ec">` + esc(kv[1]) + `</td></tr>`)
	}
	htmlBody = `<!doctype html><html lang="pt-PT"><body style="margin:0;background:#F7F7F2;font-family:-apple-system,'Segoe UI',Helvetica,Arial,sans-serif">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#ffffff;border-radius:22px;overflow:hidden">
<tr><td style="background:#142C24;padding:22px 30px;color:#D6FA53;font-size:24px;font-weight:800;letter-spacing:-0.02em">vaago</td></tr>
<tr><td style="padding:28px 30px 8px"><h1 style="margin:0 0 6px;font-size:24px;letter-spacing:-0.02em;color:#142C24">Nova marcação</h1>
<p style="margin:0;font-size:15px;color:#3f5248">` + esc(firstName(b.Customer)) + ` marcou na ` + esc(b.Tenant) + `.</p></td></tr>
<tr><td style="padding:10px 30px 26px"><table role="presentation" width="100%" cellpadding="0" cellspacing="0">` + tr.String() + `</table></td></tr>
</table></td></tr></table></body></html>`
	return subject, tx.String(), htmlBody
}

// sendBookingEmails envia o email de confirmação ao cliente (se tiver email) e uma cópia à Vaago.
// É idempotente por marcação/versão: reexecuções do job só repetem o que falhou.
func sendBookingEmails(ctx context.Context, pool *pgxpool.Pool, m *mailer.Mailer, notifyTo, baseDomain string, logger *slog.Logger,
	tenantID, bookingID uuid.UUID, expectedVersion int, eventType string) error {
	if pool == nil || !m.Enabled() {
		logger.Info("SMTP não configurado; envio de email ignorado", "booking_id", bookingID)
		return nil
	}

	var b EmailBooking
	var status, tz string
	var version int
	var email, tPhone, tEmail *string
	err := pool.QueryRow(ctx, `
		SELECT bk.status::text, bk.version, bk.starts_at, bk.reference_code, bk.total_price_cents,
		       p.name, t.name, t.slug, t.timezone, t.phone_e164, t.email,
		       COALESCE((SELECT primary_color FROM tenant_branding WHERE tenant_id = t.id LIMIT 1), '#142C24'),
		       c.full_name, c.phone_e164, c.email
		FROM bookings bk
		JOIN professionals p ON p.tenant_id = bk.tenant_id AND p.id = bk.professional_id
		JOIN tenants t ON t.id = bk.tenant_id
		JOIN customers c ON c.tenant_id = bk.tenant_id AND c.id = bk.customer_id
		WHERE bk.tenant_id = $1 AND bk.id = $2
	`, tenantID, bookingID).Scan(&status, &version, &b.StartsAt, &b.Ref, &b.TotalCents, &b.Professional, &b.Tenant, &b.Slug, &tz, &tPhone, &tEmail, &b.Color, &b.Customer, &b.Phone, &email)
	if err != nil {
		logger.Warn("email: marcação não encontrada", "booking_id", bookingID, "error", err)
		return nil
	}
	if version != expectedVersion {
		return nil
	}
	if isShopCancellation(eventType) {
		if status != "cancelled" {
			return nil
		}
	} else if status != "confirmed" && status != "checked_in" {
		return nil
	}
	if email != nil {
		b.Email = strings.TrimSpace(*email)
	}
	if time.Now().After(b.StartsAt) {
		return nil
	}
	if tPhone != nil {
		b.TenantPhone = *tPhone
	}
	if tEmail != nil {
		b.TenantEmail = strings.TrimSpace(*tEmail)
	}
	if baseDomain != "" && baseDomain != "localhost" {
		b.SiteURL = "https://" + b.Slug + "." + baseDomain
	}
	rows, err := pool.Query(ctx, `SELECT service_name_snapshot, duration_minutes_snapshot, price_cents_snapshot FROM booking_services WHERE tenant_id = $1 AND booking_id = $2 ORDER BY service_name_snapshot`, tenantID, bookingID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var s EmailService
		if err := rows.Scan(&s.Name, &s.Minutes, &s.PriceCents); err != nil {
			rows.Close()
			return err
		}
		b.Services = append(b.Services, s)
	}
	rows.Close()

	loc, lerr := time.LoadLocation(tz)
	if lerr != nil {
		loc = time.UTC
	}

	var errs []error
	send := func(kind string, msg mailer.Message) {
		key := fmt.Sprintf("email:%s:%d:%s:%s", bookingID, expectedVersion, eventType, kind)
		var id uuid.UUID
		err := pool.QueryRow(ctx, `
			INSERT INTO notification_events (tenant_id, booking_id, booking_version, event_type, idempotency_key, status, expires_at)
			VALUES ($1, $2, $3, $4, $5, 'processing', $6)
			ON CONFLICT (idempotency_key) DO UPDATE SET status = 'processing', updated_at = now()
			WHERE notification_events.status = 'failed'
			   OR (notification_events.status = 'processing' AND notification_events.updated_at < now() - interval '2 minutes')
			RETURNING id`, tenantID, bookingID, expectedVersion, "email_"+eventType+"_"+kind, key, b.StartsAt).Scan(&id)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				errs = append(errs, err)
			}
			return // já enviado (ou em curso)
		}
		if err := m.Send(ctx, msg); err != nil {
			if mailer.IsRecipientRejected(err) {
				// Endereço recusado de forma definitiva: não é um erro do job, por isso não volta a ser tentado.
				_, _ = pool.Exec(ctx, `UPDATE notification_events SET status = 'expired', updated_at = now() WHERE id = $1`, id)
				logger.Warn("email: destinatário recusado, sem nova tentativa", "kind", kind, "booking_id", bookingID, "error", err)
				return
			}
			_, _ = pool.Exec(ctx, `UPDATE notification_events SET status = 'failed', updated_at = now() WHERE id = $1`, id)
			logger.Warn("email: falha no envio", "kind", kind, "booking_id", bookingID, "error", err)
			errs = append(errs, err)
			return
		}
		// 'accepted_by_push_service' é o estado "aceite pelo fornecedor" partilhado por todos os canais.
		_, _ = pool.Exec(ctx, `UPDATE notification_events SET status = 'accepted_by_push_service', updated_at = now() WHERE id = $1`, id)
		logger.Info("email enviado", "kind", kind, "booking_id", bookingID)
	}

	isReminder := strings.HasPrefix(eventType, "reminder_")
	if isShopCancellation(eventType) {
		// Só o cliente é avisado; não há cópia interna.
		if b.Email != "" {
			s, t, h := CancellationEmail(b, loc, eventType == EventDeclined)
			send("customer", mailer.Message{To: b.Email, Subject: s, Text: t, HTML: h, ReplyTo: b.TenantEmail})
		}
		return errors.Join(errs...)
	}
	if b.Email != "" {
		var s, t, h string
		if isReminder {
			s, t, h = ReminderEmail(b, loc, eventType)
		} else {
			s, t, h = CustomerEmail(b, loc)
		}
		send("customer", mailer.Message{To: b.Email, Subject: s, Text: t, HTML: h, ReplyTo: b.TenantEmail})
	}
	if notifyTo != "" && !isReminder {
		s, t, h := InternalEmail(b, loc)
		send("vaago", mailer.Message{To: notifyTo, Subject: s, Text: t, HTML: h})
	}
	return errors.Join(errs...)
}
