// Package staffnotify avisa a equipa da barbearia (dono, gerente, barbeiro) por Web Push e e-mail:
// nova marcação, cancelamento, reagendamento, alteração de horários, subscrição e fim do período experimental.
//
// Cada envio é uma linha em staff_notifications com chave de idempotência (evento + destinatário + canal):
// repetir um job nunca reenvia o que já saiu, e o que falhou volta a ser tentado pelo River com backoff.
package staffnotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
)

// Pusher e Mailer são as capacidades necessárias (os testes injetam versões falsas).
type Pusher interface {
	IsConfigured() bool
	SendToSubscription(ctx context.Context, subscriptionID uuid.UUID, endpoint, p256dh, auth string, payload push.Payload, ttlSeconds int) (int, error)
}

type Mailer interface {
	Enabled() bool
	Send(ctx context.Context, msg mailer.Message) error
}

const (
	CategoryTransactional = "transactional"
	CategoryMarketing     = "marketing"

	KindBookings = "bookings" // marcações e horários: push e/ou e-mail conforme as preferências
	KindAccount  = "account"  // subscrição e período experimental: e-mail ao dono
)

type Recipient struct {
	UserID uuid.UUID
	Email  string
	Name   string
	Role   string
}

// Message é o conteúdo de um aviso, igual para todos os destinatários.
type Message struct {
	Category  string
	Kind      string
	Event     string
	BookingID *uuid.UUID
	Title     string
	Body      string
	URL       string // caminho relativo aberto ao tocar na notificação
	Tag       string
	TTL       int            // segundos de validade no serviço push
	Email     mailer.Message // To é preenchido por destinatário
	NoEmail   bool           // só push (ex.: mensagens seguidas na mesma conversa)
}

type Deliverer struct {
	Pool   *pgxpool.Pool
	Push   Pusher
	Mail   Mailer
	Logger *slog.Logger
}

// Prefs são as preferências de um utilizador numa barbearia.
type Prefs struct {
	BookingsPush   bool `json:"bookingsPush"`
	BookingsEmail  bool `json:"bookingsEmail"`
	AccountEmail   bool `json:"accountEmail"`
	MarketingEmail bool `json:"marketingEmail"`
}

// DefaultPrefs: push para todos; e-mail de marcações só para dono e gerente (o barbeiro recebe push);
// e-mails da conta ligados; marketing sempre desligado.
func DefaultPrefs(role string) Prefs {
	manager := role == "owner" || role == "manager"
	return Prefs{BookingsPush: true, BookingsEmail: manager, AccountEmail: manager, MarketingEmail: false}
}

func LoadPrefs(ctx context.Context, pool *pgxpool.Pool, tenantID, userID uuid.UUID, role string) (Prefs, error) {
	var p Prefs
	err := pool.QueryRow(ctx, `SELECT bookings_push, bookings_email, account_email, marketing_email
		FROM staff_notification_prefs WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID).
		Scan(&p.BookingsPush, &p.BookingsEmail, &p.AccountEmail, &p.MarketingEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultPrefs(role), nil
	}
	return p, err
}

func SavePrefs(ctx context.Context, pool *pgxpool.Pool, tenantID, userID uuid.UUID, p Prefs) error {
	_, err := pool.Exec(ctx, `INSERT INTO staff_notification_prefs (tenant_id, user_id, bookings_push, bookings_email, account_email, marketing_email)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, user_id) DO UPDATE SET bookings_push = $3, bookings_email = $4, account_email = $5, marketing_email = $6, updated_at = now()`,
		tenantID, userID, p.BookingsPush, p.BookingsEmail, p.AccountEmail, p.MarketingEmail)
	return err
}

// wants diz quais canais o destinatário aceita para esta mensagem.
func wants(msg Message, p Prefs) (pushOn, emailOn bool) {
	if msg.Category == CategoryMarketing {
		// Marketing exige opt-in explícito e nunca usa push.
		return false, p.MarketingEmail
	}
	switch msg.Kind {
	case KindBookings:
		return p.BookingsPush, p.BookingsEmail
	case KindAccount:
		return false, p.AccountEmail
	}
	return false, false
}

// Deliver envia a mensagem a cada destinatário pelos canais escolhidos. baseKey identifica o evento
// (ex.: "booking_created:<marcação>:v1"). Devolve erro se algum envio falhou de forma recuperável,
// para o River tentar de novo; o que já foi enviado não se repete.
func (d *Deliverer) Deliver(ctx context.Context, tenantID uuid.UUID, baseKey string, msg Message, recipients []Recipient) error {
	if msg.Category == "" {
		msg.Category = CategoryTransactional
	}
	var errs []error
	for _, rc := range recipients {
		prefs, err := LoadPrefs(ctx, d.Pool, tenantID, rc.UserID, rc.Role)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		pushOn, emailOn := wants(msg, prefs)
		if pushOn {
			if err := d.deliverOne(ctx, tenantID, baseKey, msg, rc, "push"); err != nil {
				errs = append(errs, err)
			}
		}
		if emailOn && !msg.NoEmail && strings.TrimSpace(rc.Email) != "" {
			if err := d.deliverOne(ctx, tenantID, baseKey, msg, rc, "email"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (d *Deliverer) deliverOne(ctx context.Context, tenantID uuid.UUID, baseKey string, msg Message, rc Recipient, channel string) error {
	key := fmt.Sprintf("%s:%s:%s", baseKey, rc.UserID, channel)
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, `
		INSERT INTO staff_notifications (tenant_id, user_id, category, event_type, channel, booking_id, title, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (idempotency_key) DO NOTHING RETURNING id`,
		tenantID, rc.UserID, msg.Category, msg.Event, channel, msg.BookingID, msg.Title, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		if err := d.Pool.QueryRow(ctx, `SELECT id, status FROM staff_notifications WHERE idempotency_key = $1`, key).Scan(&id, &status); err != nil {
			return err
		}
		if status == "sent" || status == "skipped" {
			return nil // já tratado: o retry não repete
		}
	} else if err != nil {
		return err
	}
	if _, err := d.Pool.Exec(ctx, `UPDATE staff_notifications SET attempts = attempts + 1, updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}

	var status, skip, failure string
	switch channel {
	case "push":
		status, skip, failure = d.sendPush(ctx, tenantID, msg, rc)
	default:
		status, skip, failure = d.sendEmail(ctx, msg, rc)
	}
	_, uerr := d.Pool.Exec(ctx, `UPDATE staff_notifications
		SET status = $2, skip_reason = NULLIF($3, ''), last_error = NULLIF($4, ''), updated_at = now(),
		    sent_at = CASE WHEN $2 = 'sent' THEN now() ELSE sent_at END
		WHERE id = $1`, id, status, skip, failure)
	if status == "failed" {
		d.Logger.Warn("aviso à equipa falhou", "event", msg.Event, "channel", channel, "user", rc.UserID, "error", failure)
		return errors.Join(errors.New(failure), uerr)
	}
	return uerr
}

func (d *Deliverer) sendEmail(ctx context.Context, msg Message, rc Recipient) (status, skip, failure string) {
	if d.Mail == nil || !d.Mail.Enabled() {
		return "skipped", "SMTP não configurado", ""
	}
	m := msg.Email
	m.To = rc.Email
	if err := d.Mail.Send(ctx, m); err != nil {
		if mailer.IsRecipientRejected(err) {
			// Recusa definitiva (ex.: 550): repetir não resolve. Fica registado como ignorado, sem novas tentativas.
			return "skipped", "e-mail recusado pelo servidor: " + err.Error(), ""
		}
		return "failed", "", err.Error()
	}
	return "sent", "", ""
}

type subscription struct {
	id                   uuid.UUID
	endpoint, p256, auth string
}

func (d *Deliverer) sendPush(ctx context.Context, tenantID uuid.UUID, msg Message, rc Recipient) (status, skip, failure string) {
	if d.Push == nil || !d.Push.IsConfigured() {
		return "skipped", "push não configurado (VAPID)", ""
	}
	rows, err := d.Pool.Query(ctx, `
		SELECT ps.id, ps.endpoint, ps.p256dh_key, ps.auth_key
		FROM push_subscriptions ps
		JOIN devices dv ON dv.tenant_id = ps.tenant_id AND dv.id = ps.device_id
		WHERE ps.tenant_id = $1 AND dv.user_id = $2 AND ps.is_active`, tenantID, rc.UserID)
	if err != nil {
		return "failed", "", err.Error()
	}
	var subs []subscription
	for rows.Next() {
		var s subscription
		if err := rows.Scan(&s.id, &s.endpoint, &s.p256, &s.auth); err != nil {
			rows.Close()
			return "failed", "", err.Error()
		}
		subs = append(subs, s)
	}
	rows.Close()
	if len(subs) == 0 {
		return "skipped", "sem dispositivo com notificações ativas", ""
	}
	ttl := msg.TTL
	if ttl <= 0 {
		ttl = 3600
	}
	accepted := 0
	var temp []string
	for _, s := range subs {
		code, err := d.Push.SendToSubscription(ctx, s.id, s.endpoint, s.p256, s.auth,
			push.Payload{Title: msg.Title, Body: msg.Body, Tag: msg.Tag, URL: msg.URL}, ttl)
		switch {
		case err != nil:
			temp = append(temp, err.Error())
		case code >= 200 && code < 300:
			accepted++
		}
	}
	switch {
	case accepted > 0:
		return "sent", "", ""
	case len(temp) > 0:
		return "failed", "", strings.Join(temp, "; ")
	default:
		return "skipped", "dispositivos expirados", ""
	}
}

// Recipients: dono e gerente da barbearia, mais (opcionalmente) o utilizador do profissional indicado.
// Contas de demonstração e inativas nunca recebem avisos.
func Recipients(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, professionalID *uuid.UUID, ownersOnly bool, exclude *uuid.UUID) ([]Recipient, error) {
	roleFilter := `tm.role IN ('owner', 'manager')`
	if ownersOnly {
		roleFilter = `tm.role = 'owner'`
	}
	rows, err := pool.Query(ctx, `
		SELECT DISTINCT u.id, u.email, u.full_name, tm.role::text
		FROM tenant_memberships tm
		JOIN users u ON u.id = tm.user_id AND u.is_active AND NOT u.is_demo
		WHERE tm.tenant_id = $1 AND tm.is_active
		  AND (`+roleFilter+`
		       OR ($2::uuid IS NOT NULL AND tm.user_id = (SELECT user_id FROM professionals WHERE tenant_id = $1 AND id = $2)))
		  AND ($3::uuid IS NULL OR u.id <> $3)
		ORDER BY u.id`, tenantID, professionalID, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recipient
	for rows.Next() {
		var r Recipient
		if err := rows.Scan(&r.UserID, &r.Email, &r.Name, &r.Role); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
