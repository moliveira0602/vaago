package bookings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/database"
	"github.com/vaggo/backend/internal/staffnotify"
	"github.com/vaggo/backend/internal/tenants"
)

type bookingFixture struct {
	tenant       tenants.Tenant
	serviceID    uuid.UUID
	professional uuid.UUID
	start        time.Time
}

func integrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbName := os.Getenv("VAGGO_TEST_DB")
	if dbName == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
	}
	if !strings.HasPrefix(dbName, "vaggo_it_") {
		t.Fatal("VAGGO_TEST_DB deve apontar para uma base isolada com prefixo vaggo_it_")
	}
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Fatal("DATABASE_URL é obrigatório nos testes PostgreSQL")
	}
	cfg, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		t.Fatalf("configuração PostgreSQL inválida: %v", err)
	}
	cfg.ConnConfig.Database = dbName
	cfg.MaxConns = 8
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("abrir base de teste: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ligar à base de teste: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newBookingFixture(t *testing.T, pool *pgxpool.Pool) bookingFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Now().In(loc).AddDate(0, 0, 14)
	start := time.Date(date.Year(), date.Month(), date.Day(), 10, 0, 0, 0, loc)
	id := uuid.New()
	slug := "test-" + strings.ReplaceAll(id.String()[:8], "-", "")
	f := bookingFixture{
		tenant:    tenants.Tenant{ID: id, Slug: slug, Name: slug, Status: "active", Timezone: "Europe/Lisbon", Locale: "pt-PT", Currency: "EUR"},
		serviceID: uuid.New(), professional: uuid.New(), start: start,
	}
	queries := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $3, 'active')`, []any{f.tenant.ID, slug, slug}},
		{`INSERT INTO tenant_domains (tenant_id, domain, is_primary) VALUES ($1, $2, true)`, []any{f.tenant.ID, slug + ".localhost"}},
		{`INSERT INTO tenant_settings (tenant_id, min_advance_minutes, max_advance_days, slot_interval_minutes, cancellation_notice_hours) VALUES ($1, 0, 30, 15, 2)`, []any{f.tenant.ID}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Barbeiro de teste')`, []any{f.professional, f.tenant.ID}},
		{`INSERT INTO services (id, tenant_id, name, duration_minutes, buffer_after_minutes, price_cents) VALUES ($1, $2, 'Corte de teste', 30, 10, 1800)`, []any{f.serviceID, f.tenant.ID}},
		{`INSERT INTO professional_services (tenant_id, professional_id, service_id) VALUES ($1, $2, $3)`, []any{f.tenant.ID, f.professional, f.serviceID}},
		{`INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1, $2, $3, '09:00', '17:00')`, []any{f.tenant.ID, f.professional, int(start.Weekday())}},
	}
	for _, query := range queries {
		if _, err := pool.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatalf("preparar fixture PostgreSQL: %v", err)
		}
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM bookings WHERE tenant_id = $1`, f.tenant.ID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM customers WHERE tenant_id = $1`, f.tenant.ID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM tenants WHERE id = $1`, f.tenant.ID)
	})
	return f
}

func (f bookingFixture) input(phone string) CreateInput {
	return CreateInput{
		ServiceIDs: []uuid.UUID{f.serviceID}, ProfessionalID: &f.professional,
		StartsAt: f.start, CustomerName: "Cliente de teste", CustomerPhone: phone,
	}
}

func hasSlot(slots []availability.Slot, start time.Time) bool {
	for _, slot := range slots {
		if slot.StartsAt.Equal(start) {
			return true
		}
	}
	return false
}

func TestIntegrationBookingLifecycleAndTenantIsolation(t *testing.T) {
	pool := integrationPool(t)
	a := newBookingFixture(t, pool)
	b := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo := availability.NewRepository(pool)
	svc := NewService(pool, repo, nil)
	date := a.start.Format("2006-01-02")
	slots, err := repo.GetDayAvailability(ctx, a.tenant.ID, a.tenant.Timezone, date, []uuid.UUID{a.serviceID}, &a.professional)
	if err != nil || !hasSlot(slots, a.start) {
		t.Fatalf("horário inicial indisponível: slots=%v err=%v", slots, err)
	}
	booking, err := svc.CreateBooking(ctx, &a.tenant, a.input("+351900000001"))
	if err != nil {
		t.Fatalf("criar reserva: %v", err)
	}
	if booking.TotalDurationMinutes != 30 || booking.TotalPriceCents != 1800 {
		t.Fatalf("totais incorretos: %+v", booking)
	}
	details, err := svc.GetByToken(ctx, a.tenant.ID, booking.ReferenceCode, booking.AccessToken)
	if err != nil || details.Status != "confirmed" || len(details.Services) != 1 {
		t.Fatalf("consultar reserva: details=%+v err=%v", details, err)
	}
	if _, err := svc.GetByToken(ctx, b.tenant.ID, booking.ReferenceCode, booking.AccessToken); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("token de A não pode consultar B: %v", err)
	}
	if err := svc.CancelByToken(ctx, b.tenant.ID, booking.ReferenceCode, booking.AccessToken, "teste"); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("token de A não pode cancelar em B: %v", err)
	}
	if _, err := repo.GetDayAvailability(ctx, b.tenant.ID, b.tenant.Timezone, date, []uuid.UUID{a.serviceID}, &b.professional); err == nil {
		t.Fatal("serviço de A não pode gerar horários em B")
	}
	if _, err := pool.Exec(ctx, `INSERT INTO professional_services (tenant_id, professional_id, service_id) VALUES ($1, $2, $3)`, a.tenant.ID, b.professional, a.serviceID); err == nil {
		t.Fatal("FK composta aceitou profissional de outro tenant")
	}
	if err := svc.CancelByToken(ctx, a.tenant.ID, booking.ReferenceCode, booking.AccessToken, "alteração de planos"); err != nil {
		t.Fatalf("cancelar reserva: %v", err)
	}
	details, err = svc.GetByToken(ctx, a.tenant.ID, booking.ReferenceCode, booking.AccessToken)
	if err != nil || details.Status != "cancelled" {
		t.Fatalf("estado após cancelamento: details=%+v err=%v", details, err)
	}
	slots, err = repo.GetDayAvailability(ctx, a.tenant.ID, a.tenant.Timezone, date, []uuid.UUID{a.serviceID}, &a.professional)
	if err != nil || !hasSlot(slots, a.start) {
		t.Fatalf("horário não libertado após cancelamento: err=%v", err)
	}
}

func TestIntegrationBookingBufferSnapshot(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo := availability.NewRepository(pool)
	svc := NewService(pool, repo, nil)
	if _, err := pool.Exec(ctx, `UPDATE services SET buffer_before_minutes = 10 WHERE tenant_id = $1 AND id = $2`, f.tenant.ID, f.serviceID); err != nil {
		t.Fatal(err)
	}
	booking, err := svc.CreateBooking(ctx, &f.tenant, f.input("+351900000002"))
	if err != nil {
		t.Fatalf("criar reserva com buffer: %v", err)
	}
	var savedBefore, savedAfter int
	if err := pool.QueryRow(ctx, `SELECT buffer_before_minutes_snapshot, buffer_after_minutes_snapshot FROM booking_services WHERE tenant_id = $1 AND booking_id = $2`, f.tenant.ID, booking.ID).Scan(&savedBefore, &savedAfter); err != nil || savedBefore != 10 || savedAfter != 10 {
		t.Fatalf("buffers não foram guardados: before=%d after=%d err=%v", savedBefore, savedAfter, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE services SET buffer_before_minutes = 0, buffer_after_minutes = 0 WHERE tenant_id = $1 AND id = $2`, f.tenant.ID, f.serviceID); err != nil {
		t.Fatal(err)
	}
	slots, err := repo.GetDayAvailability(ctx, f.tenant.ID, f.tenant.Timezone, f.start.Format("2006-01-02"), []uuid.UUID{f.serviceID}, &f.professional)
	if err != nil {
		t.Fatal(err)
	}
	if hasSlot(slots, f.start.Add(30*time.Minute)) {
		t.Fatal("10:30 não pode estar disponível durante o buffer da reserva das 10:00")
	}
	if hasSlot(slots, f.start.Add(-30*time.Minute)) {
		t.Fatal("09:30 não pode estar disponível durante o buffer anterior da reserva das 10:00")
	}
	if !hasSlot(slots, f.start.Add(45*time.Minute)) {
		t.Fatal("10:45 deve estar disponível depois do buffer")
	}
	if err := svc.CancelByToken(ctx, f.tenant.ID, booking.ReferenceCode, booking.AccessToken, "teste"); err != nil {
		t.Fatal(err)
	}
	slots, err = repo.GetDayAvailability(ctx, f.tenant.ID, f.tenant.Timezone, f.start.Format("2006-01-02"), []uuid.UUID{f.serviceID}, &f.professional)
	if err != nil || !hasSlot(slots, f.start.Add(30*time.Minute)) {
		t.Fatalf("buffer deve ser libertado após cancelar: err=%v", err)
	}
}

func TestIntegrationConcurrentBookingSameSlot(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	repo := availability.NewRepository(pool)
	svc := NewService(pool, repo, nil)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := svc.CreateBooking(ctx, &f.tenant, f.input(fmt.Sprintf("+35190000001%d", index)))
			results <- err
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	var success, conflict int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrSlotConflict):
			conflict++
		default:
			t.Fatalf("erro inesperado na concorrência: %v", err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("esperava 1 reserva e 1 conflito; obteve %d e %d", success, conflict)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM bookings WHERE tenant_id = $1 AND professional_id = $2 AND starts_at = $3`, f.tenant.ID, f.professional, f.start).Scan(&count); err != nil || count != 1 {
		t.Fatalf("persistência concorrente incorreta: count=%d err=%v", count, err)
	}
}

func TestIntegrationConcurrentBookingAcrossBuffer(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	repo := availability.NewRepository(pool)
	svc := NewService(pool, repo, nil)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			input := f.input(fmt.Sprintf("+35190000002%d", index))
			input.StartsAt = f.start.Add(time.Duration(index) * 30 * time.Minute)
			_, err := svc.CreateBooking(ctx, &f.tenant, input)
			results <- err
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	var success, conflict int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrSlotConflict):
			conflict++
		default:
			t.Fatalf("erro inesperado na concorrência com buffer: %v", err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("esperava 1 reserva e 1 conflito entre horários adjacentes; obteve %d e %d", success, conflict)
	}
}

func TestIntegrationCancellationCutoff(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, `UPDATE tenant_settings SET cancellation_notice_hours = 360 WHERE tenant_id = $1`, f.tenant.ID); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, availability.NewRepository(pool), nil)
	booking, err := svc.CreateBooking(ctx, &f.tenant, f.input("+351900000003"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.CancelByToken(ctx, f.tenant.ID, booking.ReferenceCode, booking.AccessToken, "tarde demais"); !errors.Is(err, ErrCancellationCutoff) {
		t.Fatalf("esperava corte de cancelamento, obteve %v", err)
	}
	details, err := svc.GetByToken(ctx, f.tenant.ID, booking.ReferenceCode, booking.AccessToken)
	if err != nil || details.Status != "confirmed" {
		t.Fatalf("a reserva deve continuar confirmada: details=%+v err=%v", details, err)
	}
}

func TestIntegrationRescheduleKeepsBookingAndReleasesOldSlot(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	other := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	repo := availability.NewRepository(pool)
	svc := NewService(pool, repo, nil)
	booking, err := svc.CreateBooking(ctx, &f.tenant, f.input("+351900000031"))
	if err != nil {
		t.Fatal(err)
	}
	newStart := f.start.Add(2 * time.Hour)
	slots, err := svc.GetRescheduleAvailability(ctx, &f.tenant, booking.ReferenceCode, booking.AccessToken, f.start.Format("2006-01-02"), &f.professional)
	if err != nil || !hasSlot(slots, newStart) {
		t.Fatalf("novo horário indisponível: %v", err)
	}
	if _, err := svc.GetRescheduleAvailability(ctx, &other.tenant, booking.ReferenceCode, booking.AccessToken, f.start.Format("2006-01-02"), nil); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("token de outro tenant não pode consultar horários: %v", err)
	}
	updated, err := svc.RescheduleByToken(ctx, &f.tenant, booking.ReferenceCode, RescheduleInput{
		Token: booking.AccessToken, StartsAt: newStart, ProfessionalID: &f.professional, ExpectedVersion: booking.Version,
	})
	if err != nil {
		t.Fatalf("reagendar: %v", err)
	}
	if updated.ID != booking.ID || !updated.StartsAt.Equal(newStart) || updated.Version != booking.Version+1 || updated.TotalPriceCents != booking.TotalPriceCents {
		t.Fatalf("reagendamento alterou identidade, data, versão ou preço: %+v", updated)
	}
	if _, err := svc.RescheduleByToken(ctx, &f.tenant, booking.ReferenceCode, RescheduleInput{
		Token: booking.AccessToken, StartsAt: f.start.Add(3 * time.Hour), ProfessionalID: &f.professional, ExpectedVersion: booking.Version,
	}); !errors.Is(err, ErrSlotConflict) {
		t.Fatalf("versão antiga deve falhar: %v", err)
	}
	slots, err = repo.GetDayAvailability(ctx, f.tenant.ID, f.tenant.Timezone, f.start.Format("2006-01-02"), []uuid.UUID{f.serviceID}, &f.professional)
	if err != nil || !hasSlot(slots, f.start) || hasSlot(slots, newStart) {
		t.Fatalf("horário antigo não foi libertado ou novo não está ocupado: %v", err)
	}
	var eventCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM booking_events WHERE tenant_id = $1 AND booking_id = $2 AND event_type = 'booking_rescheduled'`, f.tenant.ID, booking.ID).Scan(&eventCount); err != nil || eventCount != 1 {
		t.Fatalf("evento de reagendamento: count=%d err=%v", eventCount, err)
	}
}

func TestIntegrationBookingApprovalFlow(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, `UPDATE tenant_settings SET require_booking_approval = true WHERE tenant_id = $1`, f.tenant.ID); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, availability.NewRepository(pool), nil)
	b, err := svc.CreateBooking(ctx, &f.tenant, f.input("+351900000077"))
	if err != nil {
		t.Fatalf("criar reserva: %v", err)
	}
	if b.Status != "pending" {
		t.Fatalf("com aprovação ativa a marcação deve ficar pendente, ficou %q", b.Status)
	}
	// Um profissional diferente não pode aceitar.
	other := uuid.New()
	if err := svc.Accept(ctx, f.tenant.ID, b.ID, &other, nil); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("aceitar por outro profissional: esperado ErrBookingNotFound, obtido %v", err)
	}
	if err := svc.Accept(ctx, f.tenant.ID, b.ID, nil, nil); err != nil {
		t.Fatalf("aceitar: %v", err)
	}
	d, err := svc.GetByToken(ctx, f.tenant.ID, b.ReferenceCode, b.AccessToken)
	if err != nil || d.Status != "confirmed" || d.Version != 2 {
		t.Fatalf("após aceitar: %+v err=%v", d, err)
	}
	var events int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM booking_events WHERE tenant_id=$1 AND booking_id=$2 AND event_type='booking_accepted'`, f.tenant.ID, b.ID).Scan(&events)
	if events != 1 {
		t.Fatalf("evento booking_accepted: %d", events)
	}
	if err := svc.Accept(ctx, f.tenant.ID, b.ID, nil, nil); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("aceitar duas vezes: esperado ErrInvalidTransition, obtido %v", err)
	}
}

// Criar, cancelar e reagendar enfileiram o aviso à equipa na mesma transação da marcação,
// com a versão certa (o worker descarta avisos de estados ultrapassados).
func TestIntegrationStaffNotificationHooks(t *testing.T) {
	pool := integrationPool(t)
	f := newBookingFixture(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := database.MigrateRiver(ctx, pool); err != nil {
		t.Fatal(err)
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{}) // só insere; nada é processado
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, availability.NewRepository(pool), nil).WithStaffNotifier(staffnotify.NewEnqueuer(client))

	jobs := func(bookingID uuid.UUID) map[string]int {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT args->>'event', (args->>'booking_version')::int FROM river_job
			WHERE kind = 'staff_booking_event' AND args->>'booking_id' = $1`, bookingID.String())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]int{}
		for rows.Next() {
			var ev string
			var ver int
			if err := rows.Scan(&ev, &ver); err != nil {
				t.Fatal(err)
			}
			got[ev] = ver
		}
		return got
	}

	b, err := svc.CreateBooking(ctx, &f.tenant, f.input("+351900000088"))
	if err != nil {
		t.Fatal(err)
	}
	if got := jobs(b.ID); len(got) != 1 || got[staffnotify.EventBookingCreated] != 1 {
		t.Fatalf("após criar: %v", got)
	}
	d, err := svc.RescheduleByToken(ctx, &f.tenant, b.ReferenceCode, RescheduleInput{Token: b.AccessToken, StartsAt: f.start.Add(4 * time.Hour), ExpectedVersion: 1})
	if err != nil {
		t.Fatalf("reagendar: %v", err)
	}
	if got := jobs(b.ID); got[staffnotify.EventBookingRescheduled] != d.Version || len(got) != 2 {
		t.Fatalf("após reagendar (versão %d): %v", d.Version, got)
	}
	if err := svc.CancelByToken(ctx, f.tenant.ID, b.ReferenceCode, b.AccessToken, "teste"); err != nil {
		t.Fatal(err)
	}
	if got := jobs(b.ID); got[staffnotify.EventBookingCancelled] != d.Version+1 || len(got) != 3 {
		t.Fatalf("após cancelar: %v", got)
	}

	// Uma marcação que falha (horário ocupado) não deixa aviso órfão: a transação inteira desfaz-se.
	f2 := newBookingFixture(t, pool)
	first, err := svc.CreateBooking(ctx, &f2.tenant, f2.input("+351900000089"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateBooking(ctx, &f2.tenant, f2.input("+351900000090")); err == nil {
		t.Fatal("o mesmo horário foi aceite duas vezes")
	}
	var total int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'staff_booking_event' AND args->>'tenant_id' = $1`, f2.tenant.ID.String()).Scan(&total)
	if total != 1 {
		t.Fatalf("avisos do tenant com 1 marcação: %d (marcação %s)", total, first.ID)
	}
}

var _ = pgx.ErrNoRows
