package tenants

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseImageDataURL(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 40)
	ok := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png))
	if ct, _, err := ParseImageDataURL(ok, 1024); err != nil || ct != "image/png" {
		t.Fatalf("PNG válido recusado: %v %q", err, ct)
	}
	// O tipo é decidido pelo conteúdo, não pelo cabeçalho do pedido.
	fake := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"))
	for name, du := range map[string]string{
		"svg com tipo falso": fake,
		"sem base64":         "data:image/png,abc",
		"não é data url":     "https://exemplo.pt/a.png",
		"acima do limite":    "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png+strings.Repeat("a", 2000))),
		"base64 inválido":    "data:image/png;base64,@@@@",
	} {
		if _, _, err := ParseImageDataURL(du, 1024); err == nil {
			t.Fatalf("%s devia ser recusado", name)
		}
	}
}

func TestIntegrationPublicImageHandler(t *testing.T) {
	db := os.Getenv("VAGGO_TEST_DB")
	if db == "" {
		t.Skip("defina VAGGO_TEST_DB e DATABASE_URL para executar testes PostgreSQL")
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
	defer pool.Close()
	ctx := context.Background()
	tenantID, other, svc := uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{tenantID, other} {
		if _, err := pool.Exec(ctx, `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'T', 'active')`, id, "pi-"+id.String()[:8]); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = ANY($1)`, []uuid.UUID{tenantID, other})
	})
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 30))
	tx, _ := pool.Begin(ctx)
	etag, err := SetImage(ctx, tx, tenantID, ImageCover, tenantID, "image/png", png)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetImage(ctx, tx, tenantID, ImageService, svc, "image/png", png); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	serve := func(forTenant uuid.UUID, kind, path, ifNone string) *httptest.ResponseRecorder {
		r := chi.NewRouter()
		r.Get("/c", PublicImageHandler(pool, ImageCover))
		r.Get("/s/{id}", PublicImageHandler(pool, ImageService))
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req = req.WithContext(context.WithValue(req.Context(), tenantContextKey, &Tenant{ID: forTenant}))
		if ifNone != "" {
			req.Header.Set("If-None-Match", ifNone)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	rec := serve(tenantID, ImageCover, "/c", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("ETag") != `"`+etag+`"` || !strings.Contains(rec.Header().Get("Cache-Control"), "public") {
		t.Fatalf("capa: %d %v", rec.Code, rec.Header())
	}
	if rec := serve(tenantID, ImageCover, "/c", `"`+etag+`"`); rec.Code != http.StatusNotModified {
		t.Fatalf("esperava 304: %d", rec.Code)
	}
	if rec := serve(tenantID, ImageService, "/s/"+svc.String(), ""); rec.Code != http.StatusOK {
		t.Fatalf("serviço: %d", rec.Code)
	}
	// Outra barbearia nunca vê as fotografias desta (mesmo sabendo o id do serviço).
	if rec := serve(other, ImageService, "/s/"+svc.String(), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("isolamento entre barbearias: %d", rec.Code)
	}
	if rec := serve(other, ImageCover, "/c", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("capa de outra barbearia: %d", rec.Code)
	}
	if rec := serve(tenantID, ImageService, "/s/nao-e-uuid", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("id inválido: %d", rec.Code)
	}
}
