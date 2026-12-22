package bookings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
)

type BookingConfirmationArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	BookingID      uuid.UUID `json:"booking_id"`
	BookingVersion int       `json:"booking_version"`
	EventType      string    `json:"event_type,omitempty"`
}

func (BookingConfirmationArgs) Kind() string { return "booking_confirmation" }

type BookingReminderArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	BookingID      uuid.UUID `json:"booking_id"`
	BookingVersion int       `json:"booking_version"`
	ReminderType   string    `json:"reminder_type"` // "24h" | "1h"
}

func (BookingReminderArgs) Kind() string { return "booking_reminder" }

type BookingConfirmationWorker struct {
	river.WorkerDefaults[BookingConfirmationArgs]
	Pool    *pgxpool.Pool
	Gateway *push.Gateway
	Logger  *slog.Logger
	// Email: confirmação ao cliente e cópia à Vaago (opcional; ignorado sem SMTP configurado).
	Mailer      *mailer.Mailer
	NotifyEmail string
	BaseDomain  string // ex.: vaago.online (para as ligações para o site da barbearia)
}

func (w *BookingConfirmationWorker) Work(ctx context.Context, job *river.Job[BookingConfirmationArgs]) error {
	eventType := job.Args.EventType
	if eventType == "" {
		eventType = "booking_confirmed"
	}
	var emailErr error
	if eventType == "booking_confirmed" || isShopCancellation(eventType) {
		emailErr = sendBookingEmails(ctx, w.Pool, w.Mailer, w.NotifyEmail, w.BaseDomain, w.Logger,
			job.Args.TenantID, job.Args.BookingID, job.Args.BookingVersion, eventType)
	}
	pushErr := dispatchBookingPush(ctx, w.Pool, w.Gateway, w.Logger,
		job.Args.TenantID, job.Args.BookingID, job.Args.BookingVersion, eventType, 3600,
	)
	return errors.Join(emailErr, pushErr)
}

type BookingReminderWorker struct {
	river.WorkerDefaults[BookingReminderArgs]
	Pool       *pgxpool.Pool
	Gateway    *push.Gateway
	Logger     *slog.Logger
	Mailer     *mailer.Mailer // lembrete por email ao cliente (opcional)
	BaseDomain string
}

func (w *BookingReminderWorker) Work(ctx context.Context, job *river.Job[BookingReminderArgs]) error {
	eventType := "reminder_" + job.Args.ReminderType
	emailErr := sendBookingEmails(ctx, w.Pool, w.Mailer, "", w.BaseDomain, w.Logger,
		job.Args.TenantID, job.Args.BookingID, job.Args.BookingVersion, eventType)
	pushErr := dispatchBookingPush(ctx, w.Pool, w.Gateway, w.Logger,
		job.Args.TenantID, job.Args.BookingID, job.Args.BookingVersion, eventType, 1800,
	)
	return errors.Join(emailErr, pushErr)
}

func dispatchBookingPush(
	ctx context.Context,
	pool *pgxpool.Pool,
	gateway *push.Gateway,
	logger *slog.Logger,
	tenantID, bookingID uuid.UUID,
	expectedVersion int,
	eventType string,
	ttlSeconds int,
) error {
	if pool == nil {
		return nil
	}

	var status string
	var currentVersion int
	var startsAt time.Time
	var customerID uuid.UUID
	var profName, tenantName, timezone, refCode string

	err := pool.QueryRow(ctx, `
		SELECT b.status::text, b.version, b.starts_at, b.customer_id, b.reference_code,
		       p.name, t.name, t.timezone
		FROM bookings b
		JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
		JOIN tenants t ON t.id = b.tenant_id
		WHERE b.tenant_id = $1 AND b.id = $2
	`, tenantID, bookingID).Scan(&status, &currentVersion, &startsAt, &customerID, &refCode, &profName, &tenantName, &timezone)
	if err != nil {
		logger.Warn("marcação não encontrada para notificação", "booking_id", bookingID, "error", err)
		return nil
	}

	// Validar estado atual e versão (evitar lembretes obsoletos após cancelamento/reagendamento)
	wantStatus := status == "confirmed" || status == "checked_in"
	if isShopCancellation(eventType) {
		wantStatus = status == "cancelled"
	}
	if currentVersion != expectedVersion || !wantStatus {
		logger.Info("job de notificação ignorado (estado/versão obsoletos)",
			"booking_id", bookingID, "status", status, "expected_v", expectedVersion, "current_v", currentVersion)
		return nil
	}

	// TTL: não enviar lembrete se o horário já passou
	if time.Now().UTC().After(startsAt) {
		logger.Info("notificação expirada (horário já passou)", "booking_id", bookingID)
		return nil
	}

	if gateway == nil || !gateway.IsConfigured() {
		logger.Info("VAPID não configurado; envio Web Push ignorado", "booking_id", bookingID, "event", eventType)
		return nil
	}

	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	hora := startsAt.In(loc).Format("15h04")

	var title, body string
	switch eventType {
	case EventDeclined:
		title = "Não foi possível confirmar a tua marcação"
		body = fmt.Sprintf("%s não conseguiu aceitar o pedido para as %s. Escolhe outro horário.", tenantName, hora)
	case EventCancelledByShop:
		title = "A tua marcação foi cancelada"
		body = fmt.Sprintf("%s cancelou a marcação das %s. Pedimos desculpa; podes marcar outra vez.", tenantName, hora)
	case "booking_rescheduled":
		title = "Marcação reagendada!"
		body = fmt.Sprintf("O teu novo horário é às %s com %s (%s).", hora, profName, tenantName)
	case "reminder_1h":
		title = "O teu corte é daqui a 1 hora"
		body = fmt.Sprintf("%s espera por ti às %s em %s.", profName, hora, tenantName)
	case "reminder_24h":
		title = "Lembrete da tua marcação amanhã"
		body = fmt.Sprintf("Amanhã às %s com %s (%s).", hora, profName, tenantName)
	default:
		title = "Marcação confirmada!"
		body = fmt.Sprintf("%s · %s às %s (%s).", tenantName, profName, hora, refCode)
	}

	rows, err := pool.Query(ctx, `
		SELECT ps.id, ps.endpoint, ps.p256dh_key, ps.auth_key
		FROM push_subscriptions ps
		JOIN devices d ON d.tenant_id = ps.tenant_id AND d.id = ps.device_id
		LEFT JOIN notification_preferences np ON np.tenant_id = d.tenant_id AND np.customer_id = d.customer_id
		WHERE ps.tenant_id = $1 AND d.customer_id = $2 AND ps.is_active = true
		  AND COALESCE(np.operational_push_enabled, true) = true
	`, tenantID, customerID)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var subID uuid.UUID
		var ep, p256, auth string
		if err := rows.Scan(&subID, &ep, &p256, &auth); err != nil {
			return err
		}

		idemKey := fmt.Sprintf("%s:%s:%d:%s:%s", tenantID, bookingID, expectedVersion, eventType, subID)
		var eventID uuid.UUID
		err := pool.QueryRow(ctx, `
			INSERT INTO notification_events (tenant_id, booking_id, booking_version, event_type, idempotency_key, status, expires_at)
			VALUES ($1, $2, $3, $4, $5, 'processing', $6)
			ON CONFLICT (idempotency_key) DO UPDATE
			SET status = 'processing', updated_at = now()
			WHERE notification_events.status = 'failed'
			   OR (notification_events.status = 'processing'
			       AND notification_events.updated_at < now() - interval '2 minutes')
			RETURNING id
		`, tenantID, bookingID, expectedVersion, eventType, idemKey, startsAt).Scan(&eventID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// Já aceite ou ainda em processamento noutro worker.
				continue
			}
			return err
		}

		httpStatus, sendErr := gateway.SendToSubscription(ctx, subID, ep, p256, auth, push.Payload{
			Title: title,
			Body:  body,
			Tag:   fmt.Sprintf("%s-%s", eventType, bookingID),
			URL:   "/",
		}, ttlSeconds)

		_, _ = pool.Exec(ctx, `
			INSERT INTO notification_attempts (notification_event_id, push_subscription_id, http_status)
			VALUES ($1, $2, $3)
		`, eventID, subID, httpStatus)

		if sendErr != nil {
			_, _ = pool.Exec(ctx, `UPDATE notification_events SET status = 'failed', updated_at = now() WHERE id = $1`, eventID)
			return sendErr
		}
		eventStatus := "accepted_by_push_service"
		if httpStatus == http.StatusNotFound || httpStatus == http.StatusGone {
			eventStatus = "expired"
		} else if httpStatus < 200 || httpStatus >= 300 {
			eventStatus = "failed"
		}
		_, _ = pool.Exec(ctx, `UPDATE notification_events SET status = $2::notification_status, updated_at = now() WHERE id = $1`, eventID, eventStatus)
	}

	return rows.Err()
}
