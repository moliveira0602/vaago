package inbox

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/tenants"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := os.Getenv("VAGGO_TEST_DB")
	if db == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
	}
	if !strings.HasPrefix(db, "vaggo_it_") {
		t.Fatal("VAGGO_TEST_DB deve ter o prefixo vaggo_it_")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = db
	cfg.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type env struct {
	pool         *pgxpool.Pool
	tenant       *tenants.Tenant
	svc          *Service
	bookings     *bookings.Service
	serviceID    uuid.UUID
	professional uuid.UUID
	userID       uuid.UUID
	start        time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Europe/Lisbon")
	d := time.Now().In(loc).AddDate(0, 0, 14)
	start := time.Date(d.Year(), d.Month(), d.Day(), 10, 0, 0, 0, loc)
	id := uuid.New()
	slug := "ib-" + strings.ReplaceAll(id.String()[:8], "-", "")
	e := &env{pool: pool, serviceID: uuid.New(), professional: uuid.New(), userID: uuid.New(), start: start,
		tenant: &tenants.Tenant{ID: id, Slug: slug, Name: "Barbearia " + slug, Status: "active", Timezone: "Europe/Lisbon", Locale: "pt-PT", Currency: "EUR"}}
	steps := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $3, 'active')`, []any{id, slug, e.tenant.Name}},
		{`INSERT INTO tenant_settings (tenant_id, min_advance_minutes, max_advance_days, slot_interval_minutes, cancellation_notice_hours) VALUES ($1, 0, 30, 15, 2)`, []any{id}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Rui')`, []any{e.professional, id}},
		{`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'Corte clássico', 30, 1800)`, []any{e.serviceID, id}},
		{`INSERT INTO professional_services (tenant_id, professional_id, service_id) VALUES ($1, $2, $3)`, []any{id, e.professional, e.serviceID}},
		{`INSERT INTO working_hours (tenant_id, professional_id, day_of_week, start_time, end_time) VALUES ($1, $2, $3, '09:00', '17:00')`, []any{id, e.professional, int(start.Weekday())}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, 'x', 'Dono Teste')`, []any{e.userID, slug + "@example.test"}},
	}
	for _, s := range steps {
		if _, err := pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("preparar fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM conversations WHERE tenant_id = $1`, id)
		_, _ = pool.Exec(c, `DELETE FROM bookings WHERE tenant_id = $1`, id)
		_, _ = pool.Exec(c, `DELETE FROM customers WHERE tenant_id = $1`, id)
		_, _ = pool.Exec(c, `DELETE FROM tenants WHERE id = $1`, id)
		_, _ = pool.Exec(c, `DELETE FROM users WHERE id = $1`, e.userID)
	})
	avail := availability.NewRepository(pool)
	e.bookings = bookings.NewService(pool, avail, nil)
	e.svc = NewService(pool, avail, e.bookings, nil, nil, nil)
	return e
}

func (e *env) owner() StaffScope {
	return StaffScope{TenantID: e.tenant.ID, UserID: e.userID, Role: "owner"}
}

func (e *env) date() string { return e.start.Format("2006-01-02") }

var ipSeq atomic.Int64

func nextIP() string { return "10.0.0." + time.Now().Format("05") + "." + itoa(int(ipSeq.Add(1))) }

func (e *env) request(t *testing.T, phone, email, note string) *RequestCreated {
	t.Helper()
	res, err := e.svc.CreateRequest(context.Background(), e.tenant, nextIP(), RequestInput{
		ServiceIDs: []uuid.UUID{e.serviceID}, PreferredDate: e.date(), PreferredPart: "morning", Note: note,
		CustomerName: "Ana Teste", CustomerPhone: phone, CustomerEmail: email,
	})
	if err != nil {
		t.Fatalf("criar pedido: %v", err)
	}
	return res
}

func (e *env) propose(t *testing.T, convID uuid.UUID, starts ...time.Time) {
	t.Helper()
	var in []SlotInput
	for _, s := range starts {
		in = append(in, SlotInput{ProfessionalID: e.professional, StartsAt: s})
	}
	if err := e.svc.StaffPropose(context.Background(), e.owner(), convID, in, ""); err != nil {
		t.Fatalf("propor horários: %v", err)
	}
}

func (e *env) proposalIDs(t *testing.T, ref, token string) []uuid.UUID {
	t.Helper()
	th, err := e.svc.Thread(context.Background(), e.tenant.ID, ref, token)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for _, m := range th.Messages {
		for _, p := range m.Proposals {
			if p.Status == "open" {
				ids = append(ids, p.ID)
			}
		}
	}
	return ids
}

func TestIntegrationRequestProposalAccept(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Com a aprovação manual ligada: um horário proposto pela barbearia e aceite pelo cliente fica logo confirmado.
	if _, err := e.pool.Exec(ctx, `UPDATE tenant_settings SET require_booking_approval = true WHERE tenant_id = $1`, e.tenant.ID); err != nil {
		t.Fatal(err)
	}

	// Validação e campo-isco.
	var inv *InvalidError
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{e.serviceID}, CustomerName: "Ana", CustomerPhone: "+351911000001"}); !errors.As(err, &inv) {
		t.Fatalf("pedido sem data, altura nem nota devia ser inválido: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{e.serviceID}, Note: "x", CustomerName: "Ana", CustomerPhone: "12345"}); !errors.As(err, &inv) {
		t.Fatalf("telemóvel inválido devia ser recusado: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{uuid.New()}, Note: "x", CustomerName: "Ana", CustomerPhone: "+351911000001"}); !errors.As(err, &inv) {
		t.Fatalf("serviço que não existe devia ser recusado: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{e.serviceID}, Note: "x", CustomerName: "Robô", CustomerPhone: "+351911000009", Website: "http://spam"}); err != nil {
		t.Fatalf("o campo-isco responde como se tivesse corrido bem: %v", err)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE tenant_id = $1`, e.tenant.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("nada disto devia ter criado conversas, há %d", n)
	}

	created := e.request(t, "+351911000001", "ana@example.test", "Podem ser às 10h?")
	if !strings.HasPrefix(created.ReferenceCode, "PD-") || created.AccessToken == "" {
		t.Fatalf("referência/token inesperados: %+v", created)
	}
	th, err := e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	if err != nil || len(th.Messages) != 1 || th.Messages[0].Kind != "request" || !th.CanWrite || th.Kind != "request" {
		t.Fatalf("conversa do cliente inesperada: %+v err=%v", th, err)
	}
	if !strings.Contains(th.Messages[0].Body, "Corte clássico") || !strings.Contains(th.Messages[0].Body, "Podem ser às 10h?") {
		t.Fatalf("o pedido devia resumir o que o cliente quer: %q", th.Messages[0].Body)
	}
	if _, err := e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, "token-errado"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token errado: %v", err)
	}
	if _, err := e.svc.Thread(ctx, uuid.New(), created.ReferenceCode, created.AccessToken); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outra barbearia nunca vê a conversa: %v", err)
	}

	// Equipa: o dono vê e o barbeiro de outro profissional não.
	list, err := e.svc.StaffList(ctx, e.owner())
	if err != nil || len(list) != 1 || list[0].Unread != 1 || list[0].Kind != "request" || list[0].CustomerName != "Ana Teste" {
		t.Fatalf("lista do dono: %+v err=%v", list, err)
	}
	if sm, _ := e.svc.StaffSummary(ctx, e.owner()); sm.Unread != 1 || sm.OpenRequests != 1 {
		t.Fatalf("resumo: %+v", sm)
	}
	other := uuid.New()
	barber := StaffScope{TenantID: e.tenant.ID, UserID: e.userID, Role: "barber", ProfessionalID: &other}
	if l, _ := e.svc.StaffList(ctx, barber); len(l) != 0 {
		t.Fatalf("barbeiro de outro profissional não devia ver nada: %+v", l)
	}
	if _, err := e.svc.StaffThread(ctx, barber, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conversa fora do âmbito: %v", err)
	}

	// Horários: lista os mesmos que o cliente veria; propostas inválidas são recusadas.
	slots, err := e.svc.StaffSlots(ctx, e.owner(), created.ID, e.date())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range slots {
		if s.StartsAt.Equal(e.start) {
			found = true
		}
	}
	if !found {
		t.Fatalf("o horário das 10h devia estar livre: %+v", slots)
	}
	if err := e.svc.StaffPropose(ctx, e.owner(), created.ID, nil, ""); !errors.As(err, &inv) {
		t.Fatalf("sem horários: %v", err)
	}
	four := []SlotInput{{e.professional, e.start}, {e.professional, e.start.Add(time.Hour)}, {e.professional, e.start.Add(2 * time.Hour)}, {e.professional, e.start.Add(3 * time.Hour)}}
	if err := e.svc.StaffPropose(ctx, e.owner(), created.ID, four, ""); !errors.As(err, &inv) {
		t.Fatalf("mais de 3 horários: %v", err)
	}
	if err := e.svc.StaffPropose(ctx, e.owner(), created.ID, []SlotInput{{e.professional, e.start.Add(-7 * time.Hour)}}, ""); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("horário fora do expediente: %v", err)
	}
	e.propose(t, created.ID, e.start)

	th, _ = e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	last := th.Messages[len(th.Messages)-1]
	if last.Kind != "proposal" || len(last.Proposals) != 1 || last.Proposals[0].Status != "open" || th.Unread != 1 {
		t.Fatalf("o cliente devia ver a proposta aberta e 1 mensagem por ler: %+v", th)
	}
	if l, _ := e.svc.StaffList(ctx, e.owner()); l[0].Unread != 0 {
		t.Fatalf("responder conta como ler: %+v", l[0])
	}

	// Aceitar: marcação confirmada (apesar da aprovação manual), ligada à conversa.
	pid := last.Proposals[0].ID
	res, err := e.svc.AcceptProposal(ctx, e.tenant, nextIP(), created.ReferenceCode, created.AccessToken, pid)
	if err != nil {
		t.Fatalf("aceitar: %v", err)
	}
	if res.Booking.Status != "confirmed" || !res.Booking.StartsAt.Equal(e.start) || res.Booking.AccessToken == "" {
		t.Fatalf("marcação inesperada: %+v", res.Booking)
	}
	th, _ = e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	if th.Status != "booked" || th.Booking == nil || th.Booking.ReferenceCode != res.Booking.ReferenceCode {
		t.Fatalf("a conversa devia ficar ligada à marcação: %+v", th)
	}
	if lm := th.Messages[len(th.Messages)-1]; lm.Sender != "system" || !strings.Contains(lm.Body, "Marcação confirmada") {
		t.Fatalf("falta a mensagem de sistema: %+v", lm)
	}
	if _, err := e.svc.AcceptProposal(ctx, e.tenant, nextIP(), created.ReferenceCode, created.AccessToken, pid); !errors.Is(err, ErrProposalGone) {
		t.Fatalf("aceitar duas vezes: %v", err)
	}
	// A marcação também se vê na conversa pelo código da marcação (mesmo fio).
	if th2, err := e.svc.Thread(ctx, e.tenant.ID, res.Booking.ReferenceCode, res.Booking.AccessToken); err != nil || len(th2.Messages) != len(th.Messages) {
		t.Fatalf("o fio da marcação devia ser o mesmo: %+v err=%v", th2, err)
	}
	if sm, _ := e.svc.StaffSummary(ctx, e.owner()); sm.OpenRequests != 0 || sm.Unread != 1 {
		t.Fatalf("depois de aceite: o pedido fecha e a equipa tem 1 aviso por ler: %+v", sm)
	}
	// Apagar a marcação não apaga a conversa nem falha (a ligação passa a vazia).
	if _, err := e.pool.Exec(ctx, `DELETE FROM bookings WHERE tenant_id = $1`, e.tenant.ID); err != nil {
		t.Fatalf("apagar a marcação com conversa ligada: %v", err)
	}
	var linked bool
	if err := e.pool.QueryRow(ctx, `SELECT booking_id IS NOT NULL FROM conversations WHERE id = $1`, created.ID).Scan(&linked); err != nil || linked {
		t.Fatalf("a conversa devia sobreviver com a ligação vazia: linked=%v err=%v", linked, err)
	}
}

func TestIntegrationAcceptWhenSlotWasTaken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	created := e.request(t, "+351911000002", "", "Quero às 10h")
	e.propose(t, created.ID, e.start)
	ids := e.proposalIDs(t, created.ReferenceCode, created.AccessToken)
	// Entretanto outro cliente marca o mesmo horário.
	if _, err := e.bookings.CreateBooking(ctx, e.tenant, bookings.CreateInput{
		ServiceIDs: []uuid.UUID{e.serviceID}, ProfessionalID: &e.professional, StartsAt: e.start,
		CustomerName: "Outro Cliente", CustomerPhone: "+351911000099",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AcceptProposal(ctx, e.tenant, nextIP(), created.ReferenceCode, created.AccessToken, ids[0]); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("horário já ocupado: %v", err)
	}
	th, _ := e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	if th.Status != "open" || th.Booking != nil {
		t.Fatalf("o pedido devia continuar aberto, sem marcação: %+v", th)
	}
	if left := e.proposalIDs(t, created.ReferenceCode, created.AccessToken); len(left) != 0 {
		t.Fatalf("a proposta sem vaga devia ficar expirada: %v", left)
	}
	// A barbearia propõe outro horário e o pedido segue.
	e.propose(t, created.ID, e.start.Add(time.Hour))
	ids = e.proposalIDs(t, created.ReferenceCode, created.AccessToken)
	if res, err := e.svc.AcceptProposal(ctx, e.tenant, nextIP(), created.ReferenceCode, created.AccessToken, ids[0]); err != nil || !res.Booking.StartsAt.Equal(e.start.Add(time.Hour)) {
		t.Fatalf("novo horário: %+v err=%v", res, err)
	}
}

func TestIntegrationConcurrentAcceptCreatesOneBooking(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	created := e.request(t, "+351911000003", "", "Qualquer um serve")
	e.propose(t, created.ID, e.start, e.start.Add(30*time.Minute), e.start.Add(time.Hour))
	ids := e.proposalIDs(t, created.ReferenceCode, created.AccessToken)
	if len(ids) != 3 {
		t.Fatalf("esperava 3 propostas: %d", len(ids))
	}
	var wg sync.WaitGroup
	var ok, gone atomic.Int32
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.AcceptProposal(ctx, e.tenant, nextIP(), created.ReferenceCode, created.AccessToken, id)
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrProposalGone):
				gone.Add(1)
			default:
				t.Errorf("erro inesperado: %v", err)
			}
		}()
	}
	wg.Wait()
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM bookings WHERE tenant_id = $1`, e.tenant.ID).Scan(&n)
	if ok.Load() != 1 || gone.Load() != 2 || n != 1 {
		t.Fatalf("devia criar exatamente 1 marcação: ok=%d recusadas=%d marcações=%d", ok.Load(), gone.Load(), n)
	}
}

func TestIntegrationBookingConversationAndQuickActions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	res, err := e.bookings.CreateBooking(ctx, e.tenant, bookings.CreateInput{
		ServiceIDs: []uuid.UUID{e.serviceID}, ProfessionalID: &e.professional, StartsAt: e.start,
		CustomerName: "Bruno Teste", CustomerPhone: "+351911000004",
	})
	if err != nil {
		t.Fatal(err)
	}
	ref, tok := res.ReferenceCode, res.AccessToken
	th, err := e.svc.Thread(ctx, e.tenant.ID, ref, tok)
	if err != nil || th.Kind != "booking" || len(th.Messages) != 0 || !th.CanWrite || len(th.QuickActions) != 0 {
		t.Fatalf("fio vazio da marcação: %+v err=%v", th, err)
	}
	var cnt int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM conversations WHERE tenant_id = $1`, e.tenant.ID).Scan(&cnt)
	if cnt != 0 {
		t.Fatal("ver o fio não devia criar conversa")
	}
	var inv *InvalidError
	if err := e.svc.CustomerQuick(ctx, e.tenant.ID, nextIP(), ref, tok, "late_10"); !errors.As(err, &inv) {
		t.Fatalf("a 14 dias da hora, os avisos rápidos não estão disponíveis: %v", err)
	}
	if err := e.svc.CustomerQuick(ctx, e.tenant.ID, nextIP(), ref, tok, "inventada"); !errors.As(err, &inv) {
		t.Fatalf("ação inventada: %v", err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), ref, tok, "   "); !errors.As(err, &inv) {
		t.Fatalf("mensagem vazia: %v", err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), ref, tok, strings.Repeat("a", 1001)); !errors.As(err, &inv) {
		t.Fatalf("mensagem longa: %v", err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), ref, "token-errado", "olá"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token errado: %v", err)
	}

	// Perto da hora: aparecem os avisos rápidos.
	if _, err := e.pool.Exec(ctx, `UPDATE bookings SET starts_at = now() + interval '1 hour', ends_at = now() + interval '90 minutes' WHERE tenant_id = $1`, e.tenant.ID); err != nil {
		t.Fatal(err)
	}
	th, _ = e.svc.Thread(ctx, e.tenant.ID, ref, tok)
	if len(th.QuickActions) != 3 {
		t.Fatalf("avisos rápidos: %v", th.QuickActions)
	}
	if err := e.svc.CustomerQuick(ctx, e.tenant.ID, nextIP(), ref, tok, "late_10"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), ref, tok, "Posso levar o meu filho?"); err != nil {
		t.Fatal(err)
	}
	list, _ := e.svc.StaffList(ctx, e.owner())
	if len(list) != 1 || list[0].Kind != "booking" || list[0].Unread != 2 || list[0].BookingStatus != "confirmed" || list[0].Reference != ref {
		t.Fatalf("lista da equipa: %+v", list)
	}
	st, err := e.svc.StaffThread(ctx, e.owner(), list[0].ID)
	if err != nil || len(st.Messages) != 2 || st.Messages[0].Kind != "quick" || !strings.Contains(st.Messages[0].Body, "10 minutos de atraso") || st.CanPropose {
		t.Fatalf("fio da equipa: %+v err=%v", st, err)
	}
	// O barbeiro da marcação vê; outro não.
	mine := StaffScope{TenantID: e.tenant.ID, UserID: e.userID, Role: "barber", ProfessionalID: &e.professional}
	if l, _ := e.svc.StaffList(ctx, mine); len(l) != 1 {
		t.Fatalf("o barbeiro da marcação devia ver a conversa: %+v", l)
	}
	if err := e.svc.StaffSend(ctx, e.owner(), list[0].ID, "Claro, podes trazê-lo."); err != nil {
		t.Fatal(err)
	}
	th, _ = e.svc.Thread(ctx, e.tenant.ID, ref, tok)
	if th.Unread != 1 || th.Messages[len(th.Messages)-1].Sender != "staff" {
		t.Fatalf("resposta da barbearia: %+v", th)
	}
	if err := e.svc.CustomerRead(ctx, e.tenant.ID, ref, tok); err != nil {
		t.Fatal(err)
	}
	if th, _ = e.svc.Thread(ctx, e.tenant.ID, ref, tok); th.Unread != 0 {
		t.Fatalf("depois de ler: %+v", th)
	}
	// Limite de 20 mensagens por hora por conversa.
	var limited bool
	for i := 0; i < 25; i++ {
		if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), ref, tok, "mensagem "+itoa(i)); errors.Is(err, ErrTooMany) {
			limited = true
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if !limited {
		t.Fatal("devia haver um limite de mensagens por hora")
	}
}

func TestIntegrationBlockDisableAndDecline(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	created := e.request(t, "+351911000005", "", "Olá")

	// Só dono e gerente bloqueiam.
	if err := e.svc.StaffSetBlocked(ctx, StaffScope{TenantID: e.tenant.ID, UserID: e.userID, Role: "barber", ProfessionalID: &e.professional}, created.ID, true); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("barbeiro a bloquear: %v", err)
	}
	if err := e.svc.StaffSetBlocked(ctx, e.owner(), created.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), created.ReferenceCode, created.AccessToken, "ainda aí?"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("cliente bloqueado: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{e.serviceID}, Note: "novo", CustomerName: "Ana Teste", CustomerPhone: "+351911000005"}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("pedido de cliente bloqueado: %v", err)
	}
	if th, _ := e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken); th.CanWrite {
		t.Fatal("o cliente bloqueado não pode escrever")
	}
	if err := e.svc.StaffSetBlocked(ctx, e.owner(), created.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), created.ReferenceCode, created.AccessToken, "voltei"); err != nil {
		t.Fatalf("desbloqueado: %v", err)
	}

	// Mensagens desligadas pela barbearia: lê-se, não se escreve, e não entram pedidos novos.
	if _, err := e.pool.Exec(ctx, `UPDATE tenant_settings SET messages_enabled = false WHERE tenant_id = $1`, e.tenant.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), created.ReferenceCode, created.AccessToken, "olá"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("mensagens desligadas: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.tenant, nextIP(), RequestInput{ServiceIDs: []uuid.UUID{e.serviceID}, Note: "x", CustomerName: "Carla", CustomerPhone: "+351911000006"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("pedido com mensagens desligadas: %v", err)
	}
	th, err := e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	if err != nil || th.CanWrite || len(th.Messages) < 2 {
		t.Fatalf("a conversa continua legível: %+v err=%v", th, err)
	}
	_, _ = e.pool.Exec(ctx, `UPDATE tenant_settings SET messages_enabled = true WHERE tenant_id = $1`, e.tenant.ID)

	// Recusar o pedido fecha-o com uma mensagem ao cliente e retira as propostas abertas.
	e.propose(t, created.ID, e.start)
	if err := e.svc.StaffDecline(ctx, e.owner(), created.ID, ""); err != nil {
		t.Fatal(err)
	}
	th, _ = e.svc.Thread(ctx, e.tenant.ID, created.ReferenceCode, created.AccessToken)
	if th.Status != "declined" || th.CanWrite || !strings.Contains(th.Messages[len(th.Messages)-1].Body, "Obrigado pelo contacto") {
		t.Fatalf("pedido recusado: %+v", th)
	}
	if open := e.proposalIDs(t, created.ReferenceCode, created.AccessToken); len(open) != 0 {
		t.Fatalf("as propostas abertas deviam ser retiradas: %v", open)
	}
	if err := e.svc.CustomerSend(ctx, e.tenant.ID, nextIP(), created.ReferenceCode, created.AccessToken, "e agora?"); !errors.Is(err, ErrClosed) {
		t.Fatalf("pedido recusado: %v", err)
	}
	if err := e.svc.StaffDecline(ctx, e.owner(), created.ID, ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("recusar duas vezes: %v", err)
	}
}

func TestIntegrationOpenRequestLimitPerPhone(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < maxOpenPerPhone; i++ {
		e.request(t, "+351911000007", "", "pedido "+itoa(i))
	}
	_, err := e.svc.CreateRequest(context.Background(), e.tenant, nextIP(), RequestInput{
		ServiceIDs: []uuid.UUID{e.serviceID}, Note: "mais um", CustomerName: "Ana Teste", CustomerPhone: "+351911000007",
	})
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("limite de pedidos abertos por telemóvel: %v", err)
	}
	// O limite por IP também funciona.
	ip := "203.0.113.7"
	var blocked bool
	for i := 0; i < 8; i++ {
		_, err := e.svc.CreateRequest(context.Background(), e.tenant, ip, RequestInput{
			ServiceIDs: []uuid.UUID{e.serviceID}, Note: "x", CustomerName: "Ana Teste", CustomerPhone: "+3519110001" + itoa(10+i),
		})
		if errors.Is(err, ErrTooMany) {
			blocked = true
			break
		}
	}
	if !blocked {
		t.Fatal("devia haver um limite de pedidos por IP")
	}
}

type fakeMail struct {
	mu   sync.Mutex
	sent []mailer.Message
}

func (f *fakeMail) Enabled() bool { return true }
func (f *fakeMail) Send(_ context.Context, m mailer.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

type fakePush struct {
	mu   sync.Mutex
	sent []push.Payload
}

func (f *fakePush) IsConfigured() bool { return true }
func (f *fakePush) SendToSubscription(_ context.Context, _ uuid.UUID, _, _, _ string, p push.Payload, _ int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, p)
	return 201, nil
}

func TestIntegrationNotifyCustomer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	created := e.request(t, "+351911000008", "ana@example.test", "Olá")
	n := &Notifier{Pool: e.pool, Push: &fakePush{}, Mail: &fakeMail{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), BaseDomain: "vaago.online"}
	mail, pushed := n.Mail.(*fakeMail), n.Push.(*fakePush)

	lastMsg := func() uuid.UUID {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, created.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// Mensagem do cliente: nada a avisar ao cliente.
	if err := n.NotifyCustomer(ctx, e.tenant.ID, created.ID, lastMsg()); err != nil || len(mail.sent) != 0 {
		t.Fatalf("mensagem do cliente não gera aviso: %v %d", err, len(mail.sent))
	}

	if err := e.svc.StaffSend(ctx, e.owner(), created.ID, "Tenho vaga às 10h, serve?"); err != nil {
		t.Fatal(err)
	}
	m1 := lastMsg()
	// Dispositivo do cliente com push ativo.
	var dev uuid.UUID
	var custID uuid.UUID
	_ = e.pool.QueryRow(ctx, `SELECT customer_id FROM conversations WHERE id = $1`, created.ID).Scan(&custID)
	if err := e.pool.QueryRow(ctx, `INSERT INTO devices (tenant_id, customer_id) VALUES ($1, $2) RETURNING id`, e.tenant.ID, custID).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO push_subscriptions (tenant_id, device_id, endpoint, endpoint_hash, p256dh_key, auth_key) VALUES ($1, $2, 'https://push.example/x', decode('aa11', 'hex'), 'k', 'a')`, e.tenant.ID, dev); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyCustomer(ctx, e.tenant.ID, created.ID, m1); err != nil {
		t.Fatal(err)
	}
	if len(mail.sent) != 1 || mail.sent[0].To != "ana@example.test" || len(pushed.sent) != 1 {
		t.Fatalf("devia sair 1 e-mail e 1 push: %d %d", len(mail.sent), len(pushed.sent))
	}
	// O texto da mensagem não vai no push nem no e-mail (abre-se a conversa para o ler).
	if strings.Contains(pushed.sent[0].Body, "vaga") || strings.Contains(mail.sent[0].Text, "vaga às 10h") {
		t.Fatalf("o conteúdo da mensagem não devia sair da app: %q / %q", pushed.sent[0].Body, mail.sent[0].Text)
	}
	// O link do e-mail dá acesso à conversa.
	m := regexp.MustCompile(`/\?c=(PD-[A-Z0-9]+)&t=([A-Za-z0-9_\-]+)`).FindStringSubmatch(mail.sent[0].Text)
	if m == nil {
		t.Fatalf("o e-mail devia ter o link da conversa: %q", mail.sent[0].Text)
	}
	if th, err := e.svc.Thread(ctx, e.tenant.ID, m[1], m[2]); err != nil || th.Reference != created.ReferenceCode {
		t.Fatalf("o link do e-mail devia abrir a conversa: %+v err=%v", th, err)
	}
	// Idempotente: repetir o job não reenvia.
	if err := n.NotifyCustomer(ctx, e.tenant.ID, created.ID, m1); err != nil || len(mail.sent) != 1 || len(pushed.sent) != 1 {
		t.Fatalf("repetir o job não pode reenviar: %v %d %d", err, len(mail.sent), len(pushed.sent))
	}
	// Segunda mensagem sem o cliente ter lido: só push (o e-mail não se repete).
	if err := e.svc.StaffSend(ctx, e.owner(), created.ID, "Está confirmado?"); err != nil {
		t.Fatal(err)
	}
	if err := n.NotifyCustomer(ctx, e.tenant.ID, created.ID, lastMsg()); err != nil {
		t.Fatal(err)
	}
	if len(mail.sent) != 1 || len(pushed.sent) != 2 {
		t.Fatalf("2.ª mensagem por ler: só push: e-mails=%d push=%d", len(mail.sent), len(pushed.sent))
	}
	// Cliente eliminado: nada a enviar.
	_, _ = e.pool.Exec(ctx, `UPDATE customers SET erased_at = now() WHERE id = $1`, custID)
	if err := e.svc.StaffSend(ctx, e.owner(), created.ID, "Olá?"); err == nil {
		t.Fatal("não se escreve a um cliente eliminado")
	}
}
