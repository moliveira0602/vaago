package inbox

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/security"
)

// NotifyCustomerArgs: avisar o cliente (e-mail e push) de uma mensagem da barbearia.
type NotifyCustomerArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	MessageID      uuid.UUID `json:"message_id"`
}

func (NotifyCustomerArgs) Kind() string { return "inbox_customer_notice" }
func (NotifyCustomerArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 6}
}

type Pusher interface {
	IsConfigured() bool
	SendToSubscription(ctx context.Context, subscriptionID uuid.UUID, endpoint, p256dh, auth string, payload push.Payload, ttlSeconds int) (int, error)
}

type Mailer interface {
	Enabled() bool
	Send(ctx context.Context, msg mailer.Message) error
}

type Notifier struct {
	Pool       *pgxpool.Pool
	Push       Pusher
	Mail       Mailer
	Logger     *slog.Logger
	BaseDomain string
}

type NotifyCustomerWorker struct {
	river.WorkerDefaults[NotifyCustomerArgs]
	N *Notifier
}

func (w *NotifyCustomerWorker) Work(ctx context.Context, job *river.Job[NotifyCustomerArgs]) error {
	return w.N.NotifyCustomer(ctx, job.Args.TenantID, job.Args.ConversationID, job.Args.MessageID)
}

func (n *Notifier) siteURL(slug string) string {
	if n.BaseDomain == "" || n.BaseDomain == "localhost" {
		return "http://localhost:3000"
	}
	return "https://" + slug + "." + n.BaseDomain
}

// NotifyCustomer envia o aviso. O texto da mensagem não vai no push nem no e-mail: abre-se a conversa para o ler.
func (n *Notifier) NotifyCustomer(ctx context.Context, tenantID, convID, msgID uuid.UUID) error {
	var (
		kind, sender, convKind, bookingRef, requestRef string
		bookingID                                      *uuid.UUID
		customerID                                     uuid.UUID
		unread                                         int
		name, email, tenantName, slug                  string
		erased, blocked                                bool
	)
	err := n.Pool.QueryRow(ctx, `
		SELECT m.kind, m.sender, c.kind, c.booking_id, COALESCE(b.reference_code, ''), COALESCE(c.reference_code, ''),
		       c.customer_id, c.customer_unread, cu.full_name, COALESCE(cu.email, ''), cu.erased_at IS NOT NULL, cu.messaging_blocked,
		       t.name, t.slug
		FROM messages m
		JOIN conversations c ON c.id = m.conversation_id AND c.tenant_id = m.tenant_id
		JOIN customers cu ON cu.tenant_id = c.tenant_id AND cu.id = c.customer_id
		JOIN tenants t ON t.id = c.tenant_id
		LEFT JOIN bookings b ON b.tenant_id = c.tenant_id AND b.id = c.booking_id
		WHERE m.tenant_id = $1 AND m.id = $2 AND c.id = $3`, tenantID, msgID, convID).
		Scan(&kind, &sender, &convKind, &bookingID, &bookingRef, &requestRef, &customerID, &unread, &name, &email, &erased, &blocked, &tenantName, &slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // conversa ou mensagem apagadas (ex.: eliminação de dados do cliente)
	}
	if err != nil {
		return err
	}
	if sender != "staff" || erased {
		return nil
	}

	what := "uma mensagem"
	if kind == "proposal" {
		what = "horários propostos para o teu pedido"
	}
	title := tenantName
	pushBody := "Tens " + what + "."
	ref := requestRef
	if ref == "" {
		ref = bookingRef
	}

	var errs []error
	if err := n.deliver(ctx, tenantID, msgID, "push", func() (string, string, string) {
		return n.sendPush(ctx, tenantID, customerID, push.Payload{Title: title, Body: pushBody, Tag: "inbox-" + convID.String(), URL: "/?c=" + ref})
	}); err != nil {
		errs = append(errs, err)
	}
	// E-mail: só na primeira mensagem por ler, para não encher a caixa de quem ainda não abriu a conversa.
	if email != "" && unread <= 1 {
		if err := n.deliver(ctx, tenantID, msgID, "email", func() (string, string, string) {
			return n.sendEmail(ctx, tenantID, convID, convKind, bookingID, ref, slug, tenantName, name, email, what)
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (n *Notifier) deliver(ctx context.Context, tenantID, msgID uuid.UUID, channel string, send func() (status, skip, failure string)) error {
	key := fmt.Sprintf("inbox:%s:%s", msgID, channel)
	var id uuid.UUID
	err := n.Pool.QueryRow(ctx, `INSERT INTO inbox_deliveries (tenant_id, message_id, channel, idempotency_key)
		VALUES ($1, $2, $3, $4) ON CONFLICT (idempotency_key) DO NOTHING RETURNING id`, tenantID, msgID, channel, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		if err := n.Pool.QueryRow(ctx, `SELECT id, status FROM inbox_deliveries WHERE idempotency_key = $1`, key).Scan(&id, &status); err != nil {
			return err
		}
		if status == "sent" || status == "skipped" {
			return nil
		}
	} else if err != nil {
		return err
	}
	if _, err := n.Pool.Exec(ctx, `UPDATE inbox_deliveries SET attempts = attempts + 1, updated_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	status, skip, failure := send()
	_, uerr := n.Pool.Exec(ctx, `UPDATE inbox_deliveries SET status = $2, skip_reason = NULLIF($3, ''), last_error = NULLIF($4, ''), updated_at = now(),
		sent_at = CASE WHEN $2 = 'sent' THEN now() ELSE sent_at END WHERE id = $1`, id, status, skip, failure)
	if status == "failed" {
		n.Logger.Warn("aviso ao cliente falhou", "channel", channel, "error", failure)
		return errors.Join(errors.New(failure), uerr)
	}
	return uerr
}

func (n *Notifier) sendPush(ctx context.Context, tenantID, customerID uuid.UUID, p push.Payload) (status, skip, failure string) {
	if n.Push == nil || !n.Push.IsConfigured() {
		return "skipped", "push não configurado (VAPID)", ""
	}
	rows, err := n.Pool.Query(ctx, `
		SELECT ps.id, ps.endpoint, ps.p256dh_key, ps.auth_key
		FROM push_subscriptions ps JOIN devices dv ON dv.tenant_id = ps.tenant_id AND dv.id = ps.device_id
		WHERE ps.tenant_id = $1 AND dv.customer_id = $2 AND ps.is_active`, tenantID, customerID)
	if err != nil {
		return "failed", "", err.Error()
	}
	type sub struct {
		id                   uuid.UUID
		endpoint, p256, auth string
	}
	var subs []sub
	for rows.Next() {
		var s sub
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
	accepted := 0
	var temp []string
	for _, s := range subs {
		code, err := n.Push.SendToSubscription(ctx, s.id, s.endpoint, s.p256, s.auth, p, 86400)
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

// openLink cria um acesso novo para o link do e-mail (só o hash fica guardado) e devolve o link completo.
func (n *Notifier) openLink(ctx context.Context, tenantID, convID uuid.UUID, convKind string, bookingID *uuid.UUID, ref, slug string) (string, error) {
	raw, hash, err := security.GenerateToken(32)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(ref, "PD-") {
		_, err = n.Pool.Exec(ctx, `INSERT INTO conversation_tokens (tenant_id, conversation_id, token_hash, expires_at) VALUES ($1, $2, $3, $4)`,
			tenantID, convID, hash, time.Now().Add(tokenTTL))
	} else if bookingID != nil {
		_, err = n.Pool.Exec(ctx, `INSERT INTO booking_access_tokens (tenant_id, booking_id, token_hash, expires_at) VALUES ($1, $2, $3, $4)`,
			tenantID, *bookingID, hash, time.Now().Add(30*24*time.Hour))
	} else {
		return "", errors.New("conversa sem acesso")
	}
	if err != nil {
		return "", err
	}
	return n.siteURL(slug) + "/?c=" + ref + "&t=" + raw, nil
}

func (n *Notifier) sendEmail(ctx context.Context, tenantID, convID uuid.UUID, convKind string, bookingID *uuid.UUID, ref, slug, tenantName, customer, to, what string) (status, skip, failure string) {
	if n.Mail == nil || !n.Mail.Enabled() {
		return "skipped", "SMTP não configurado", ""
	}
	link, err := n.openLink(ctx, tenantID, convID, convKind, bookingID, ref, slug)
	if err != nil {
		return "failed", "", err.Error()
	}
	heading := tenantName + " respondeu-te"
	line := "Olá " + firstName(customer) + ", tens " + what + " de " + tenantName + "."
	text := heading + "\n\n" + line + "\n\nAbrir a conversa: " + link + "\n\nRecebes este e-mail porque contactaste a barbearia através da Vaago.\n"
	var hb strings.Builder
	hb.WriteString(`<!doctype html><html lang="pt-PT"><body style="margin:0;background:#F7F7F2;font-family:'Plus Jakarta Sans',-apple-system,Segoe UI,sans-serif;color:#142C24">`)
	hb.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 12px">`)
	hb.WriteString(`<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#fff;border-radius:18px;overflow:hidden">`)
	hb.WriteString(`<tr><td style="background:#142C24;color:#D6FA53;padding:20px 28px;font-size:20px;font-weight:800">` + html.EscapeString(tenantName) + `</td></tr>`)
	hb.WriteString(`<tr><td style="padding:26px 28px 8px"><h1 style="margin:0;font-size:21px;line-height:1.25">` + html.EscapeString(heading) + `</h1></td></tr>`)
	hb.WriteString(`<tr><td style="padding:8px 28px 4px;font-size:15px;line-height:1.55;color:#2c4137"><p style="margin:0 0 10px">` + html.EscapeString(line) + `</p></td></tr>`)
	hb.WriteString(`<tr><td style="padding:12px 28px 24px"><a href="` + html.EscapeString(link) + `" style="display:inline-block;background:#142C24;color:#F7F7F2;text-decoration:none;font-weight:700;padding:13px 22px;border-radius:999px">Abrir a conversa</a></td></tr>`)
	hb.WriteString(`<tr><td style="padding:14px 28px 22px;border-top:1px solid #e3e8e1;font-size:12px;color:#5d6f66">Recebes este e-mail porque contactaste a barbearia através da Vaago.</td></tr>`)
	hb.WriteString(`</table></td></tr></table></body></html>`)
	msg := mailer.Message{To: to, Subject: heading, Text: text, HTML: hb.String()}
	if err := n.Mail.Send(ctx, msg); err != nil {
		if mailer.IsRecipientRejected(err) {
			return "skipped", "e-mail recusado pelo servidor: " + err.Error(), ""
		}
		return "failed", "", err.Error()
	}
	return "sent", "", ""
}

func firstName(full string) string {
	f := strings.Fields(full)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
