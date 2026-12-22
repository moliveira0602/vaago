package tenants

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Limites das fotografias. O browser reduz e converte para WebP antes de enviar; aqui só se valida.
const (
	MaxCoverBytes   = 260 * 1024
	MaxServiceBytes = 140 * 1024
)

const (
	ImageCover   = "cover"
	ImageService = "service"
)

var ErrInvalidImage = errors.New("imagem inválida")

// ParseImageDataURL valida "data:image/...;base64,..." (PNG, JPEG ou WebP; SVG é recusado) com um limite de bytes.
// O tipo vem do conteúdo, não do cabeçalho enviado pelo cliente.
func ParseImageDataURL(dataURL string, maxBytes int) (string, []byte, error) {
	if !strings.HasPrefix(dataURL, "data:") {
		return "", nil, ErrInvalidImage
	}
	meta, payload, ok := strings.Cut(dataURL[len("data:"):], ",")
	if !ok || !strings.HasSuffix(meta, ";base64") || len(payload) > maxBytes*4/3+8 {
		return "", nil, ErrInvalidImage
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) == 0 || len(data) > maxBytes {
		return "", nil, ErrInvalidImage
	}
	ct := http.DetectContentType(data)
	if !allowedLogoTypes[ct] {
		return "", nil, ErrInvalidImage
	}
	return ct, data, nil
}

func imageETag(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:6])
}

// SetImage guarda (ou substitui) uma fotografia e devolve a versão (etag).
func SetImage(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, refID uuid.UUID, contentType string, data []byte) (string, error) {
	etag := imageETag(data)
	_, err := tx.Exec(ctx, `
		INSERT INTO tenant_images (tenant_id, kind, ref_id, content_type, data, etag) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, kind, ref_id) DO UPDATE
		SET content_type = EXCLUDED.content_type, data = EXCLUDED.data, etag = EXCLUDED.etag, updated_at = now()`,
		tenantID, kind, refID, contentType, data, etag)
	return etag, err
}

func DeleteImage(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, refID uuid.UUID) error {
	_, err := tx.Exec(ctx, `DELETE FROM tenant_images WHERE tenant_id = $1 AND kind = $2 AND ref_id = $3`, tenantID, kind, refID)
	return err
}

// CoverURL e ServiceImageURL devolvem o caminho público (com versão) de uma fotografia.
func CoverURL(etag string) string { return "/api/v1/public/images/cover?v=" + etag }
func ServiceImageURL(id uuid.UUID, etag string) string {
	return "/api/v1/public/images/service/" + id.String() + "?v=" + etag
}

// CoverETag devolve a versão da capa, ou "" se não existir.
func CoverETag(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID) (string, error) {
	var etag string
	err := pool.QueryRow(ctx, `SELECT etag FROM tenant_images WHERE tenant_id = $1 AND kind = 'cover' AND ref_id = $1`, tenantID).Scan(&etag)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return etag, err
}

// PublicImageHandler serve a capa (/public/images/cover) ou a fotografia de um serviço
// (/public/images/service/{id}) do estabelecimento resolvido pelo Host.
func PublicImageHandler(pool *pgxpool.Pool, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := FromContext(r.Context())
		if !ok {
			http.NotFound(w, r)
			return
		}
		ref := t.ID
		if kind == ImageService {
			id, err := uuid.Parse(chi.URLParam(r, "id"))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			ref = id
		}
		var ct, etag string
		var data []byte
		err := pool.QueryRow(r.Context(),
			`SELECT content_type, data, etag FROM tenant_images WHERE tenant_id = $1 AND kind = $2 AND ref_id = $3`,
			t.ID, kind, ref).Scan(&ct, &data, &etag)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		quoted := `"` + etag + `"`
		w.Header().Set("ETag", quoted)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=300")
		if r.Header.Get("If-None-Match") == quoted {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(data)
	}
}
