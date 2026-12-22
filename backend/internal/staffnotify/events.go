package staffnotify

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/mailer"
)

const (
	EventBookingCreated      = "booking_created"
	EventBookingCancelled    = "booking_cancelled"
	EventBookingRescheduled  = "booking_rescheduled"
	EventScheduleChanged     = "schedule_changed"
	EventSubscriptionChanged = "subscription_changed"
	EventTrialEnding         = "trial_ending"
	EventTrialExpired        = "trial_expired"
	EventInboxMessage        = "inbox_message"
)

// Notifier constrói as mensagens e entrega-as. BaseDomain e SupportEmail vêm da configuração.
type Notifier struct {
	D            *Deliverer
	BaseDomain   string // ex.: vaago.online
	SupportEmail string // opcional: só aparece nos e-mails se estiver configurado
}

func (n *Notifier) appURL() string {
	if n.BaseDomain == "" || n.BaseDomain == "localhost" {
		return "http://localhost:3001/"
	}
	return "https://app." + n.BaseDomain + "/"
}

var (
	weekdaysShort = []string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
	monthsShort   = []string{"", "jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
)

func whenShort(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	return fmt.Sprintf("%s, %d %s às %s", weekdaysShort[t.Weekday()], t.Day(), monthsShort[t.Month()], t.Format("15:04"))
}

func loadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// staffMail devolve o e-mail simples (texto + HTML) usado em todos os avisos à equipa.
func (n *Notifier) staffMail(subject, heading string, lines []string, ctaLabel, ctaURL string) mailer.Message {
	var tx, hb strings.Builder
	tx.WriteString(heading + "\n\n")
	for _, l := range lines {
		tx.WriteString(l + "\n")
	}
	if ctaURL != "" {
		tx.WriteString("\n" + ctaLabel + ": " + ctaURL + "\n")
	}
	if n.SupportEmail != "" {
		tx.WriteString("\nPrecisas de ajuda? Escreve para " + n.SupportEmail + ".\n")
	}
	tx.WriteString("\nRecebes este aviso porque fazes parte da equipa na Vaago. Podes escolher o que receber na aba Mais da app de gestão.\n")

	hb.WriteString(`<!doctype html><html lang="pt-PT"><body style="margin:0;background:#F7F7F2;font-family:'Plus Jakarta Sans',-apple-system,Segoe UI,sans-serif;color:#142C24">`)
	hb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 12px">`)
	hb.WriteString(`<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#fff;border-radius:18px;overflow:hidden">`)
	hb.WriteString(`<tr><td style="background:#142C24;color:#D6FA53;padding:20px 28px;font-size:20px;font-weight:800">vaago</td></tr>`)
	hb.WriteString(`<tr><td style="padding:26px 28px 8px"><h1 style="margin:0;font-size:21px;line-height:1.25">` + html.EscapeString(heading) + `</h1></td></tr>`)
	hb.WriteString(`<tr><td style="padding:8px 28px 4px;font-size:15px;line-height:1.55;color:#2c4137">`)
	for _, l := range lines {
		hb.WriteString(`<p style="margin:0 0 10px">` + html.EscapeString(l) + `</p>`)
	}
	hb.WriteString(`</td></tr>`)
	if ctaURL != "" {
		hb.WriteString(`<tr><td style="padding:12px 28px 24px"><a href="` + html.EscapeString(ctaURL) + `" style="display:inline-block;background:#142C24;color:#F7F7F2;text-decoration:none;font-weight:700;padding:13px 22px;border-radius:999px">` + html.EscapeString(ctaLabel) + `</a></td></tr>`)
	}
	foot := `Recebes este aviso porque fazes parte da equipa na Vaago. Podes escolher o que receber na aba Mais da app de gestão.`
	if n.SupportEmail != "" {
		foot += ` Ajuda: ` + html.EscapeString(n.SupportEmail) + `.`
	}
	hb.WriteString(`<tr><td style="padding:14px 28px 22px;border-top:1px solid #e3e8e1;font-size:12px;color:#5d6f66">` + foot + `</td></tr>`)
	hb.WriteString(`</table></td></tr></table></body></html>`)
	return mailer.Message{Subject: subject, Text: tx.String(), HTML: hb.String(), ReplyTo: n.SupportEmail}
}

type bookingInfo struct {
	Status       string
	Version      int
	StartsAt     time.Time
	ProfID       uuid.UUID
	Professional string
	Customer     string
	Tenant       string
	TZ           string
	Services     []string
}

func (n *Notifier) loadBooking(ctx context.Context, tenantID, bookingID uuid.UUID) (*bookingInfo, error) {
	var b bookingInfo
	err := n.D.Pool.QueryRow(ctx, `
		SELECT bk.status::text, bk.version, bk.starts_at, bk.professional_id, p.name, c.full_name, t.name, t.timezone
		FROM bookings bk
		JOIN professionals p ON p.tenant_id = bk.tenant_id AND p.id = bk.professional_id
		JOIN customers c ON c.tenant_id = bk.tenant_id AND c.id = bk.customer_id
		JOIN tenants t ON t.id = bk.tenant_id
		WHERE bk.tenant_id = $1 AND bk.id = $2`, tenantID, bookingID).
		Scan(&b.Status, &b.Version, &b.StartsAt, &b.ProfID, &b.Professional, &b.Customer, &b.Tenant, &b.TZ)
	if err != nil {
		return nil, err
	}
	rows, err := n.D.Pool.Query(ctx, `SELECT service_name_snapshot FROM booking_services WHERE tenant_id = $1 AND booking_id = $2 ORDER BY service_name_snapshot`, tenantID, bookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		b.Services = append(b.Services, s)
	}
	return &b, rows.Err()
}

// BookingEvent avisa a equipa de uma marcação criada, cancelada ou reagendada pelo cliente.
func (n *Notifier) BookingEvent(ctx context.Context, tenantID, bookingID uuid.UUID, version int, event string) error {
	b, err := n.loadBooking(ctx, tenantID, bookingID)
	if errors.Is(err, pgx.ErrNoRows) {
		n.D.Logger.Info("aviso à equipa ignorado: marcação inexistente", "booking_id", bookingID)
		return nil
	}
	if err != nil {
		return err
	}
	// Estado atual manda: não avisar de algo que já deixou de ser verdade.
	switch event {
	case EventBookingCreated:
		if b.Status == "cancelled" {
			return nil
		}
	case EventBookingCancelled:
		if b.Status != "cancelled" {
			return nil
		}
	case EventBookingRescheduled:
		if b.Version != version || b.Status == "cancelled" {
			return nil
		}
	default:
		return fmt.Errorf("evento desconhecido: %s", event)
	}
	recipients, err := Recipients(ctx, n.D.Pool, tenantID, &b.ProfID, false, nil)
	if err != nil {
		return err
	}
	loc := loadLocation(b.TZ)
	when := whenShort(b.StartsAt, loc)
	what := strings.Join(b.Services, " + ")
	if what == "" {
		what = "Marcação"
	}
	detail := fmt.Sprintf("%s · %s · %s com %s", b.Customer, what, when, b.Professional)

	var title, heading string
	switch event {
	case EventBookingCreated:
		title, heading = "Nova marcação", "Tens uma nova marcação"
		if b.Status == "pending" {
			title, heading = "Novo pedido de marcação", "Tens um pedido de marcação por aceitar"
			detail += ". Por aceitar."
		}
	case EventBookingCancelled:
		title, heading = "Marcação cancelada", "Um cliente cancelou a marcação"
	case EventBookingRescheduled:
		title, heading = "Marcação reagendada", "Um cliente reagendou a marcação"
	}
	id := bookingID
	msg := Message{
		Category: CategoryTransactional, Kind: KindBookings, Event: event, BookingID: &id,
		Title: title, Body: detail, URL: "/", Tag: "booking-" + bookingID.String(), TTL: 3600,
		Email: n.staffMail(title+" · "+b.Tenant, heading, []string{detail}, "Abrir a agenda", n.appURL()),
	}
	return n.D.Deliver(ctx, tenantID, fmt.Sprintf("%s:%s:v%d", event, bookingID, version), msg, recipients)
}

// ScheduleChanged avisa que o horário de um profissional foi alterado (exceto quem o alterou).
func (n *Notifier) ScheduleChanged(ctx context.Context, tenantID, professionalID uuid.UUID, actor *uuid.UUID, detail, key string) error {
	var profName, tenantName string
	err := n.D.Pool.QueryRow(ctx, `SELECT p.name, t.name FROM professionals p JOIN tenants t ON t.id = p.tenant_id WHERE p.tenant_id = $1 AND p.id = $2`, tenantID, professionalID).Scan(&profName, &tenantName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	by := "a equipa"
	if actor != nil {
		var name string
		if n.D.Pool.QueryRow(ctx, `SELECT full_name FROM users WHERE id = $1`, *actor).Scan(&name) == nil && name != "" {
			by = name
		}
	}
	recipients, err := Recipients(ctx, n.D.Pool, tenantID, &professionalID, false, actor)
	if err != nil {
		return err
	}
	what := "O horário semanal de " + profName + " foi alterado por " + by + "."
	if detail == "exception" {
		what = "Foi alterada uma exceção ao horário de " + profName + " (folga ou horário especial) por " + by + "."
	}
	title := "Horário atualizado"
	msg := Message{
		Category: CategoryTransactional, Kind: KindBookings, Event: EventScheduleChanged,
		Title: title, Body: what, URL: "/", Tag: "schedule-" + professionalID.String(), TTL: 3600,
		Email: n.staffMail(title+" · "+tenantName, title, []string{what, "Confirma na app se a disponibilidade para marcações está como esperas."}, "Abrir a gestão", n.appURL()),
	}
	return n.D.Deliver(ctx, tenantID, EventScheduleChanged+":"+key, msg, recipients)
}

// SubscriptionChanged avisa o dono de que o plano ou o estado da subscrição mudou (e-mail).
func (n *Notifier) SubscriptionChanged(ctx context.Context, tenantID uuid.UUID, key string) error {
	var tenantName, plan, status string
	var trialEnds *time.Time
	err := n.D.Pool.QueryRow(ctx, `
		SELECT t.name, p.name, s.status, s.trial_ends_at
		FROM tenant_subscriptions s JOIN plans p ON p.key = s.plan_key JOIN tenants t ON t.id = s.tenant_id
		WHERE s.tenant_id = $1`, tenantID).Scan(&tenantName, &plan, &status, &trialEnds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	labels := map[string]string{"trialing": "em experimentação", "active": "ativa", "past_due": "com pagamento em atraso", "cancelled": "cancelada"}
	line := fmt.Sprintf("Plano %s, %s.", plan, labels[status])
	if status == "trialing" && trialEnds != nil {
		line = fmt.Sprintf("Plano %s, em experimentação até %d de %s de %d.", plan, trialEnds.Day(), monthsLong[trialEnds.Month()], trialEnds.Year())
	}
	recipients, err := Recipients(ctx, n.D.Pool, tenantID, nil, true, nil)
	if err != nil {
		return err
	}
	title := "A tua subscrição foi atualizada"
	msg := Message{
		Category: CategoryTransactional, Kind: KindAccount, Event: EventSubscriptionChanged, Title: title, Body: line,
		Email: n.staffMail(title+" · "+tenantName, title, []string{line}, "Abrir a gestão", n.appURL()),
	}
	return n.D.Deliver(ctx, tenantID, EventSubscriptionChanged+":"+key, msg, recipients)
}

var monthsLong = []string{"", "janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}

// CheckTrials avisa os donos quando o período experimental está a acabar (nos últimos 3 dias) ou acabou há pouco.
// É idempotente: cada fase só sai uma vez por período experimental, mesmo que corra de hora a hora.
func (n *Notifier) CheckTrials(ctx context.Context, now time.Time) error {
	rows, err := n.D.Pool.Query(ctx, `
		SELECT s.tenant_id, t.name, s.trial_ends_at
		FROM tenant_subscriptions s JOIN tenants t ON t.id = s.tenant_id
		WHERE s.status = 'trialing' AND s.trial_ends_at IS NOT NULL AND t.status IN ('active', 'onboarding')
		  AND s.trial_ends_at < $1::timestamptz + interval '3 days'
		  AND s.trial_ends_at > $1::timestamptz - interval '3 days'`, now)
	if err != nil {
		return err
	}
	type trial struct {
		tenant uuid.UUID
		name   string
		ends   time.Time
	}
	var list []trial
	for rows.Next() {
		var t trial
		if err := rows.Scan(&t.tenant, &t.name, &t.ends); err != nil {
			rows.Close()
			return err
		}
		list = append(list, t)
	}
	rows.Close()

	var errs []error
	for _, t := range list {
		remaining := t.ends.Sub(now)
		var phase, title, line string
		switch {
		case remaining <= 0:
			phase, title = "expired", "O teu período experimental terminou"
			line = "Não bloqueámos nada nem apagámos dados. Escolhe o plano que queres manter para continuares com tudo ativo."
		case remaining <= 24*time.Hour:
			phase, title = "1d", "O teu período experimental termina amanhã"
			line = "Escolhe o plano que queres manter para continuares com tudo ativo."
		default:
			days := int((remaining + 24*time.Hour - 1) / (24 * time.Hour))
			phase, title = "3d", fmt.Sprintf("O teu período experimental termina em %d dias", days)
			line = "Ainda vais a tempo de escolher o plano que queres manter."
		}
		event := EventTrialEnding
		if phase == "expired" {
			event = EventTrialExpired
		}
		recipients, err := Recipients(ctx, n.D.Pool, t.tenant, nil, true, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		lines := []string{t.name + ": " + line}
		msg := Message{
			Category: CategoryTransactional, Kind: KindAccount, Event: event, Title: title, Body: line,
			Email: n.staffMail(title, title, lines, "Abrir a gestão", n.appURL()),
		}
		key := fmt.Sprintf("trial:%s:%s:%d", t.tenant, phase, t.ends.Unix())
		if err := n.D.Deliver(ctx, t.tenant, key, msg, recipients); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// MessageEvent avisa a equipa de um pedido de horário ou de uma mensagem de um cliente.
// O barbeiro só é avisado das conversas que lhe dizem respeito.
func (n *Notifier) MessageEvent(ctx context.Context, tenantID, convID, msgID uuid.UUID) error {
	var (
		sender, kind, body, convKind, customer, tenant string
		unread                                         int
		profID                                         *uuid.UUID
		services                                       []string
	)
	err := n.D.Pool.QueryRow(ctx, `
		SELECT m.sender, m.kind, m.body, c.kind, c.staff_unread, COALESCE(b.professional_id, c.professional_id),
		       cu.full_name, t.name,
		       COALESCE((SELECT array_agg(sv.name ORDER BY sv.name) FROM services sv WHERE sv.tenant_id = c.tenant_id AND sv.id = ANY(c.service_ids)), '{}')
		FROM messages m
		JOIN conversations c ON c.id = m.conversation_id AND c.tenant_id = m.tenant_id
		JOIN customers cu ON cu.tenant_id = c.tenant_id AND cu.id = c.customer_id
		JOIN tenants t ON t.id = c.tenant_id
		LEFT JOIN bookings b ON b.tenant_id = c.tenant_id AND b.id = c.booking_id
		WHERE m.tenant_id = $1 AND m.id = $2 AND c.id = $3`, tenantID, msgID, convID).
		Scan(&sender, &kind, &body, &convKind, &unread, &profID, &customer, &tenant, &services)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // apagada entretanto
	}
	if err != nil {
		return err
	}
	if sender != "customer" {
		return nil
	}
	recipients, err := Recipients(ctx, n.D.Pool, tenantID, profID, false, nil)
	if err != nil {
		return err
	}
	var title, heading, detail string
	switch kind {
	case "request":
		what := strings.Join(services, " + ")
		if what == "" {
			what = "marcação"
		}
		title, heading = "Pedido de horário", "Tens um pedido de horário"
		detail = customer + " · " + what
	case "quick":
		title, heading = "Aviso de cliente", customer+" enviou um aviso"
		detail = customer + ": " + body
	default:
		title, heading = "Nova mensagem", customer+" enviou-te uma mensagem"
		r := []rune(strings.Join(strings.Fields(body), " "))
		if len(r) > 140 {
			r = append(r[:139], '…')
		}
		detail = customer + ": " + string(r)
	}
	msg := Message{
		Category: CategoryTransactional, Kind: KindBookings, Event: EventInboxMessage,
		Title: title, Body: detail, URL: "/", Tag: "inbox-" + convID.String(), TTL: 3600,
		// E-mail só no pedido de horário e na primeira mensagem por ler: as seguintes só fazem push.
		NoEmail: kind != "request" && unread > 1,
		Email:   n.staffMail(title+" · "+tenant, heading, []string{detail}, "Abrir as mensagens", n.appURL()),
	}
	return n.D.Deliver(ctx, tenantID, "inbox:"+msgID.String(), msg, recipients)
}
