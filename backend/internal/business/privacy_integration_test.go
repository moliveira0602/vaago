package business

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/publicpage"
	"github.com/vaggo/backend/internal/security"
)

// RGPD: exportar e eliminar os dados de um cliente, e a agenda por intervalo (semana/mês).
func TestIntegrationCustomerPrivacyAndAgendaRange(t *testing.T) {
	dbName := os.Getenv("VAGGO_TEST_DB")
	if dbName == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
	}
	if !strings.HasPrefix(dbName, "vaggo_it_") {
		t.Fatal("VAGGO_TEST_DB deve apontar para uma base isolada")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ctx := context.Background()

	tenantID, otherTenant := uuid.New(), uuid.New()
	userOwner, userBarber, userOther := uuid.New(), uuid.New(), uuid.New()
	pro, otherPro := uuid.New(), uuid.New()
	victim, bystander := uuid.New(), uuid.New()
	pastDone, pastCancelled, future := uuid.New(), uuid.New(), uuid.New()
	password := "RgpdTeste2026!"
	hash, err := security.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	unique := strings.ReplaceAll(tenantID.String(), "-", "")[:12]
	phone := "+351910000" + unique[:3]
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, sql)
		}
	}
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Barbearia RGPD', 'active')`, tenantID, "rgpd-"+unique)
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Outra barbearia', 'active')`, otherTenant, "rgpd-o-"+unique)
	for id, name := range map[uuid.UUID]string{userOwner: "owner", userBarber: "barber", userOther: "other"} {
		exec(`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, $4)`, id, name+"-"+unique+"@test.local", hash, name)
	}
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, tenantID, userOwner)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'barber'::user_role)`, tenantID, userBarber)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, otherTenant, userOther)
	exec(`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, 'Barbeiro RGPD')`, pro, tenantID, userBarber)
	exec(`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Outro')`, otherPro, otherTenant)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = ANY($1)`, []uuid.UUID{tenantID, otherTenant})
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{userOwner, userBarber, userOther})
	})
	exec(`INSERT INTO customers (id, tenant_id, full_name, phone_e164, email, notes, marketing_opt_in, marketing_opt_in_at)
	      VALUES ($1, $2, 'Maria Segredo', $3, 'maria.segredo@example.com', 'alérgica a perfumes', true, now())`, victim, tenantID, phone)
	exec(`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Outro Cliente', '+351920000999')`, bystander, tenantID)

	day := time.Now().UTC().Truncate(24 * time.Hour)
	book := func(id, customer uuid.UUID, status string, startsAt time.Time, code string) {
		exec(`INSERT INTO bookings (id, tenant_id, customer_id, professional_id, reference_code, status, starts_at, ends_at, total_duration_minutes, total_price_cents, paid_cents)
		      VALUES ($1, $2, $3, $4, $5, $6::booking_status, $7, $8, 30, 1800, 1800)`,
			id, tenantID, customer, pro, code+unique, status, startsAt, startsAt.Add(30*time.Minute))
	}
	book(pastDone, victim, "completed", day.Add(-10*24*time.Hour).Add(10*time.Hour), "RG1-")
	book(pastCancelled, victim, "cancelled", day.Add(-5*24*time.Hour).Add(10*time.Hour), "RG2-")
	book(future, victim, "confirmed", day.Add(5*24*time.Hour).Add(10*time.Hour), "RG3-")
	exec(`UPDATE bookings SET cancellation_reason = 'vou ao médico, tel 910000000' WHERE id = $1`, pastCancelled)
	exec(`INSERT INTO booking_events (tenant_id, booking_id, event_type, actor_type, payload)
	      VALUES ($1, $2, 'booking_cancelled', 'customer', jsonb_build_object('reason', 'vou ao médico, tel 910000000', 'keep', 'x'))`, tenantID, pastCancelled)
	serviceID := uuid.New()
	exec(`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'Corte', 30, 1800)`, serviceID, tenantID)
	exec(`INSERT INTO booking_services (tenant_id, booking_id, service_id, service_name_snapshot, duration_minutes_snapshot, price_cents_snapshot)
	      VALUES ($1, $2, $3, 'Corte', 30, 1800)`, tenantID, pastDone, serviceID)
	exec(`INSERT INTO reviews (tenant_id, booking_id, customer_id, professional_id, rating, comment) VALUES ($1, $2, $3, $4, 5, 'Excelente, falem com a Maria')`, tenantID, pastDone, victim, pro)
	exec(`INSERT INTO booking_access_tokens (tenant_id, booking_id, token_hash, expires_at) VALUES ($1, $2, $3, now() + interval '30 days')`, tenantID, pastDone, []byte("token-"+unique))
	exec(`INSERT INTO phone_recovery_codes (tenant_id, phone_e164, code_hash, expires_at) VALUES ($1, $2, $3, now() + interval '1 hour')`, tenantID, phone, []byte("code"))
	exec(`INSERT INTO notification_preferences (tenant_id, customer_id) VALUES ($1, $2)`, tenantID, victim)
	deviceID := uuid.New()
	exec(`INSERT INTO devices (id, tenant_id, customer_id, platform) VALUES ($1, $2, $3, 'android')`, deviceID, tenantID, victim)
	exec(`INSERT INTO push_subscriptions (tenant_id, device_id, endpoint, endpoint_hash, p256dh_key, auth_key)
	      VALUES ($1, $2, $3, $4, 'k', 'a')`, tenantID, deviceID, "https://fcm.googleapis.com/fcm/send/"+unique, []byte("hash-"+unique))

	// Mensagens trocadas com o cliente (têm de entrar na exportação e desaparecer na eliminação).
	convID := uuid.New()
	exec(`INSERT INTO conversations (id, tenant_id, customer_id, kind, reference_code) VALUES ($1, $2, $3, 'request', $4)`, convID, tenantID, victim, "PD-RG"+unique[:6])
	exec(`INSERT INTO messages (tenant_id, conversation_id, sender, kind, body) VALUES ($1, $2, 'customer', 'request', 'Pedido de horário: Corte. Falem para 910000000')`, tenantID, convID)
	exec(`INSERT INTO conversation_tokens (tenant_id, conversation_id, token_hash, expires_at) VALUES ($1, $2, $3, now() + interval '30 days')`, tenantID, convID, []byte("ctok-"+unique))

	authSvc := auth.NewService(pool, false)
	h := NewHandler(pool, NewSSEBroker()).WithPublicPages(publicpage.Config{BaseDomain: "vaago.online"})
	router := chi.NewRouter()
	router.Post("/auth/login", authSvc.LoginHandler())
	router.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Get("/business/agenda", h.AgendaHandler())
		r.Get("/business/customers", h.CustomersHandler())
		r.Get("/business/customers/{id}/export", h.ExportCustomerHandler())
		r.Post("/business/customers/{id}/erase", h.EraseCustomerHandler())
		r.Get("/business/settings", h.GetSettingsHandler())
		r.Put("/business/settings", h.UpdateSettingsHandler())
	})
	call := func(c *http.Cookie, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(""))
		if c != nil {
			req.AddCookie(c)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	login := func(who string) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"email": who + "-" + unique + "@test.local", "password": password})
		req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBuffer(body))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK || len(res.Result().Cookies()) == 0 {
			t.Fatalf("login %s: %d %s", who, res.Code, res.Body.String())
		}
		return res.Result().Cookies()[0]
	}
	owner, barber, other := login("owner"), login("barber"), login("other")
	exportURL := "/business/customers/" + victim.String() + "/export"
	eraseURL := "/business/customers/" + victim.String() + "/erase"

	// Definições: cada interruptor muda só o seu campo (o outro não volta ao valor por defeito).
	exec(`INSERT INTO tenant_settings (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, tenantID)
	put := func(c *http.Cookie, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/business/settings", bytes.NewBufferString(body))
		req.AddCookie(c)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	if res := put(barber, `{"messagesEnabled":false}`); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro alterou as definições: %d", res.Code)
	}
	if res := call(owner, http.MethodGet, "/business/settings"); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"messagesEnabled":true`) || !strings.Contains(res.Body.String(), `"requireBookingApproval":false`) {
		t.Fatalf("definições por defeito: %d %s", res.Code, res.Body.String())
	}
	if res := put(owner, `{"requireBookingApproval":true}`); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"messagesEnabled":true`) || !strings.Contains(res.Body.String(), `"requireBookingApproval":true`) {
		t.Fatalf("ligar a aprovação não pode desligar as mensagens: %d %s", res.Code, res.Body.String())
	}
	if res := put(owner, `{"messagesEnabled":false}`); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"messagesEnabled":false`) || !strings.Contains(res.Body.String(), `"requireBookingApproval":true`) {
		t.Fatalf("desligar as mensagens não pode mexer na aprovação: %d %s", res.Code, res.Body.String())
	}
	if res := put(owner, `{}`); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"messagesEnabled":false`) || !strings.Contains(res.Body.String(), `"requireBookingApproval":true`) {
		t.Fatalf("pedido vazio não altera nada: %d %s", res.Code, res.Body.String())
	}
	exec(`UPDATE tenant_settings SET require_booking_approval = false, messages_enabled = true WHERE tenant_id = $1`, tenantID)

	// Permissões: o barbeiro e outra barbearia não acedem.
	for name, c := range map[string]*http.Cookie{"barbeiro": barber} {
		if res := call(c, http.MethodGet, exportURL); res.Code != http.StatusForbidden {
			t.Fatalf("%s exportou: %d", name, res.Code)
		}
		if res := call(c, http.MethodPost, eraseURL); res.Code != http.StatusForbidden {
			t.Fatalf("%s eliminou: %d", name, res.Code)
		}
	}
	if res := call(other, http.MethodGet, exportURL); res.Code != http.StatusNotFound {
		t.Fatalf("outra barbearia exportou: %d", res.Code)
	}
	if res := call(other, http.MethodPost, eraseURL); res.Code != http.StatusNotFound {
		t.Fatalf("outra barbearia eliminou: %d", res.Code)
	}
	if res := call(owner, http.MethodGet, "/business/customers/nao-e-uuid/export"); res.Code != http.StatusBadRequest {
		t.Fatalf("id inválido: %d", res.Code)
	}

	// Exportação: contém os dados pessoais e as marcações, e não as credenciais de push.
	res := call(owner, http.MethodGet, exportURL)
	if res.Code != http.StatusOK || !strings.Contains(res.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("exportação: %d %v", res.Code, res.Header())
	}
	for _, want := range []string{"Maria Segredo", phone, "maria.segredo@example.com", "alérgica a perfumes", "RG1-" + unique, "Excelente, falem com a Maria", "vou ao médico", "Corte", "Pedido de horário: Corte. Falem para 910000000"} {
		if !strings.Contains(res.Body.String(), want) {
			t.Fatalf("exportação sem %q: %s", want, res.Body.String())
		}
	}
	for _, secret := range []string{"fcm.googleapis.com", "p256dh", "Outro Cliente", "920000999"} {
		if strings.Contains(res.Body.String(), secret) {
			t.Fatalf("exportação com dados que não devia ter (%q): %s", secret, res.Body.String())
		}
	}

	// Eliminação recusada enquanto houver marcações por concluir; nada é alterado.
	if res := call(owner, http.MethodPost, eraseURL); res.Code != http.StatusConflict {
		t.Fatalf("eliminação com marcação futura: %d %s", res.Code, res.Body.String())
	}
	var name string
	if err := pool.QueryRow(ctx, `SELECT full_name FROM customers WHERE id = $1`, victim).Scan(&name); err != nil || name != "Maria Segredo" {
		t.Fatalf("o cliente foi alterado apesar do 409: %q %v", name, err)
	}

	// Com a marcação cancelada, a eliminação anonimiza tudo o que é pessoal.
	exec(`UPDATE bookings SET status = 'cancelled' WHERE id = $1`, future)
	if res := call(owner, http.MethodPost, eraseURL); res.Code != http.StatusOK {
		t.Fatalf("eliminação: %d %s", res.Code, res.Body.String())
	}
	var fullName, ph string
	var email, notes *string
	var marketing bool
	var erased *time.Time
	if err := pool.QueryRow(ctx, `SELECT full_name, phone_e164, email, notes, marketing_opt_in, erased_at FROM customers WHERE id = $1`, victim).
		Scan(&fullName, &ph, &email, &notes, &marketing, &erased); err != nil {
		t.Fatal(err)
	}
	if fullName != "Cliente removido" || strings.Contains(ph, "910000") || email != nil || notes != nil || marketing || erased == nil {
		t.Fatalf("cliente não anonimizado: %q %q %v %v %v %v", fullName, ph, email, notes, marketing, erased)
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for what, n := range map[string]int{
		"dispositivos":            count(`SELECT COUNT(*) FROM devices WHERE customer_id = $1`, victim),
		"subscrições push":        count(`SELECT COUNT(*) FROM push_subscriptions WHERE tenant_id = $1 AND device_id = $2`, tenantID, deviceID),
		"preferências":            count(`SELECT COUNT(*) FROM notification_preferences WHERE customer_id = $1`, victim),
		"códigos de recuperação":  count(`SELECT COUNT(*) FROM phone_recovery_codes WHERE tenant_id = $1 AND phone_e164 = $2`, tenantID, phone),
		"motivo de cancelamento":  count(`SELECT COUNT(*) FROM bookings WHERE customer_id = $1 AND cancellation_reason IS NOT NULL`, victim),
		"motivo nos eventos":      count(`SELECT COUNT(*) FROM booking_events WHERE booking_id = $1 AND payload ? 'reason'`, pastCancelled),
		"comentário da avaliação": count(`SELECT COUNT(*) FROM reviews WHERE customer_id = $1 AND comment IS NOT NULL`, victim),
		"ligações ativas":         count(`SELECT COUNT(*) FROM booking_access_tokens WHERE booking_id = $1 AND revoked_at IS NULL`, pastDone),
	} {
		if n != 0 {
			t.Fatalf("ficaram dados por eliminar (%s): %d", what, n)
		}
	}
	// As conversas (mensagens, propostas, ligações de acesso) desaparecem por completo.
	if n := count(`SELECT COUNT(*) FROM conversations WHERE customer_id = $1`, victim); n != 0 {
		t.Fatalf("conversas por eliminar: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM messages WHERE conversation_id = $1`, convID); n != 0 {
		t.Fatalf("mensagens por eliminar: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM conversation_tokens WHERE conversation_id = $1`, convID); n != 0 {
		t.Fatalf("ligações de acesso por eliminar: %d", n)
	}
	// O registo comercial mantém-se, sem ligação a uma pessoa.
	if n := count(`SELECT COUNT(*) FROM bookings WHERE customer_id = $1`, victim); n != 3 {
		t.Fatalf("marcações apagadas: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM reviews WHERE customer_id = $1 AND rating = 5`, victim); n != 1 {
		t.Fatalf("a classificação deve manter-se, sem comentário: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM booking_events WHERE booking_id = $1 AND payload->>'keep' = 'x'`, pastCancelled); n != 1 {
		t.Fatalf("o resto do evento deve manter-se: %d", n)
	}
	// Outro cliente da mesma barbearia não é tocado.
	if n := count(`SELECT COUNT(*) FROM customers WHERE id = $1 AND full_name = 'Outro Cliente' AND erased_at IS NULL`, bystander); n != 1 {
		t.Fatal("outro cliente foi afetado")
	}
	// Auditoria sem dados pessoais; repetir dá 410; exportar dá 410.
	if n := count(`SELECT COUNT(*) FROM audit_logs WHERE tenant_id = $1 AND action IN ('customer.erased','customer.data_exported') AND metadata::text !~ '(Maria|910000|segredo)'`, tenantID); n != 2 {
		t.Fatalf("auditoria esperada (exportar + eliminar): %d", n)
	}
	if res := call(owner, http.MethodPost, eraseURL); res.Code != http.StatusGone {
		t.Fatalf("segunda eliminação: %d", res.Code)
	}
	if res := call(owner, http.MethodGet, exportURL); res.Code != http.StatusGone {
		t.Fatalf("exportar eliminado: %d", res.Code)
	}
	// Deixa de aparecer na lista de clientes; o número antigo fica livre para um novo cliente.
	if res := call(owner, http.MethodGet, "/business/customers"); res.Code != http.StatusOK || strings.Contains(res.Body.String(), victim.String()) || !strings.Contains(res.Body.String(), bystander.String()) {
		t.Fatalf("lista de clientes: %d %s", res.Code, res.Body.String())
	}
	exec(`INSERT INTO customers (tenant_id, full_name, phone_e164) VALUES ($1, 'Novo com o mesmo número', $2)`, tenantID, phone)

	// Agenda por intervalo (semana/mês).
	d := func(offset int) string { return day.AddDate(0, 0, offset).Format("2006-01-02") }
	res = call(owner, http.MethodGet, fmt.Sprintf("/business/agenda?from=%s&to=%s", d(-12), d(-3)))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), pastDone.String()) || !strings.Contains(res.Body.String(), pastCancelled.String()) || strings.Contains(res.Body.String(), future.String()) {
		t.Fatalf("intervalo: %d %s", res.Code, res.Body.String())
	}
	res = call(owner, http.MethodGet, fmt.Sprintf("/business/agenda?from=%s&to=%s", d(-10), d(5)))
	for _, id := range []uuid.UUID{pastDone, pastCancelled, future} {
		if !strings.Contains(res.Body.String(), id.String()) {
			t.Fatalf("intervalo longo sem %s: %s", id, res.Body.String())
		}
	}
	if strings.Contains(res.Body.String(), "removido:") || strings.Contains(res.Body.String(), "910000") {
		t.Fatalf("a agenda expõe o marcador ou o número do cliente eliminado: %s", res.Body.String())
	}
	if !strings.Contains(res.Body.String(), "Cliente removido") {
		t.Fatalf("a agenda deve mostrar o cliente anonimizado: %s", res.Body.String())
	}
	// 42 dias é o máximo (um mês em grelha de 6 semanas), mesmo atravessando a mudança de hora de Lisboa.
	for _, span := range [][2]string{{d(0), d(41)}, {"2027-03-01", "2027-04-11"}, {"2026-10-12", "2026-11-22"}} {
		if res := call(owner, http.MethodGet, "/business/agenda?from="+span[0]+"&to="+span[1]); res.Code != http.StatusOK {
			t.Fatalf("intervalo de 42 dias %v recusado: %d %s", span, res.Code, res.Body.String())
		}
	}
	for _, bad := range []string{
		fmt.Sprintf("from=%s&to=%s", d(0), d(42)),
		fmt.Sprintf("from=%s&to=%s", d(5), d(-5)), fmt.Sprintf("from=%s&to=%s", d(0), d(60)),
		"from=2026-13-01&to=2026-13-05", fmt.Sprintf("from=%s", d(0)),
	} {
		if res := call(owner, http.MethodGet, "/business/agenda?"+bad); res.Code != http.StatusBadRequest {
			t.Fatalf("intervalo inválido %q devolveu %d", bad, res.Code)
		}
	}
	// O barbeiro só vê as suas marcações no intervalo (todas as do fixture são do mesmo profissional).
	if res := call(barber, http.MethodGet, fmt.Sprintf("/business/agenda?from=%s&to=%s", d(-10), d(5))); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), pastDone.String()) {
		t.Fatalf("agenda do barbeiro: %d", res.Code)
	}
}
