// Package removetenant elimina por completo uma barbearia (por exemplo, a de demonstração) e os acessos
// que só existiam para ela. Foi pensado para ser usado à mão, num comando com «simulação» por defeito.
package removetenant

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Plan struct {
	TenantID uuid.UUID
	Slug     string
	Name     string
	Counts   map[string]int
	// Users são os acessos que desaparecem: contas de demonstração e contas que só pertencem a esta barbearia.
	// Nunca inclui superadmins nem contas com acesso a outra barbearia.
	Users []string
}

var countQueries = []struct{ label, sql string }{
	{"marcações", `SELECT count(*) FROM bookings WHERE tenant_id = $1`},
	{"clientes", `SELECT count(*) FROM customers WHERE tenant_id = $1`},
	{"serviços", `SELECT count(*) FROM services WHERE tenant_id = $1`},
	{"profissionais", `SELECT count(*) FROM professionals WHERE tenant_id = $1`},
	{"conversas", `SELECT count(*) FROM conversations WHERE tenant_id = $1`},
	{"avaliações", `SELECT count(*) FROM reviews WHERE tenant_id = $1`},
	{"fotografias", `SELECT count(*) FROM tenant_images WHERE tenant_id = $1`},
}

// usersOf devolve (id, email) das contas que seriam eliminadas com a barbearia.
func usersOf(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, tenantID uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, `
		SELECT u.id, u.email FROM users u
		WHERE NOT u.is_superadmin AND (
		        u.is_demo
		     OR (EXISTS (SELECT 1 FROM tenant_memberships m WHERE m.user_id = u.id AND m.tenant_id = $1)
		         AND NOT EXISTS (SELECT 1 FROM tenant_memberships m WHERE m.user_id = u.id AND m.tenant_id <> $1)))
		ORDER BY u.email`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var email string
		if err := rows.Scan(&id, &email); err != nil {
			return nil, err
		}
		out[id] = email
	}
	return out, rows.Err()
}

var ErrNotFound = errors.New("barbearia não encontrada")

// Build calcula o que seria eliminado, sem alterar nada.
func Build(ctx context.Context, pool *pgxpool.Pool, slug string) (*Plan, error) {
	p := &Plan{Slug: slug, Counts: map[string]int{}}
	err := pool.QueryRow(ctx, `SELECT id, name FROM tenants WHERE slug = $1`, slug).Scan(&p.TenantID, &p.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	for _, c := range countQueries {
		var n int
		if err := pool.QueryRow(ctx, c.sql, p.TenantID).Scan(&n); err != nil {
			return nil, fmt.Errorf("%s: %w", c.label, err)
		}
		p.Counts[c.label] = n
	}
	users, err := usersOf(ctx, pool, p.TenantID)
	if err != nil {
		return nil, err
	}
	for _, e := range users {
		p.Users = append(p.Users, e)
	}
	return p, nil
}

// Execute elimina a barbearia e as contas do plano, numa única transação (ou tudo, ou nada).
func Execute(ctx context.Context, pool *pgxpool.Pool, slug string) (*Plan, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	plan := &Plan{Slug: slug, Counts: map[string]int{}}
	if err := tx.QueryRow(ctx, `SELECT id, name FROM tenants WHERE slug = $1 FOR UPDATE`, slug).Scan(&plan.TenantID, &plan.Name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	users, err := usersOf(ctx, tx, plan.TenantID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(users))
	for id, email := range users {
		ids = append(ids, id)
		plan.Users = append(plan.Users, email)
	}
	// As marcações têm chaves estrangeiras restritivas para clientes e profissionais: saem primeiro.
	if tag, err := tx.Exec(ctx, `DELETE FROM bookings WHERE tenant_id = $1`, plan.TenantID); err != nil {
		return nil, fmt.Errorf("marcações: %w", err)
	} else {
		plan.Counts["marcações"] = int(tag.RowsAffected())
	}
	if _, err := tx.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, plan.TenantID); err != nil {
		return nil, fmt.Errorf("barbearia: %w", err)
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = ANY($1) AND NOT is_superadmin`, ids); err != nil {
			return nil, fmt.Errorf("acessos: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return plan, nil
}
