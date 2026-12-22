package business

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/security"
)

// webpDataURL devolve um data URL WebP mínimo válido (cabeçalho RIFF/WEBP), com `pad` bytes extra.
func webpDataURL(pad int) string {
	raw := append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00\x90\x01\x00\x9d\x01\x2a\x01\x00\x01\x00\x02\x00\x34\x25\xa4\x00\x03\x70\x00\xfe\xfb\x94\x00\x00"), make([]byte, pad)...)
	return "data:image/webp;base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestIntegrationBusinessImages(t *testing.T) {
	pool := onboardingPool(t)
	ctx := context.Background()
	unique := uuid.NewString()[:8]
	tenantID, otherTenant := uuid.New(), uuid.New()
	owner, barber := uuid.New(), uuid.New()
	svc, otherSvc := uuid.New(), uuid.New()
	hash, err := security.HashPassword("SenhaImagens-2026!!")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, sql)
		}
	}
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Imagens', 'active')`, tenantID, "img-"+unique)
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Outra', 'active')`, otherTenant, "img-o-"+unique)
	for id, name := range map[uuid.UUID]string{owner: "owner", barber: "barber"} {
		exec(`INSERT INTO users (id, email, password_hash, full_name) VALUES ($1, $2, $3, $4)`, id, name+"-"+unique+"@test.local", hash, name)
	}
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, tenantID, owner)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'barber'::user_role)`, tenantID, barber)
	exec(`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'Corte', 30, 1800)`, svc, tenantID)
	exec(`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'Alheio', 30, 1800)`, otherSvc, otherTenant)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = ANY($1)`, []uuid.UUID{tenantID, otherTenant})
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{owner, barber})
	})

	authSvc := auth.NewService(pool, false)
	h := NewHandler(pool, NewSSEBroker())
	router := chi.NewRouter()
	router.Post("/auth/login", authSvc.LoginHandler())
	router.Group(func(r chi.Router) {
		r.Use(authSvc.RequireAuth)
		r.Get("/business/images/cover", h.CoverHandler())
		r.Put("/business/images/cover", h.SetImageHandler("cover"))
		r.Delete("/business/images/cover", h.DeleteImageHandler("cover"))
		r.Put("/business/images/service/{id}", h.SetImageHandler("service"))
		r.Delete("/business/images/service/{id}", h.DeleteImageHandler("service"))
		r.Get("/business/services", h.ListServicesHandler())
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
	login := func(who string) *http.Cookie {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"email": who + "-" + unique + "@test.local", "password": "SenhaImagens-2026!!"})
		req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewBuffer(b))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK || len(res.Result().Cookies()) == 0 {
			t.Fatalf("login %s: %d", who, res.Code)
		}
		return res.Result().Cookies()[0]
	}
	ownerCk, barberCk := login("owner"), login("barber")
	body := func(du string) string { b, _ := json.Marshal(map[string]string{"dataUrl": du}); return string(b) }

	// Só dono/gerente alteram as fotografias.
	if res := call(barberCk, http.MethodPut, "/business/images/cover", body(webpDataURL(0))); res.Code != http.StatusForbidden {
		t.Fatalf("barbeiro alterou a capa: %d", res.Code)
	}
	if res := call(nil, http.MethodPut, "/business/images/cover", body(webpDataURL(0))); res.Code != http.StatusUnauthorized {
		t.Fatalf("sem sessão: %d", res.Code)
	}

	// Capa: guardar, ver a versão e remover.
	res := call(ownerCk, http.MethodPut, "/business/images/cover", body(webpDataURL(10)))
	if res.Code != http.StatusOK {
		t.Fatalf("guardar capa: %d %s", res.Code, res.Body.String())
	}
	var saved struct{ URL string }
	_ = json.Unmarshal(res.Body.Bytes(), &saved)
	if len(saved.URL) < 30 || saved.URL[:len("/api/v1/public/images/cover?v=")] != "/api/v1/public/images/cover?v=" {
		t.Fatalf("URL da capa: %q", saved.URL)
	}
	var cur struct {
		CoverURL string `json:"coverUrl"`
	}
	res = call(ownerCk, http.MethodGet, "/business/images/cover", "")
	_ = json.Unmarshal(res.Body.Bytes(), &cur)
	if cur.CoverURL != saved.URL {
		t.Fatalf("a capa atual devia ser %q, é %q", saved.URL, cur.CoverURL)
	}

	// Conteúdo recusado: SVG, texto e imagem acima do limite.
	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	txt := "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("isto não é uma imagem"))
	for name, du := range map[string]string{"svg": svg, "texto com tipo falso": txt, "grande demais": webpDataURL(300 * 1024)} {
		if res := call(ownerCk, http.MethodPut, "/business/images/cover", body(du)); res.Code != http.StatusBadRequest {
			t.Fatalf("%s devia ser recusado: %d", name, res.Code)
		}
	}

	// Serviço: só os da própria barbearia.
	if res := call(ownerCk, http.MethodPut, "/business/images/service/"+otherSvc.String(), body(webpDataURL(0))); res.Code != http.StatusNotFound {
		t.Fatalf("serviço de outra barbearia: %d", res.Code)
	}
	if res := call(ownerCk, http.MethodPut, "/business/images/service/"+svc.String(), body(webpDataURL(5))); res.Code != http.StatusOK {
		t.Fatalf("guardar fotografia do serviço: %d %s", res.Code, res.Body.String())
	}
	res = call(ownerCk, http.MethodGet, "/business/services", "")
	var list struct {
		Services []struct {
			ID       uuid.UUID `json:"id"`
			ImageURL *string   `json:"imageUrl"`
		} `json:"services"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &list)
	if len(list.Services) != 1 || list.Services[0].ImageURL == nil || *list.Services[0].ImageURL == "" {
		t.Fatalf("a lista de serviços devia trazer o URL da fotografia: %s", res.Body.String())
	}

	// Remover.
	if res := call(ownerCk, http.MethodDelete, "/business/images/service/"+svc.String(), ""); res.Code != http.StatusNoContent {
		t.Fatalf("remover fotografia do serviço: %d", res.Code)
	}
	if res := call(ownerCk, http.MethodDelete, "/business/images/cover", ""); res.Code != http.StatusNoContent {
		t.Fatalf("remover capa: %d", res.Code)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tenant_images WHERE tenant_id = $1`, tenantID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("ficaram imagens: %d %v", n, err)
	}
	var audits int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE tenant_id = $1 AND action IN ('tenant.image_set','tenant.image_removed')`, tenantID).Scan(&audits)
	if audits != 4 {
		t.Fatalf("auditoria: esperava 4 registos, há %d", audits)
	}
}
