package business

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/database"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

// Marcações pendentes (todos os dias), aviso Aberta/Fechada e cancelamento pela barbearia com aviso ao cliente.
func TestIntegrationPendingShopStatusAndShopCancellation(t *testing.T) {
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
	if err := database.MigrateRiver(ctx, pool); err != nil {
		t.Fatal(err)
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{}) // só insere
	if err != nil {
		t.Fatal(err)
	}

	tenantID, proA, proB := uuid.New(), uuid.New(), uuid.New()
	userOwner, userA, customerID := uuid.New(), uuid.New(), uuid.New()
	password := "GestorTeste2026!"
	hash, err := security.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	unique := strings.ReplaceAll(tenantID.String(), "-", "")[:12]
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, slug, name, status, timezone) VALUES ($1, $2, 'Barbearia teste', 'active', 'Europe/Lisbon')`, []any{tenantID, "pend-test-" + unique}},
		{`INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, []any{tenantID}},
		{`INSERT INTO tenant_branding (tenant_id) VALUES ($1)`, []any{tenantID}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, 'Gestor')`, []any{userOwner, "o-" + unique + "@test.local", hash}},
		{`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, 'Barbeiro A')`, []any{userA, "a-" + unique + "@test.local", hash}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, []any{tenantID, userOwner}},
		{`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'barber'::user_role)`, []any{tenantID, userA}},
		{`INSERT INTO professionals (id, tenant_id, user_id, name) VALUES ($1, $2, $3, 'Barbeiro A')`, []any{proA, tenantID, userA}},
		{`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'Barbeiro B')`, []any{proB, tenantID}},
		{`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'Cliente teste', '+351910000009')`, []any{customerID, tenantID}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, tenantID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{userOwner, userA})
	})

	// Marcações: A) pendente daqui a 2 dias (prof. A), B) pendente daqui a 9 dias (prof. B),
	// C) confirmada, D) pendente que já passou.
	now := time.Now().UTC()
	ids := map[string]uuid.UUID{"A": uuid.New(), "B": uuid.New(), "C": uuid.New(), "D": uuid.New()}
	for i, b := range []struct {
		key, status string
		pro         uuid.UUID
		start       time.Time
	}{
		{"A", "pending", proA, now.Add(48 * time.Hour)},
		{"B", "pending", proB, now.Add(9 * 24 * time.Hour)},
		{"C", "confirmed", proA, now.Add(72 * time.Hour)},
		{"D", "pending", proA, now.Add(-5 * time.Hour)},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO bookings (id, tenant_id, customer_id, professional_id, reference_code, status, starts_at, ends_at, total_duration_minutes, total_price_cents)
			VALUES ($1, $2, $3, $4, $5, $6::booking_status, $7, $8, 30, 1800)`,
			ids[b.key], tenantID, customerID, b.pro, "PS-"+unique+"-"+b.key+string(rune('0'+i)), b.status, b.start, b.start.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	svc := bookings.NewService(pool, availability.NewRepository(pool), client)
	authSvc := auth.NewService(pool, false)
	h := NewHandler(pool, NewSSEBroker()).WithBookings(svc)
	router := chi.NewRouter()
	router.Post("/auth/login", authSvc.LoginHandler())
	router.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Get("/business/bookings/pending", h.PendingBookingsHandler())
		r.Patch("/business/bookings/{id}/status", h.UpdateBookingStatusHandler())
		r.Get("/business/shop-status", h.GetShopStatusHandler())
		r.Put("/business/shop-status", h.UpdateShopStatusHandler())
	})
	call := func(c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if c != nil {
			req.AddCookie(c)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	login := func(email string) *http.Cookie {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"email": email, "password": password})
		res := call(nil, http.MethodPost, "/auth/login", string(body))
		if res.Code != http.StatusOK || len(res.Result().Cookies()) == 0 {
			t.Fatalf("login %s: %d %s", email, res.Code, res.Body.String())
		}
		return res.Result().Cookies()[0]
	}
	owner, barber := login("o-"+unique+"@test.local"), login("a-"+unique+"@test.local")

	// 1) Pendentes: a gestão vê A e B (qualquer dia); a confirmada e a que já passou ficam de fora.
	type pendingResp struct {
		Count    int `json:"count"`
		Bookings []struct {
			ID           uuid.UUID `json:"id"`
			CustomerName string    `json:"customerName"`
			PriceCents   int       `json:"priceCents"`
		} `json:"bookings"`
	}
	var pr pendingResp
	res := call(owner, http.MethodGet, "/business/bookings/pending", "")
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &pr) != nil {
		t.Fatalf("pendentes: %d %s", res.Code, res.Body.String())
	}
	if pr.Count != 2 || len(pr.Bookings) != 2 || pr.Bookings[0].ID != ids["A"] || pr.Bookings[1].ID != ids["B"] || pr.Bookings[0].CustomerName == "" {
		t.Fatalf("pendentes da gestão: %+v", pr)
	}
	// O barbeiro só vê as suas, sem preços.
	pr = pendingResp{}
	res = call(barber, http.MethodGet, "/business/bookings/pending", "")
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &pr) != nil || pr.Count != 1 || pr.Bookings[0].ID != ids["A"] || pr.Bookings[0].PriceCents != 0 {
		t.Fatalf("pendentes do barbeiro: %d %s", res.Code, res.Body.String())
	}
	if call(nil, http.MethodGet, "/business/bookings/pending", "").Code != http.StatusUnauthorized {
		t.Fatal("pendentes sem sessão devia dar 401")
	}

	// 2) Recusar a pendente A: fica cancelada e o cliente é avisado (job com a versão nova e o tipo "declined").
	if res := call(owner, http.MethodPatch, "/business/bookings/"+ids["A"].String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusNoContent {
		t.Fatalf("recusar: %d %s", res.Code, res.Body.String())
	}
	var status string
	var version int
	_ = pool.QueryRow(ctx, `SELECT status::text, version FROM bookings WHERE id = $1`, ids["A"]).Scan(&status, &version)
	if status != "cancelled" || version != 2 {
		t.Fatalf("A depois de recusar: %s v%d", status, version)
	}
	jobEvent := func(id uuid.UUID) (string, int) {
		var ev string
		var ver int
		_ = pool.QueryRow(ctx, `SELECT COALESCE(args->>'event_type', ''), (args->>'booking_version')::int FROM river_job
			WHERE kind = 'booking_confirmation' AND args->>'booking_id' = $1 ORDER BY id DESC LIMIT 1`, id.String()).Scan(&ev, &ver)
		return ev, ver
	}
	if ev, ver := jobEvent(ids["A"]); ev != bookings.EventDeclined || ver != 2 {
		t.Fatalf("aviso ao cliente da recusa: %q v%d", ev, ver)
	}
	// Recusar de novo: conflito, sem segundo aviso.
	if res := call(owner, http.MethodPatch, "/business/bookings/"+ids["A"].String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusConflict {
		t.Fatalf("recusar duas vezes: %d", res.Code)
	}
	var jobs int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'booking_confirmation' AND args->>'booking_id' = $1`, ids["A"].String()).Scan(&jobs)
	if jobs != 1 {
		t.Fatalf("avisos enfileirados para A: %d", jobs)
	}
	// Cancelar uma confirmada usa o outro tipo de aviso.
	if res := call(owner, http.MethodPatch, "/business/bookings/"+ids["C"].String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusNoContent {
		t.Fatalf("cancelar confirmada: %d", res.Code)
	}
	if ev, ver := jobEvent(ids["C"]); ev != bookings.EventCancelledByShop || ver != 2 {
		t.Fatalf("aviso do cancelamento: %q v%d", ev, ver)
	}
	// Cancelar uma marcação que já passou não avisa ninguém (o cliente já nem a espera).
	if res := call(owner, http.MethodPatch, "/business/bookings/"+ids["D"].String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusNoContent {
		t.Fatalf("cancelar passada: %d", res.Code)
	}
	if ev, _ := jobEvent(ids["D"]); ev != "" {
		t.Fatalf("marcação passada não devia gerar aviso: %q", ev)
	}
	// O barbeiro continua sem poder cancelar.
	if res := call(barber, http.MethodPatch, "/business/bookings/"+ids["B"].String()+"/status", `{"status":"cancelled"}`); res.Code != http.StatusForbidden && res.Code != http.StatusNotFound {
		t.Fatalf("barbeiro a cancelar: %d", res.Code)
	}
	// Só sobra a B pendente.
	pr = pendingResp{}
	res = call(owner, http.MethodGet, "/business/bookings/pending", "")
	_ = json.Unmarshal(res.Body.Bytes(), &pr)
	if pr.Count != 1 || pr.Bookings[0].ID != ids["B"] {
		t.Fatalf("pendentes depois: %+v", pr)
	}

	// 3) Aviso Aberta/Fechada.
	type shop struct {
		Mode    string     `json:"mode"`
		Message string     `json:"message"`
		Until   *time.Time `json:"until"`
	}
	get := func(c *http.Cookie) (int, shop) {
		res := call(c, http.MethodGet, "/business/shop-status", "")
		var s shop
		_ = json.Unmarshal(res.Body.Bytes(), &s)
		return res.Code, s
	}
	if code, s := get(owner); code != http.StatusOK || s.Mode != "" {
		t.Fatalf("estado inicial: %d %+v", code, s)
	}
	if res := call(owner, http.MethodPut, "/business/shop-status", `{"mode":"closed","message":"Voltamos amanhã às 9h","duration":"today"}`); res.Code != http.StatusOK {
		t.Fatalf("definir Fechada: %d %s", res.Code, res.Body.String())
	}
	code, s := get(owner)
	if code != http.StatusOK || s.Mode != "closed" || s.Message != "Voltamos amanhã às 9h" || s.Until == nil || !s.Until.After(time.Now()) || s.Until.After(time.Now().Add(25*time.Hour)) {
		t.Fatalf("Fechada até ao fim do dia: %+v", s)
	}
	// O perfil público (usado pela app do cliente) mostra o aviso enquanto é válido...
	repo := tenants.NewRepository(pool)
	prof, err := repo.GetPublicProfile(ctx, tenantID)
	if err != nil {
		t.Fatalf("perfil público: %v", err)
	}
	if prof.ShopStatus == nil || prof.ShopStatus.Mode != "closed" || prof.ShopStatus.Message != "Voltamos amanhã às 9h" {
		t.Fatalf("perfil público devia mostrar Fechada: %+v", prof.ShopStatus)
	}
	// ...e deixa de o mostrar depois de expirar, sem ninguém o limpar.
	if _, err := pool.Exec(ctx, `UPDATE tenant_settings SET shop_status_until = now() - interval '1 minute' WHERE tenant_id = $1`, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, s := get(owner); s.Mode != "" {
		t.Fatalf("aviso expirado devia contar como sem aviso: %+v", s)
	}
	if prof, err = repo.GetPublicProfile(ctx, tenantID); err != nil || prof.ShopStatus != nil {
		t.Fatalf("perfil público com aviso expirado: %+v err=%v", prof.ShopStatus, err)
	}
	// Validações e permissões.
	for name, body := range map[string]string{
		"estado inválido":       `{"mode":"quase"}`,
		"mensagem longa":        `{"mode":"open","message":"` + strings.Repeat("a", 161) + `"}`,
		"duração inválida":      `{"mode":"open","duration":"sempre"}`,
		"caractere de controlo": `{"mode":"open","message":"a\u0000b"}`,
	} {
		if res := call(owner, http.MethodPut, "/business/shop-status", body); res.Code != http.StatusBadRequest {
			t.Errorf("%s: esperava 400, obtive %d", name, res.Code)
		}
	}
	if res := call(barber, http.MethodPut, "/business/shop-status", `{"mode":"open"}`); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro a alterar o aviso: %d", res.Code)
	}
	if res := call(barber, http.MethodGet, "/business/shop-status", ""); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro a ler o aviso: %d", res.Code)
	}
	// Limpar o aviso apaga também a mensagem.
	_ = call(owner, http.MethodPut, "/business/shop-status", `{"mode":"open","message":"Estamos abertos","duration":"manual"}`)
	if _, s := get(owner); s.Mode != "open" || s.Until != nil {
		t.Fatalf("Aberta sem fim: %+v", s)
	}
	_ = call(owner, http.MethodPut, "/business/shop-status", `{"mode":"","message":"resto"}`)
	var msg string
	_ = pool.QueryRow(ctx, `SELECT shop_status_message FROM tenant_settings WHERE tenant_id = $1`, tenantID).Scan(&msg)
	if _, s := get(owner); s.Mode != "" || msg != "" {
		t.Fatalf("limpar: %+v msg=%q", s, msg)
	}
	var audits int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE tenant_id = $1 AND action = 'tenant.shop_status_updated'`, tenantID).Scan(&audits)
	if audits != 3 {
		t.Fatalf("auditorias do aviso: %d (esperava 3)", audits)
	}
}
