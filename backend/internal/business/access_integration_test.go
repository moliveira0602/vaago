package business

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/publicpage"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/security"
)

func TestIntegrationIndividualBarberAccess(t *testing.T) {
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
	tenantID, proA, proB, proC := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	userOwner, userA, userB := uuid.New(), uuid.New(), uuid.New()
	customerID, bookingA, bookingB := uuid.New(), uuid.New(), uuid.New()
	password := "BarbeiroTeste2026!"
	hash, err := security.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	unique := strings.ReplaceAll(tenantID.String(), "-", "")[:12]
	queries := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Barbearia teste', 'active')`, []any{tenantID, "barber-test-" + unique}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, $4)`, []any{userOwner, "owner-" + unique + "@test.local", hash, "Gestor teste"}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, $4)`, []any{userA, "a-" + unique + "@test.local", hash, "Barbeiro A"}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, $4)`, []any{userB, "b-" + unique + "@test.local", hash, "Barbeiro B"}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, $3::user_role)`, []any{tenantID, userOwner, "owner"}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, $3::user_role)`, []any{tenantID, userA, "barber"}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, $3::user_role)`, []any{tenantID, userB, "barber"}},
		{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, $4)`, []any{proA, tenantID, userA, "Barbeiro A"}},
		{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, $4)`, []any{proB, tenantID, userB, "Barbeiro B"}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Barbeiro C')`, []any{proC, tenantID}},
		{`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Cliente teste', '+351910000001')`, []any{customerID, tenantID}},
	}
	for _, query := range queries {
		if _, err := pool.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, tenantID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{userOwner, userA, userB})
	})
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(36 * time.Hour)
	for i, item := range []struct{ id, pro uuid.UUID }{{bookingA, proA}, {bookingB, proB}} {
		_, err := pool.Exec(ctx, `INSERT INTO bookings (id, tenant_id, customer_id, professional_id, reference_code, starts_at, ends_at, total_duration_minutes, total_price_cents)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 30, 1800)`, item.id, tenantID, customerID, item.pro, fmt.Sprintf("TEST-%s-%d", unique, i), start.Add(time.Duration(i)*time.Hour), start.Add(time.Duration(i)*time.Hour+30*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
	}

	authSvc := auth.NewService(pool, false)
	h := NewHandler(pool, NewSSEBroker()).WithPublicPages(publicpage.Config{BaseDomain: "vaago.online"}).WithStaffNotify(nil, &fakePusher{})
	router := chi.NewRouter()
	router.Post("/auth/login", authSvc.LoginHandler())
	router.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Get("/auth/me", authSvc.MeHandler())
		r.Post("/auth/password", authSvc.ChangePasswordHandler())
		r.Get("/business/notifications", h.GetNotificationsHandler())
		r.Put("/business/notifications/prefs", h.UpdateNotificationPrefsHandler())
		r.Post("/business/notifications/subscribe", h.SubscribeNotificationsHandler())
		r.Delete("/business/notifications/subscribe", h.UnsubscribeNotificationsHandler())
		r.Post("/business/notifications/test", h.TestNotificationHandler())
		r.Get("/business/share", h.GetShareHandler())
		r.Get("/business/share/qr.png", h.GetShareQRHandler())
		r.Get("/business/dashboard", h.DashboardHandler())
		r.Get("/business/agenda", h.AgendaHandler())
		r.Get("/business/customers", h.CustomersHandler())
		r.Get("/business/professionals/access", h.ListProfessionalAccessHandler())
		r.Post("/business/professionals/{id}/access", h.CreateProfessionalAccessHandler())
		r.Post("/business/professionals", h.CreateProfessionalHandler())
		r.Put("/business/professionals/{id}", h.UpdateProfessionalHandler())
		r.Get("/business/professionals/{id}/schedule", h.GetScheduleHandler())
		r.Put("/business/professionals/{id}/schedule", h.SaveScheduleHandler())
		r.Get("/business/professionals/{id}/exceptions", h.ListScheduleExceptionsHandler())
		r.Post("/business/professionals/{id}/exceptions", h.CreateScheduleExceptionHandler())
		r.Put("/business/professionals/{id}/exceptions/{exceptionId}", h.UpdateScheduleExceptionHandler())
		r.Delete("/business/professionals/{id}/exceptions/{exceptionId}", h.DeleteScheduleExceptionHandler())
		r.Get("/business/services", h.ListServicesHandler())
		r.Post("/business/services", h.CreateServiceHandler())
		r.Put("/business/services/{id}", h.UpdateServiceHandler())
		r.Patch("/business/bookings/{id}/status", h.UpdateBookingStatusHandler())
	})
	call := func(cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	login := func(email, pass string) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"email": email, "password": pass})
		res := call(nil, http.MethodPost, "/auth/login", string(body))
		if res.Code != http.StatusOK || len(res.Result().Cookies()) == 0 {
			t.Fatalf("login %s: %d %s", email, res.Code, res.Body.String())
		}
		return res.Result().Cookies()[0]
	}
	owner := login("owner-"+unique+"@test.local", password)
	a := login("a-"+unique+"@test.local", password)
	b := login("b-"+unique+"@test.local", password)
	date := url.QueryEscape(start.Format("2006-01-02"))
	for _, tc := range []struct {
		cookie     *http.Cookie
		own, other uuid.UUID
	}{
		{a, bookingA, bookingB}, {b, bookingB, bookingA},
	} {
		res := call(tc.cookie, http.MethodGet, "/business/agenda?date="+date, "")
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), tc.own.String()) || strings.Contains(res.Body.String(), tc.other.String()) {
			t.Fatalf("agenda isolada: %d %s", res.Code, res.Body.String())
		}
		if res := call(tc.cookie, http.MethodGet, "/business/customers", ""); res.Code != http.StatusForbidden {
			t.Fatalf("barbeiro consultou clientes: %d", res.Code)
		}
		if res := call(tc.cookie, http.MethodGet, "/business/professionals/access", ""); res.Code != http.StatusForbidden {
			t.Fatalf("barbeiro consultou acessos: %d", res.Code)
		}
		if res := call(tc.cookie, http.MethodPatch, "/business/bookings/"+tc.other.String()+"/status", `{"status":"checked_in"}`); res.Code != http.StatusNotFound {
			t.Fatalf("barbeiro alterou marcação alheia: %d", res.Code)
		}
		if res := call(tc.cookie, http.MethodPatch, "/business/bookings/"+tc.own.String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusForbidden {
			t.Fatalf("barbeiro cancelou marcação: %d", res.Code)
		}
	}
	if res := call(a, http.MethodPatch, "/business/bookings/"+bookingA.String()+"/status", `{"status":"checked_in"}`); res.Code != http.StatusNoContent {
		t.Fatalf("atualizar marcação própria: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodGet, "/business/agenda?date="+date, ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), bookingA.String()) || !strings.Contains(res.Body.String(), bookingB.String()) {
		t.Fatalf("agenda da gestão: %d %s", res.Code, res.Body.String())
	}
	// Notificações da equipa: cada pessoa gere as suas (barbeiro incluído).
	type notifState struct {
		PushConfigured bool `json:"pushConfigured"`
		Devices        int
		Prefs          struct{ BookingsPush, BookingsEmail, AccountEmail, MarketingEmail bool }
	}
	state := func(cookie *http.Cookie) notifState {
		t.Helper()
		res := call(cookie, http.MethodGet, "/business/notifications", "")
		var st notifState
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &st) != nil {
			t.Fatalf("estado das notificações: %d %s", res.Code, res.Body.String())
		}
		return st
	}
	if st := state(owner); !st.Prefs.BookingsEmail || !st.Prefs.BookingsPush || !st.Prefs.AccountEmail || st.Prefs.MarketingEmail || !st.PushConfigured {
		t.Fatalf("valores por defeito do dono: %+v", st)
	}
	if st := state(a); st.Prefs.BookingsEmail || !st.Prefs.BookingsPush || st.Prefs.AccountEmail {
		t.Fatalf("valores por defeito do barbeiro: %+v", st)
	}
	endpoint := "https://fcm.googleapis.com/fcm/send/" + unique
	sub := `{"endpoint":"` + endpoint + `","p256dh":"BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA","auth":"tBHItJI5svbpez7KI4CCXg","platform":"android","isStandalone":true}`
	for name, bad := range map[string]string{
		"http":       `{"endpoint":"http://fcm.googleapis.com/x","p256dh":"k","auth":"a"}`,
		"localhost":  `{"endpoint":"https://localhost/x","p256dh":"k","auth":"a"}`,
		"ip privado": `{"endpoint":"https://10.0.0.1/x","p256dh":"k","auth":"a"}`,
		"sem chaves": `{"endpoint":"` + endpoint + `","p256dh":"","auth":""}`,
	} {
		if res := call(a, http.MethodPost, "/business/notifications/subscribe", bad); res.Code != http.StatusBadRequest {
			t.Errorf("subscrição inválida aceite (%s): %d", name, res.Code)
		}
	}
	for i := 0; i < 2; i++ { // registar duas vezes o mesmo dispositivo não duplica
		if res := call(a, http.MethodPost, "/business/notifications/subscribe", sub); res.Code != http.StatusCreated {
			t.Fatalf("subscrever: %d %s", res.Code, res.Body.String())
		}
	}
	var deviceRows int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE tenant_id = $1 AND user_id = $2`, tenantID, userA).Scan(&deviceRows)
	if st := state(a); st.Devices != 1 || deviceRows != 1 {
		t.Fatalf("dispositivos: %d ativos, %d linhas", st.Devices, deviceRows)
	}
	if st := state(owner); st.Devices != 0 {
		t.Fatalf("o dono não vê os dispositivos do barbeiro: %d", st.Devices)
	}
	if res := call(a, http.MethodPost, "/business/notifications/test", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"sent":1`) {
		t.Fatalf("push de teste: %d %s", res.Code, res.Body.String())
	}
	if res := call(a, http.MethodPost, "/business/notifications/test", ""); res.Code != http.StatusTooManyRequests {
		t.Fatalf("push de teste repetido: %d", res.Code)
	}
	// Preferências: o barbeiro liga o e-mail, mas não consegue ligar os avisos da conta/subscrição.
	if res := call(a, http.MethodPut, "/business/notifications/prefs", `{"bookingsPush":false,"bookingsEmail":true,"accountEmail":true}`); res.Code != http.StatusOK {
		t.Fatalf("guardar preferências: %d", res.Code)
	}
	if st := state(a); st.Prefs.BookingsPush || !st.Prefs.BookingsEmail || st.Prefs.AccountEmail {
		t.Fatalf("preferências do barbeiro: %+v", st.Prefs)
	}
	if res := call(owner, http.MethodPut, "/business/notifications/prefs", `{"bookingsPush":true,"bookingsEmail":false,"accountEmail":false}`); res.Code != http.StatusOK {
		t.Fatalf("preferências do dono: %d", res.Code)
	}
	if st := state(owner); st.Prefs.BookingsEmail || st.Prefs.AccountEmail || st.Prefs.MarketingEmail {
		t.Fatalf("preferências do dono: %+v", st.Prefs)
	}
	// Só o próprio remove o seu dispositivo.
	if res := call(owner, http.MethodDelete, "/business/notifications/subscribe", `{"endpoint":"`+endpoint+`"}`); res.Code != http.StatusNoContent {
		t.Fatalf("remover (alheio): %d", res.Code)
	}
	if st := state(a); st.Devices != 1 {
		t.Fatalf("o dono removeu o dispositivo do barbeiro: %d", st.Devices)
	}
	if res := call(a, http.MethodDelete, "/business/notifications/subscribe", `{"endpoint":"`+endpoint+`"}`); res.Code != http.StatusNoContent {
		t.Fatalf("remover: %d", res.Code)
	}
	if st := state(a); st.Devices != 0 {
		t.Fatalf("dispositivo continua ativo: %d", st.Devices)
	}
	if res := call(nil, http.MethodGet, "/business/notifications", ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("sem sessão: %d", res.Code)
	}

	// Partilha da página pública: só dono/gerente; o barbeiro não vê o link de gestão.
	res := call(owner, http.MethodGet, "/business/share", "")
	var share struct {
		Slug, PageURL, BookingURL, WhatsAppURL, EmbedSnippet string
	}
	_ = json.Unmarshal(res.Body.Bytes(), &share)
	if res.Code != http.StatusOK || share.PageURL != "https://vaago.online/b/barber-test-"+unique || !strings.Contains(share.WhatsAppURL, "wa.me") || !strings.Contains(share.EmbedSnippet, share.PageURL) {
		t.Fatalf("partilha da gestão: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodGet, "/business/share/qr.png", ""); res.Code != http.StatusOK || res.Header().Get("Content-Type") != "image/png" || res.Body.Len() < 100 {
		t.Fatalf("QR da gestão: %d", res.Code)
	}
	if res := call(a, http.MethodGet, "/business/share", ""); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro viu a partilha: %d", res.Code)
	}
	if res := call(a, http.MethodGet, "/business/share/qr.png", ""); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro obteve o QR: %d", res.Code)
	}
	if res := call(a, http.MethodPost, "/business/professionals", `{"name":"Outro barbeiro","isActive":true}`); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro criou profissional: %d", res.Code)
	}
	if res := call(owner, http.MethodPut, "/business/professionals/"+proA.String(), `{"name":"Barbeiro A","isActive":false}`); res.Code != http.StatusConflict {
		t.Fatalf("desativou profissional com marcação futura: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodPost, "/business/professionals", `{"name":"Novo profissional","specialty":"Corte","isActive":true}`); res.Code != http.StatusCreated {
		t.Fatalf("gestão não criou profissional: %d %s", res.Code, res.Body.String())
	}
	schedule := `{"days":[{"dayOfWeek":0,"windows":[],"breaks":[]},{"dayOfWeek":1,"windows":[{"start":"09:00","end":"18:00"}],"breaks":[{"start":"13:00","end":"14:00"}]},{"dayOfWeek":2,"windows":[],"breaks":[]},{"dayOfWeek":3,"windows":[],"breaks":[]},{"dayOfWeek":4,"windows":[],"breaks":[]},{"dayOfWeek":5,"windows":[],"breaks":[]},{"dayOfWeek":6,"windows":[],"breaks":[]}]}`
	if res := call(a, http.MethodPut, "/business/professionals/"+proC.String()+"/schedule", schedule); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro alterou horário: %d", res.Code)
	}
	if res := call(owner, http.MethodPut, "/business/professionals/"+proC.String()+"/schedule", schedule); res.Code != http.StatusNoContent {
		t.Fatalf("gestão não guardou horário: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodGet, "/business/professionals/"+proC.String()+"/schedule", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"start":"13:00"`) {
		t.Fatalf("horário não foi lido: %d %s", res.Code, res.Body.String())
	}
	loc, err := time.LoadLocation("Europe/Lisbon")
	if err != nil {
		t.Fatal(err)
	}
	localTime := func(value time.Time) string { return value.In(loc).Format("2006-01-02T15:04") }
	exceptionBody := fmt.Sprintf(`{"startsAtLocal":"%s","endsAtLocal":"%s","reason":"Férias"}`, localTime(start), localTime(start.Add(time.Hour)))
	if res := call(a, http.MethodPost, "/business/professionals/"+proC.String()+"/exceptions", exceptionBody); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro criou ausência: %d", res.Code)
	}
	if res := call(owner, http.MethodPost, "/business/professionals/"+proA.String()+"/exceptions", exceptionBody); res.Code != http.StatusConflict {
		t.Fatalf("ausência sobre marcação aceite: %d %s", res.Code, res.Body.String())
	}
	exceptionRes := call(owner, http.MethodPost, "/business/professionals/"+proC.String()+"/exceptions", exceptionBody)
	if exceptionRes.Code != http.StatusCreated {
		t.Fatalf("ausência não criada: %d %s", exceptionRes.Code, exceptionRes.Body.String())
	}
	var createdException struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(exceptionRes.Body.Bytes(), &createdException); err != nil || createdException.ID == uuid.Nil {
		t.Fatalf("id da ausência inválido: %v", err)
	}
	baseExceptionPath := "/business/professionals/" + proC.String() + "/exceptions"
	if res := call(owner, http.MethodGet, baseExceptionPath, ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), createdException.ID.String()) {
		t.Fatalf("ausência não listada: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodPut, baseExceptionPath+"/"+createdException.ID.String(), exceptionBody); res.Code != http.StatusOK {
		t.Fatalf("ausência não atualizada: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodDelete, baseExceptionPath+"/"+createdException.ID.String(), ""); res.Code != http.StatusNoContent {
		t.Fatalf("ausência não removida: %d %s", res.Code, res.Body.String())
	}
	serviceBody := fmt.Sprintf(`{"name":"Novo corte","description":"Teste","durationMinutes":30,"bufferBeforeMinutes":5,"bufferAfterMinutes":5,"priceCents":2000,"isActive":true,"professionalIds":["%s"]}`, proC)
	if res := call(a, http.MethodPost, "/business/services", serviceBody); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro criou serviço: %d", res.Code)
	}
	serviceRes := call(owner, http.MethodPost, "/business/services", serviceBody)
	if serviceRes.Code != http.StatusCreated {
		t.Fatalf("gestão não criou serviço: %d %s", serviceRes.Code, serviceRes.Body.String())
	}
	if res := call(owner, http.MethodGet, "/business/services", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Novo corte") {
		t.Fatalf("serviço não foi listado: %d %s", res.Code, res.Body.String())
	}
	if res := call(owner, http.MethodPut, "/business/services/"+uuid.NewString(), serviceBody); res.Code != http.StatusNotFound {
		t.Fatalf("edição de serviço inexistente: %d", res.Code)
	}
	otherTenant, otherProfessional := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Outra barbearia', 'active')`, otherTenant, "catalog-other-"+unique); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, otherTenant) })
	if _, err := pool.Exec(ctx, `INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Outro profissional')`, otherProfessional, otherTenant); err != nil {
		t.Fatal(err)
	}
	if res := call(owner, http.MethodGet, "/business/professionals/"+otherProfessional.String()+"/schedule", ""); res.Code != http.StatusNotFound {
		t.Fatalf("gestão leu horário de outro tenant: %d", res.Code)
	}
	foreignBody := fmt.Sprintf(`{"name":"Serviço externo","durationMinutes":30,"bufferBeforeMinutes":0,"bufferAfterMinutes":0,"priceCents":1000,"isActive":true,"professionalIds":["%s"]}`, otherProfessional)
	if res := call(owner, http.MethodPost, "/business/services", foreignBody); res.Code != http.StatusBadRequest {
		t.Fatalf("gestão associou profissional de outro tenant: %d %s", res.Code, res.Body.String())
	}
	newEmail := "c-" + unique + "@test.local"
	defer func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE email = $1`, newEmail) }()
	createBody, _ := json.Marshal(map[string]string{"email": newEmail, "password": password})
	if res := call(a, http.MethodPost, "/business/professionals/"+proC.String()+"/access", string(createBody)); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro criou acesso: %d", res.Code)
	}
	if res := call(owner, http.MethodPost, "/business/professionals/"+proC.String()+"/access", string(createBody)); res.Code != http.StatusCreated {
		t.Fatalf("gestão criou acesso: %d %s", res.Code, res.Body.String())
	}
	c := login(newEmail, password)
	res = call(c, http.MethodGet, "/auth/me", "")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), proC.String()) {
		t.Fatalf("novo barbeiro sem perfil: %d %s", res.Code, res.Body.String())
	}
	newPassword := "PalavraPasseNova2026!"
	changeBody, _ := json.Marshal(map[string]string{"currentPassword": password, "newPassword": newPassword})
	if res := call(c, http.MethodPost, "/auth/password", string(changeBody)); res.Code != http.StatusNoContent {
		t.Fatalf("alterar palavra-passe: %d %s", res.Code, res.Body.String())
	}
	if res := call(nil, http.MethodPost, "/auth/login", string(createBody)); res.Code != http.StatusUnauthorized {
		t.Fatalf("palavra-passe antiga ainda funciona: %d", res.Code)
	}
	_ = login(newEmail, newPassword)
}

// fakePusher simula o gateway Web Push nos testes.
type fakePusher struct{}

func (*fakePusher) IsConfigured() bool { return true }
func (*fakePusher) SendToSubscription(_ context.Context, _ uuid.UUID, _, _, _ string, _ push.Payload, _ int) (int, error) {
	return 201, nil
}
