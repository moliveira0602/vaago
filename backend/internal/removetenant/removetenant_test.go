package removetenant

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIntegrationRemoveTenant(t *testing.T) {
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
	defer pool.Close()
	ctx := context.Background()
	u := uuid.NewString()[:8]
	target, keep := uuid.New(), uuid.New()
	owner, demo, shared, superadmin, soloKeep := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pro, cust, svc, booking := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture: %v\n%s", err, sql)
		}
	}
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Alvo', 'active')`, target, "rm-"+u)
	exec(`INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, 'Fica', 'active')`, keep, "rm-k-"+u)
	for id, spec := range map[uuid.UUID][2]any{
		owner: {"dono", false}, demo: {"demo", false}, shared: {"partilhado", false}, superadmin: {"super", true}, soloKeep: {"fica", false},
	} {
		exec(`INSERT INTO users (id, email, password_hash, full_name, is_superadmin) VALUES ($1, $2, 'x', 'N', $3)`, id, spec[0].(string)+"-"+u+"@test.local", spec[1])
	}
	exec(`UPDATE users SET is_demo = true WHERE id = $1`, demo)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, target, owner)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, target, shared)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, keep, shared)
	exec(`INSERT INTO tenant_memberships (tenant_id, user_id, role) VALUES ($1, $2, 'owner'::user_role)`, keep, soloKeep)
	exec(`INSERT INTO professionals (id, tenant_id, name) VALUES ($1, $2, 'P')`, pro, target)
	exec(`INSERT INTO customers (id, tenant_id, full_name, phone_e164) VALUES ($1, $2, 'C', '+351911222333')`, cust, target)
	exec(`INSERT INTO services (id, tenant_id, name, duration_minutes, price_cents) VALUES ($1, $2, 'S', 30, 1000)`, svc, target)
	exec(`INSERT INTO bookings (id, tenant_id, customer_id, professional_id, reference_code, status, starts_at, ends_at, total_duration_minutes, total_price_cents)
	      VALUES ($1, $2, $3, $4, $5, 'confirmed'::booking_status, now() + interval '1 day', now() + interval '1 day 30 minutes', 30, 1000)`, booking, target, cust, pro, "RM-"+u)
	exec(`INSERT INTO booking_services (tenant_id, booking_id, service_id, service_name_snapshot, duration_minutes_snapshot, price_cents_snapshot) VALUES ($1, $2, $3, 'S', 30, 1000)`, target, booking, svc)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM bookings WHERE tenant_id = ANY($1)`, []uuid.UUID{target, keep})
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = ANY($1)`, []uuid.UUID{target, keep})
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []uuid.UUID{owner, demo, shared, superadmin, soloKeep})
	})

	plan, err := Build(ctx, pool, "rm-"+u)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Counts["marcações"] != 1 || plan.Counts["clientes"] != 1 || plan.Counts["serviços"] != 1 {
		t.Fatalf("contagens: %v", plan.Counts)
	}
	// A simulação não altera nada.
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, target).Scan(&n)
	if n != 1 {
		t.Fatal("a simulação não podia apagar nada")
	}
	// Eliminam-se o dono único e a conta de demonstração; ficam o partilhado, o superadmin e o da outra barbearia.
	got := strings.Join(plan.Users, ",")
	for _, want := range []string{"dono-" + u, "demo-" + u} {
		if !strings.Contains(got, want) {
			t.Fatalf("devia eliminar %s: %s", want, got)
		}
	}
	for _, no := range []string{"partilhado-" + u, "super-" + u, "fica-" + u} {
		if strings.Contains(got, no) {
			t.Fatalf("não devia eliminar %s: %s", no, got)
		}
	}

	if _, err := Execute(ctx, pool, "rm-"+u); err != nil {
		t.Fatalf("eliminar: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM tenants WHERE id = '` + target.String() + `'`:                                                            0,
		`SELECT count(*) FROM bookings WHERE tenant_id = '` + target.String() + `'`:                                                    0,
		`SELECT count(*) FROM customers WHERE tenant_id = '` + target.String() + `'`:                                                   0,
		`SELECT count(*) FROM users WHERE id IN ('` + owner.String() + `','` + demo.String() + `')`:                                    0,
		`SELECT count(*) FROM users WHERE id IN ('` + shared.String() + `','` + superadmin.String() + `','` + soloKeep.String() + `')`: 3,
		`SELECT count(*) FROM tenants WHERE id = '` + keep.String() + `'`:                                                              1,
		`SELECT count(*) FROM tenant_memberships WHERE tenant_id = '` + keep.String() + `'`:                                            2,
	} {
		var got int
		if err := pool.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s → %d (esperado %d) %v", q, got, want, err)
		}
	}
	if _, err := Execute(ctx, pool, "rm-"+u); err != ErrNotFound {
		t.Fatalf("segunda eliminação devia dar ErrNotFound: %v", err)
	}
}
