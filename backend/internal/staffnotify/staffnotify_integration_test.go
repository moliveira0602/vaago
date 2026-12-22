package staffnotify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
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
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type fakePush struct {
	mu         sync.Mutex
	configured bool
	sent       []push.Payload
	failNext   int // número de envios a falhar com erro temporário
}

func (f *fakePush) IsConfigured() bool { return f.configured }
func (f *fakePush) SendToSubscription(_ context.Context, _ uuid.UUID, _, _, _ string, p push.Payload, _ int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext > 0 {
		f.failNext--
		return 0, errors.New("falha temporária do serviço push")
	}
	f.sent = append(f.sent, p)
	return 201, nil
}

type fakeMail struct {
	mu      sync.Mutex
	enabled bool
	sent    []mailer.Message
	reject  map[string]bool // destinatários que o servidor recusa de forma definitiva (550)
	tries   map[string]int
}

func (f *fakeMail) Enabled() bool { return f.enabled }
func (f *fakeMail) Send(_ context.Context, m mailer.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tries == nil {
		f.tries = map[string]int{}
	}
	f.tries[m.To]++
	if f.reject[m.To] {
		return &mailer.RecipientError{Err: errors.New("550 The mail server could not deliver mail")}
	}
	f.sent = append(f.sent, m)
	return nil
}
func (f *fakeMail) to() []string {
	var out []string
	for _, m := range f.sent {
		out = append(out, m.To)
	}
	return out
}

type fixture struct {
	pool                                      *pgxpool.Pool
	tenant, pro, customer, booking            uuid.UUID
	owner, manager, barber, otherBarber, demo uuid.UUID
	emails                                    map[uuid.UUID]string
	push                                      *fakePush
	mail                                      *fakeMail
	n                                         *Notifier
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	f := &fixture{pool: pool, tenant: uuid.New(), pro: uuid.New(), customer: uuid.New(), booking: uuid.New(),
		owner: uuid.New(), manager: uuid.New(), barber: uuid.New(), otherBarber: uuid.New(), demo: uuid.New(),
		emails: map[uuid.UUID]string{}, push: &fakePush{configured: true}, mail: &fakeMail{enabled: true}}
	u := strings.ReplaceAll(f.tenant.String(), "-", "")[:10]
	svc, otherPro := uuid.New(), uuid.New()
	users := []struct {
		id   uuid.UUID
		role string
		demo bool
	}{{f.owner, "owner", false}, {f.manager, "manager", false}, {f.barber, "barber", false}, {f.otherBarber, "barber", false}, {f.demo, "owner", true}}
	steps := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Barbearia Aviso', 'active')`, []any{f.tenant, "sn-" + u}},
		{`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Cliente Teste', '+351910000002')`, []any{f.customer, f.tenant}},
		{`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'Corte', 30, 1500)`, []any{svc, f.tenant}},
	}
	for _, us := range users {
		email := "sn-" + us.role + "-" + us.id.String()[:8] + "@test.local"
		f.emails[us.id] = email
		steps = append(steps,
			struct {
				sql  string
				args []any
			}{`INSERT INTO users (id, email, password_hash, full_name, is_demo) VALUES ($1, $2, 'x', $3, $4)`, []any{us.id, email, "Utilizador " + us.role, us.demo}},
			struct {
				sql  string
				args []any
			}{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, $3::user_role)`, []any{f.tenant, us.id, us.role}})
	}
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Hour)
	steps = append(steps,
		struct {
			sql  string
			args []any
		}{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, 'João')`, []any{f.pro, f.tenant, f.barber}},
		struct {
			sql  string
			args []any
		}{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, 'Outro')`, []any{otherPro, f.tenant, f.otherBarber}},
		struct {
			sql  string
			args []any
		}{`INSERT INTO bookings (id, tenant_id, customer_id, professional_id, reference_code, status, starts_at, ends_at, total_duration_minutes, total_price_cents)
		   VALUES ($1, $2, $3, $4, $5, 'confirmed', $6, $7, 30, 1500)`, []any{f.booking, f.tenant, f.customer, f.pro, "SN-" + u, start, start.Add(30 * time.Minute)}},
		struct {
			sql  string
			args []any
		}{`INSERT INTO booking_services (tenant_id, booking_id, service_id, service_name_snapshot, duration_minutes_snapshot, price_cents_snapshot) VALUES ($1, $2, $3, 'Corte', 30, 1500)`, []any{f.tenant, f.booking, svc}})
	for _, s := range steps {
		if _, err := pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, s.sql)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, f.tenant)
		for id := range f.emails {
			_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
		}
	})
	f.n = &Notifier{D: &Deliverer{Pool: pool, Push: f.push, Mail: f.mail, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, BaseDomain: "vaago.online"}
	return f
}

// device regista um dispositivo com notificações ativas para um utilizador da equipa.
func (f *fixture) device(t *testing.T, user uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	dev := uuid.New()
	if _, err := f.pool.Exec(ctx, `INSERT INTO devices (id, tenant_id, user_id, platform) VALUES ($1, $2, $3, 'web')`, dev, f.tenant, user); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO push_subscriptions (tenant_id, device_id, endpoint, endpoint_hash, p256dh_key, auth_key)
		VALUES ($1, $2, $3::text, sha256(convert_to($3::text, 'UTF8')), 'k', 'a')`, f.tenant, dev, "https://push.example.com/"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) rows(t *testing.T, where string, args ...any) map[string]int {
	t.Helper()
	out := map[string]int{}
	rs, err := f.pool.Query(context.Background(), `SELECT channel || ':' || status, count(*) FROM staff_notifications WHERE tenant_id = $1 `+where+` GROUP BY 1`, append([]any{f.tenant}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	for rs.Next() {
		var k string
		var n int
		if err := rs.Scan(&k, &n); err != nil {
			t.Fatal(err)
		}
		out[k] = n
	}
	return out
}

func TestDefaultPrefsByRole(t *testing.T) {
	if p := DefaultPrefs("owner"); !p.BookingsPush || !p.BookingsEmail || !p.AccountEmail || p.MarketingEmail {
		t.Fatalf("dono: %+v", p)
	}
	if p := DefaultPrefs("barber"); !p.BookingsPush || p.BookingsEmail || p.AccountEmail || p.MarketingEmail {
		t.Fatalf("barbeiro recebe push mas não e-mail: %+v", p)
	}
	if push, email := wants(Message{Category: CategoryMarketing, Kind: KindBookings}, Prefs{BookingsPush: true, BookingsEmail: true}); push || email {
		t.Fatal("marketing nunca avança sem opt-in, nem por push")
	}
	if push, email := wants(Message{Category: CategoryMarketing}, Prefs{MarketingEmail: true}); push || !email {
		t.Fatal("marketing com opt-in só por e-mail")
	}
}

func TestIntegrationBookingCreatedFanOutAndIdempotency(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.device(t, f.barber)      // o barbeiro da marcação tem a app instalada
	f.device(t, f.otherBarber) // outro barbeiro: não é o profissional desta marcação

	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatal(err)
	}
	// Dono e gerente recebem e-mail (por defeito); o barbeiro da marcação recebe push; o outro barbeiro e a conta demo nada.
	got := f.mail.to()
	if len(got) != 2 || !contains(got, f.emails[f.owner]) || !contains(got, f.emails[f.manager]) {
		t.Fatalf("e-mails: %v", got)
	}
	if len(f.push.sent) != 1 || f.push.sent[0].Title != "Nova marcação" || !strings.Contains(f.push.sent[0].Body, "Cliente Teste") || !strings.Contains(f.push.sent[0].Body, "Corte") {
		t.Fatalf("push: %+v", f.push.sent)
	}
	// Dono e gerente não têm dispositivo: o push fica registado como ignorado, com o motivo.
	rows := f.rows(t, `AND event_type = 'booking_created'`)
	if rows["email:sent"] != 2 || rows["push:sent"] != 1 || rows["push:skipped"] != 2 || len(rows) != 3 {
		t.Fatalf("histórico: %v", rows)
	}
	var reason string
	_ = f.pool.QueryRow(ctx, `SELECT skip_reason FROM staff_notifications WHERE tenant_id = $1 AND status = 'skipped' LIMIT 1`, f.tenant).Scan(&reason)
	if !strings.Contains(reason, "sem dispositivo") {
		t.Fatalf("motivo: %q", reason)
	}

	// Repetir o job (retry, duplicado no River) não reenvia nada.
	for i := 0; i < 3; i++ {
		if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.mail.sent) != 2 || len(f.push.sent) != 1 {
		t.Fatalf("duplicados: %d e-mails, %d push", len(f.mail.sent), len(f.push.sent))
	}
}

func TestIntegrationPushFailureRetriesWithoutDuplicates(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.device(t, f.barber)
	f.push.failNext = 1

	// 1.ª tentativa: o push falha (erro temporário), os e-mails saem. O erro devolvido faz o River tentar de novo.
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err == nil {
		t.Fatal("devia devolver erro para o River repetir")
	}
	if len(f.mail.sent) != 2 || len(f.push.sent) != 0 {
		t.Fatalf("após a falha: %d e-mails, %d push", len(f.mail.sent), len(f.push.sent))
	}
	if r := f.rows(t, `AND status = 'failed'`); r["push:failed"] != 1 {
		t.Fatalf("falha não registada: %v", r)
	}
	// 2.ª tentativa: só o push em falta é enviado.
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatal(err)
	}
	if len(f.mail.sent) != 2 || len(f.push.sent) != 1 {
		t.Fatalf("após o retry: %d e-mails, %d push", len(f.mail.sent), len(f.push.sent))
	}
	var attempts int
	_ = f.pool.QueryRow(ctx, `SELECT attempts FROM staff_notifications WHERE tenant_id = $1 AND channel = 'push' AND status = 'sent'`, f.tenant).Scan(&attempts)
	if attempts != 2 {
		t.Fatalf("tentativas registadas: %d", attempts)
	}
}

func TestIntegrationPreferencesAndEventState(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.device(t, f.barber)
	// O dono desliga o e-mail; o barbeiro liga-o e desliga o push.
	if err := SavePrefs(ctx, f.pool, f.tenant, f.owner, Prefs{BookingsPush: true, BookingsEmail: false, AccountEmail: true}); err != nil {
		t.Fatal(err)
	}
	if err := SavePrefs(ctx, f.pool, f.tenant, f.barber, Prefs{BookingsPush: false, BookingsEmail: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatal(err)
	}
	got := f.mail.to()
	if len(got) != 2 || contains(got, f.emails[f.owner]) || !contains(got, f.emails[f.barber]) || !contains(got, f.emails[f.manager]) || len(f.push.sent) != 0 {
		t.Fatalf("preferências ignoradas: e-mails %v, push %d", got, len(f.push.sent))
	}

	// Marcação cancelada depois de criada: o aviso de "nova marcação" tardio não sai; o de cancelamento só com estado cancelado.
	f.mail.sent, f.push.sent = nil, nil
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 2, EventBookingCancelled); err != nil || len(f.mail.sent) != 0 {
		t.Fatalf("cancelamento antes de cancelar: %v %d", err, len(f.mail.sent))
	}
	if _, err := f.pool.Exec(ctx, `UPDATE bookings SET status = 'cancelled', version = 2 WHERE id = $1`, f.booking); err != nil {
		t.Fatal(err)
	}
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil || len(f.mail.sent) != 0 {
		t.Fatalf("aviso de criação para marcação já cancelada: %v %d", err, len(f.mail.sent))
	}
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 2, EventBookingCancelled); err != nil {
		t.Fatal(err)
	}
	if len(f.mail.sent) == 0 || !strings.Contains(f.mail.sent[0].Subject, "Marcação cancelada") {
		t.Fatalf("cancelamento: %+v", f.mail.sent)
	}
	// Reagendamento com versão obsoleta é ignorado.
	f.mail.sent = nil
	if _, err := f.pool.Exec(ctx, `UPDATE bookings SET status = 'confirmed', version = 5 WHERE id = $1`, f.booking); err != nil {
		t.Fatal(err)
	}
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 3, EventBookingRescheduled); err != nil || len(f.mail.sent) != 0 {
		t.Fatalf("reagendamento obsoleto: %v %d", err, len(f.mail.sent))
	}
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 5, EventBookingRescheduled); err != nil || len(f.mail.sent) == 0 {
		t.Fatalf("reagendamento atual: %v %d", err, len(f.mail.sent))
	}
}

func TestIntegrationScheduleChangedExcludesActor(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// O gerente altera o horário do João: o barbeiro e o dono são avisados; o gerente não.
	if err := f.n.ScheduleChanged(ctx, f.tenant, f.pro, &f.manager, "weekly", "k1"); err != nil {
		t.Fatal(err)
	}
	if got := f.mail.to(); contains(got, f.emails[f.manager]) || !contains(got, f.emails[f.owner]) {
		t.Fatalf("destinatários: %v", got)
	}
	n := len(f.mail.sent)
	if err := f.n.ScheduleChanged(ctx, f.tenant, f.pro, &f.manager, "weekly", "k1"); err != nil || len(f.mail.sent) != n {
		t.Fatalf("a mesma alteração não se repete: %v", err)
	}
	if err := f.n.ScheduleChanged(ctx, f.tenant, f.pro, &f.manager, "exception", "k2"); err != nil || len(f.mail.sent) <= n {
		t.Fatalf("outra alteração avisa de novo: %v", err)
	}
}

func TestIntegrationTrialReminders(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	set := func(ends time.Time) {
		if _, err := f.pool.Exec(ctx, `INSERT INTO tenant_subscriptions (tenant_id, plan_key, status, trial_ends_at) VALUES ($1, 'solo', 'trialing', $2)
			ON CONFLICT (tenant_id) DO UPDATE SET trial_ends_at = $2, status = 'trialing'`, f.tenant, ends); err != nil {
			t.Fatal(err)
		}
	}
	run := func() {
		t.Helper()
		if err := f.n.CheckTrials(ctx, now); err != nil {
			t.Fatal(err)
		}
	}

	set(now.Add(30 * 24 * time.Hour)) // longe: nada
	run()
	if len(f.mail.sent) != 0 {
		t.Fatalf("trial longe não avisa: %d", len(f.mail.sent))
	}
	// Com 7 dias de experimentação, um registo novo (≈7 dias) não pode avisar logo no primeiro dia.
	set(now.Add(6*24*time.Hour + 20*time.Hour))
	run()
	if len(f.mail.sent) != 0 {
		t.Fatalf("um período recém-criado não avisa: %d", len(f.mail.sent))
	}
	set(now.Add(2*24*time.Hour + time.Hour)) // 3 dias: aviso "termina em 3 dias", só ao dono
	run()
	if len(f.mail.sent) != 1 || f.mail.sent[0].To != f.emails[f.owner] || !strings.Contains(f.mail.sent[0].Subject, "termina em 3 dias") {
		t.Fatalf("aviso de 3 dias: %+v", f.mail.sent)
	}
	run()
	run() // o job corre de hora a hora: não repete
	if len(f.mail.sent) != 1 {
		t.Fatalf("repetiu o aviso: %d", len(f.mail.sent))
	}
	set(now.Add(10 * time.Hour)) // amanhã
	run()
	if len(f.mail.sent) != 2 || !strings.Contains(f.mail.sent[1].Subject, "termina amanhã") {
		t.Fatalf("aviso de véspera: %+v", f.mail.sent)
	}
	set(now.Add(-time.Hour)) // terminou
	run()
	if len(f.mail.sent) != 3 || !strings.Contains(f.mail.sent[2].Subject, "terminou") || !strings.Contains(f.mail.sent[2].Text, "Não bloqueámos nada") {
		t.Fatalf("aviso de fim: %+v", f.mail.sent)
	}
	set(now.Add(-10 * 24 * time.Hour)) // terminou há muito: não incomoda
	f.mail.sent = nil
	run()
	if len(f.mail.sent) != 0 {
		t.Fatalf("trial antigo não avisa: %d", len(f.mail.sent))
	}
}

func TestIntegrationSkippedWhenChannelsUnavailable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.device(t, f.barber)
	f.mail.enabled, f.push.configured = false, false
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatalf("sem SMTP nem VAPID não é erro: %v", err)
	}
	if len(f.mail.sent) != 0 || len(f.push.sent) != 0 {
		t.Fatal("nada devia sair")
	}
	if r := f.rows(t, ``); r["email:skipped"] != 2 || r["push:skipped"] != 3 {
		t.Fatalf("histórico: %v", r)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Um e-mail recusado de forma definitiva (550) não pode ficar a falhar em loop: fica registado como ignorado,
// o job termina sem erro e os restantes destinatários e canais não são afetados.
func TestIntegrationRejectedEmailIsNotRetried(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad := f.emails[f.owner]
	f.mail.reject = map[string]bool{bad: true}
	f.device(t, f.barber)

	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatalf("uma recusa definitiva não deve devolver erro (o River repetiria o job): %v", err)
	}
	// Segunda execução (como um retry): não volta a tentar o endereço recusado.
	if err := f.n.BookingEvent(ctx, f.tenant, f.booking, 1, EventBookingCreated); err != nil {
		t.Fatal(err)
	}
	if f.mail.tries[bad] != 1 {
		t.Fatalf("o endereço recusado foi tentado %d vezes (esperava 1)", f.mail.tries[bad])
	}
	var status, reason string
	if err := f.pool.QueryRow(ctx, `SELECT status, COALESCE(skip_reason, '') FROM staff_notifications
		WHERE tenant_id = $1 AND user_id = $2 AND channel = 'email'`, f.tenant, f.owner).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if status != "skipped" || !strings.Contains(reason, "recusado") {
		t.Fatalf("estado do e-mail recusado: %q / %q", status, reason)
	}
	// O gerente e o push do barbeiro continuam a funcionar.
	if len(f.mail.sent) != 1 || f.mail.sent[0].To != f.emails[f.manager] {
		t.Fatalf("e-mails enviados: %v", f.mail.to())
	}
	if len(f.push.sent) != 1 {
		t.Fatalf("push enviados: %d", len(f.push.sent))
	}
}

func TestIntegrationInboxMessageFanOut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.device(t, f.barber)
	f.device(t, f.otherBarber)

	newConv := func(kind string, booking *uuid.UUID, ref any) uuid.UUID {
		var id uuid.UUID
		if err := f.pool.QueryRow(ctx, `INSERT INTO conversations (tenant_id, customer_id, booking_id, kind, reference_code)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`, f.tenant, f.customer, booking, kind, ref).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	newMsg := func(conv uuid.UUID, sender, kind, body string, staffUnread int) uuid.UUID {
		var id uuid.UUID
		if err := f.pool.QueryRow(ctx, `INSERT INTO messages (tenant_id, conversation_id, sender, kind, body) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			f.tenant, conv, sender, kind, body).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE conversations SET staff_unread = $2 WHERE id = $1`, conv, staffUnread); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// Pedido de horário sem profissional: só dono e gerente (e-mail por defeito) — nem o barbeiro nem a conta demo.
	reqConv := newConv("request", nil, "PD-TESTE0001")
	reqMsg := newMsg(reqConv, "customer", "request", "Pedido de horário: Corte.", 1)
	if err := f.n.MessageEvent(ctx, f.tenant, reqConv, reqMsg); err != nil {
		t.Fatal(err)
	}
	if got := f.mail.to(); len(got) != 2 || !contains(got, f.emails[f.owner]) || !contains(got, f.emails[f.manager]) {
		t.Fatalf("e-mails do pedido: %v", got)
	}
	if len(f.push.sent) != 0 {
		t.Fatalf("o barbeiro não devia ser avisado de um pedido sem profissional: %+v", f.push.sent)
	}
	// Repetir o job não reenvia.
	_ = f.n.MessageEvent(ctx, f.tenant, reqConv, reqMsg)
	if len(f.mail.sent) != 2 {
		t.Fatalf("duplicado: %d", len(f.mail.sent))
	}

	// Mensagem numa marcação do João: ele recebe push; dono e gerente e-mail na primeira por ler.
	bkConv := newConv("booking", &f.booking, nil)
	m1 := newMsg(bkConv, "customer", "text", "Posso chegar mais tarde amanhã?", 1)
	if err := f.n.MessageEvent(ctx, f.tenant, bkConv, m1); err != nil {
		t.Fatal(err)
	}
	if len(f.push.sent) != 1 || f.push.sent[0].Title != "Nova mensagem" || !strings.Contains(f.push.sent[0].Body, "Cliente Teste: Posso chegar") {
		t.Fatalf("push da mensagem: %+v", f.push.sent)
	}
	if len(f.mail.sent) != 4 {
		t.Fatalf("e-mails depois da 1.ª mensagem: %d", len(f.mail.sent))
	}
	// Mensagem seguinte sem ninguém ter lido: só push, sem novo e-mail.
	m2 := newMsg(bkConv, "customer", "text", "Ou às 11h?", 2)
	if err := f.n.MessageEvent(ctx, f.tenant, bkConv, m2); err != nil {
		t.Fatal(err)
	}
	if len(f.mail.sent) != 4 || len(f.push.sent) != 2 {
		t.Fatalf("2.ª mensagem por ler: e-mails=%d push=%d", len(f.mail.sent), len(f.push.sent))
	}
	// Mensagens da barbearia não avisam a equipa.
	m3 := newMsg(bkConv, "staff", "text", "Sem problema.", 0)
	if err := f.n.MessageEvent(ctx, f.tenant, bkConv, m3); err != nil || len(f.mail.sent) != 4 || len(f.push.sent) != 2 {
		t.Fatalf("mensagem da equipa: %v e-mails=%d push=%d", err, len(f.mail.sent), len(f.push.sent))
	}
	// Conversa apagada entretanto: ignora sem erro.
	if err := f.n.MessageEvent(ctx, f.tenant, uuid.New(), uuid.New()); err != nil {
		t.Fatalf("conversa inexistente: %v", err)
	}
	// Preferências respeitadas: o gerente desliga o e-mail de marcações.
	if err := SavePrefs(ctx, f.pool, f.tenant, f.manager, Prefs{BookingsPush: true, BookingsEmail: false, AccountEmail: true}); err != nil {
		t.Fatal(err)
	}
	m4 := newMsg(reqConv, "customer", "request", "Outro pedido.", 1)
	before := len(f.mail.sent)
	if err := f.n.MessageEvent(ctx, f.tenant, reqConv, m4); err != nil {
		t.Fatal(err)
	}
	if got := f.mail.sent[before:]; len(got) != 1 || got[0].To != f.emails[f.owner] {
		t.Fatalf("só o dono devia receber e-mail: %+v", got)
	}
}
