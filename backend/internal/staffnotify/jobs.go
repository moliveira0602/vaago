package staffnotify

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// Os avisos têm no máximo 6 tentativas (backoff do River): depois ficam 'failed' no histórico.
const maxAttempts = 6

type BookingEventArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	BookingID      uuid.UUID `json:"booking_id"`
	BookingVersion int       `json:"booking_version"`
	Event          string    `json:"event"`
}

func (BookingEventArgs) Kind() string { return "staff_booking_event" }
func (BookingEventArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: maxAttempts}
}

// DirectArgs cobre avisos sem marcação (horário alterado, subscrição). Key é gerada ao enfileirar,
// por isso as repetições do mesmo job partilham a chave de idempotência.
type DirectArgs struct {
	TenantID       uuid.UUID  `json:"tenant_id"`
	Event          string     `json:"event"`
	Key            string     `json:"key"`
	ProfessionalID *uuid.UUID `json:"professional_id,omitempty"`
	ActorUserID    *uuid.UUID `json:"actor_user_id,omitempty"`
	Detail         string     `json:"detail,omitempty"`
}

func (DirectArgs) Kind() string { return "staff_direct_event" }
func (DirectArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: maxAttempts}
}

// MessageArgs: aviso à equipa de um pedido de horário ou de uma mensagem de cliente.
type MessageArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	MessageID      uuid.UUID `json:"message_id"`
}

func (MessageArgs) Kind() string { return "staff_message_event" }
func (MessageArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: maxAttempts}
}

// TrialCheckArgs é o job periódico (de hora a hora) que verifica os períodos experimentais.
type TrialCheckArgs struct{}

func (TrialCheckArgs) Kind() string { return "staff_trial_check" }

type BookingEventWorker struct {
	river.WorkerDefaults[BookingEventArgs]
	N *Notifier
}

func (w *BookingEventWorker) Work(ctx context.Context, job *river.Job[BookingEventArgs]) error {
	return w.N.BookingEvent(ctx, job.Args.TenantID, job.Args.BookingID, job.Args.BookingVersion, job.Args.Event)
}

type MessageEventWorker struct {
	river.WorkerDefaults[MessageArgs]
	N *Notifier
}

func (w *MessageEventWorker) Work(ctx context.Context, job *river.Job[MessageArgs]) error {
	return w.N.MessageEvent(ctx, job.Args.TenantID, job.Args.ConversationID, job.Args.MessageID)
}

type DirectWorker struct {
	river.WorkerDefaults[DirectArgs]
	N *Notifier
}

func (w *DirectWorker) Work(ctx context.Context, job *river.Job[DirectArgs]) error {
	a := job.Args
	switch a.Event {
	case EventScheduleChanged:
		if a.ProfessionalID == nil {
			return nil
		}
		return w.N.ScheduleChanged(ctx, a.TenantID, *a.ProfessionalID, a.ActorUserID, a.Detail, a.Key)
	case EventSubscriptionChanged:
		return w.N.SubscriptionChanged(ctx, a.TenantID, a.Key)
	}
	return nil
}

type TrialCheckWorker struct {
	river.WorkerDefaults[TrialCheckArgs]
	N *Notifier
}

func (w *TrialCheckWorker) Work(ctx context.Context, _ *river.Job[TrialCheckArgs]) error {
	return w.N.CheckTrials(ctx, time.Now())
}

// PeriodicJobs devolve a verificação horária dos períodos experimentais (corre também no arranque).
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return TrialCheckArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
	}
}

// Enqueuer enfileira avisos na mesma transação da alteração que os origina.
// Todos os métodos são seguros com o receptor ou o cliente a nil (ex.: testes sem River).
type Enqueuer struct{ client *river.Client[pgx.Tx] }

func NewEnqueuer(c *river.Client[pgx.Tx]) *Enqueuer { return &Enqueuer{client: c} }

func (e *Enqueuer) ready() bool { return e != nil && e.client != nil }

func (e *Enqueuer) BookingEvent(ctx context.Context, tx pgx.Tx, tenantID, bookingID uuid.UUID, version int, event string) error {
	if !e.ready() {
		return nil
	}
	_, err := e.client.InsertTx(ctx, tx, BookingEventArgs{TenantID: tenantID, BookingID: bookingID, BookingVersion: version, Event: event}, nil)
	return err
}

func (e *Enqueuer) ScheduleChanged(ctx context.Context, tx pgx.Tx, tenantID, professionalID uuid.UUID, actor *uuid.UUID, detail string) error {
	if !e.ready() {
		return nil
	}
	_, err := e.client.InsertTx(ctx, tx, DirectArgs{
		TenantID: tenantID, Event: EventScheduleChanged, Key: uuid.NewString(),
		ProfessionalID: &professionalID, ActorUserID: actor, Detail: detail,
	}, nil)
	return err
}

func (e *Enqueuer) SubscriptionChanged(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	if !e.ready() {
		return nil
	}
	_, err := e.client.InsertTx(ctx, tx, DirectArgs{TenantID: tenantID, Event: EventSubscriptionChanged, Key: uuid.NewString()}, nil)
	return err
}

func (e *Enqueuer) MessageEvent(ctx context.Context, tx pgx.Tx, tenantID, conversationID, messageID uuid.UUID) error {
	if !e.ready() {
		return nil
	}
	_, err := e.client.InsertTx(ctx, tx, MessageArgs{TenantID: tenantID, ConversationID: conversationID, MessageID: messageID}, nil)
	return err
}
