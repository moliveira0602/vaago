package tenants

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxLogoBytes limita o logo guardado. O browser reduz a imagem antes de enviar.
const MaxLogoBytes = 150 * 1024

var ErrInvalidLogo = errors.New("logo inválido")

var allowedLogoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

// ParseLogoDataURL valida um data URL "data:image/...;base64,..." e devolve o tipo e os bytes.
// O tipo é determinado pelo conteúdo (não pelo cabeçalho do cliente); SVG é recusado de propósito.
func ParseLogoDataURL(dataURL string) (string, []byte, error) {
	const prefix = "data:"
	if !strings.HasPrefix(dataURL, prefix) {
		return "", nil, ErrInvalidLogo
	}
	meta, payload, ok := strings.Cut(dataURL[len(prefix):], ",")
	if !ok || !strings.HasSuffix(meta, ";base64") {
		return "", nil, ErrInvalidLogo
	}
	// O limite do base64 é verificado antes de descodificar.
	if len(payload) > MaxLogoBytes*4/3+8 {
		return "", nil, ErrInvalidLogo
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) == 0 || len(data) > MaxLogoBytes {
		return "", nil, ErrInvalidLogo
	}
	contentType := http.DetectContentType(data)
	if !allowedLogoTypes[contentType] {
		return "", nil, ErrInvalidLogo
	}
	return contentType, data, nil
}

func logoDataURL(contentType string, data []byte) string {
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// SetLogo guarda (ou substitui) o logo do estabelecimento.
func SetLogo(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, contentType string, data []byte) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO tenant_logos (tenant_id, content_type, data) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id) DO UPDATE SET content_type = EXCLUDED.content_type, data = EXCLUDED.data, updated_at = now()`,
		tenantID, contentType, data)
	return err
}

func DeleteLogo(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	_, err := tx.Exec(ctx, `DELETE FROM tenant_logos WHERE tenant_id = $1`, tenantID)
	return err
}

// LogoURL devolve o logo como data URL, ou "" se não existir.
func LogoURL(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID) (string, error) {
	var contentType string
	var data []byte
	err := pool.QueryRow(ctx, `SELECT content_type, data FROM tenant_logos WHERE tenant_id = $1`, tenantID).Scan(&contentType, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return logoDataURL(contentType, data), nil
}
