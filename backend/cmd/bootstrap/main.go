// Comando bootstrap cria (ou atualiza) a conta superadmin e, opcionalmente, um estabelecimento com o seu proprietário.
// Lê tudo de variáveis de ambiente, para as palavras-passe não ficarem no histórico da shell nem em argumentos.
// É idempotente: pode voltar a correr para acrescentar domínios ou repor uma palavra-passe.
//
//	ADMIN_EMAIL, ADMIN_PASSWORD                      superadmin (obrigatório)
//	TENANT_SLUG, TENANT_NAME, TENANT_DOMAINS         estabelecimento (opcional; domínios separados por vírgula)
//	TENANT_ADDRESS, TENANT_CITY, TENANT_PHONE        morada principal (opcional)
//	OWNER_EMAIL, OWNER_PASSWORD, OWNER_NAME          proprietário do estabelecimento (opcional)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/security"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("bootstrap falhou", "error", err)
		os.Exit(1)
	}
}

func upsertUser(ctx context.Context, tx pgx.Tx, email, password, name string, superadmin bool) (uuid.UUID, error) {
	if len(password) < 12 {
		return uuid.Nil, fmt.Errorf("a palavra-passe de %s deve ter pelo menos 12 caracteres", email)
	}
	hash, err := security.HashPassword(password)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_superadmin)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (email) DO UPDATE
		  SET password_hash = EXCLUDED.password_hash, is_superadmin = users.is_superadmin OR EXCLUDED.is_superadmin,
		      is_active = true, updated_at = now()
		RETURNING id`, strings.ToLower(strings.TrimSpace(email)), hash, name, superadmin).Scan(&id)
	return id, err
}

func run(logger *slog.Logger) error {
	url := os.Getenv("DATABASE_URL")
	adminEmail, adminPassword := os.Getenv("ADMIN_EMAIL"), os.Getenv("ADMIN_PASSWORD")
	if url == "" || adminEmail == "" || adminPassword == "" {
		return fmt.Errorf("DATABASE_URL, ADMIN_EMAIL e ADMIN_PASSWORD são obrigatórios")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := upsertUser(ctx, tx, adminEmail, adminPassword, "Administrador da plataforma", true); err != nil {
		return err
	}
	logger.Info("superadmin pronto", "email", adminEmail)

	slug := os.Getenv("TENANT_SLUG")
	if slug != "" {
		if !slugPattern.MatchString(slug) {
			return fmt.Errorf("TENANT_SLUG inválido (a-z, 0-9 e hífens)")
		}
		name := os.Getenv("TENANT_NAME")
		if name == "" {
			return fmt.Errorf("TENANT_NAME é obrigatório com TENANT_SLUG")
		}
		var tenantID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO tenants (slug, name, status, phone_e164) VALUES ($1, $2, 'active', NULLIF($3, ''))
			ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, status = 'active', updated_at = now()
			RETURNING id`, slug, name, os.Getenv("TENANT_PHONE")).Scan(&tenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id) VALUES ($1) ON CONFLICT DO NOTHING`, tenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO tenant_branding (tenant_id, primary_color, primary_dark_color, primary_light_color, background_color, surface_color)
			VALUES ($1, '#142C24', '#0D1F19', '#E6EEE3', '#F7F7F2', '#FFFFFF') ON CONFLICT DO NOTHING`, tenantID); err != nil {
			return err
		}
		address, city := os.Getenv("TENANT_ADDRESS"), os.Getenv("TENANT_CITY")
		if address == "" {
			address = "Morada por definir"
		}
		if city == "" {
			city = "Lisboa"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO locations (tenant_id, name, address_line1, city)
			SELECT $1, $2, $3, $4 WHERE NOT EXISTS (SELECT 1 FROM locations WHERE tenant_id = $1)`, tenantID, name, address, city); err != nil {
			return err
		}
		for i, domain := range strings.Split(os.Getenv("TENANT_DOMAINS"), ",") {
			domain = strings.ToLower(strings.TrimSpace(domain))
			if domain == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO tenant_domains (tenant_id, domain, is_primary, verified_at) VALUES ($1, $2, $3, now())
				ON CONFLICT (domain) DO UPDATE SET tenant_id = EXCLUDED.tenant_id`, tenantID, domain, i == 0); err != nil {
				return err
			}
			logger.Info("domínio associado", "domain", domain, "tenant", slug)
		}
		if ownerEmail := os.Getenv("OWNER_EMAIL"); ownerEmail != "" {
			ownerName := os.Getenv("OWNER_NAME")
			if ownerName == "" {
				ownerName = "Proprietário"
			}
			ownerID, err := upsertUser(ctx, tx, ownerEmail, os.Getenv("OWNER_PASSWORD"), ownerName, false)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)
				ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = 'owner'::user_role, is_active = true`, tenantID, ownerID); err != nil {
				return err
			}
			logger.Info("proprietário pronto", "email", ownerEmail, "tenant", slug)
		}
		logger.Info("estabelecimento pronto", "slug", slug)
	}
	return tx.Commit(ctx)
}
