package entitlements

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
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
	cfg.MaxConns = 16
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newTenant(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	slug := "ent-" + strings.ReplaceAll(id.String()[:8], "-", "")
	if _, err := pool.Exec(context.Background(), `INSERT INTO tenants (id, slug, name, status) VALUES ($1, $2, $2, 'active')`, id, slug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, id) })
	return id
}

func assign(t *testing.T, pool *pgxpool.Pool, in AssignInput) error {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := Assign(ctx, tx, in, time.Now()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func addProfessional(t *testing.T, pool *pgxpool.Pool, tenant uuid.UUID) error {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := CheckCanActivateProfessional(ctx, tx, tenant); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO professionals (tenant_id, name, is_active) VALUES ($1, 'P', true)`, tenant); err != nil {
		t.Fatal(err)
	}
	return tx.Commit(ctx)
}

func TestSemSubscricaoUsaPlanoInternoSemLimites(t *testing.T) {
	pool := testPool(t)
	tenant := newTenant(t, pool)
	e, err := Load(context.Background(), pool, tenant, time.Now())
	if err != nil || e.PlanKey != LegacyPlan || e.MaxProfessionals != nil || !e.Allows(FeatureActivityReports) {
		t.Fatalf("esperado plano interno sem limites: %+v err=%v", e, err)
	}
	for i := 0; i < 8; i++ {
		if err := addProfessional(t, pool, tenant); err != nil {
			t.Fatalf("plano interno não deve limitar: %v", err)
		}
	}
}

func TestLimiteDeProfissionaisPorPlanoEExtras(t *testing.T) {
	pool := testPool(t)
	tenant := newTenant(t, pool)
	if err := assign(t, pool, AssignInput{TenantID: tenant, PlanKey: "solo", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if err := addProfessional(t, pool, tenant); err != nil {
		t.Fatalf("o primeiro profissional cabe no Solo: %v", err)
	}
	err := addProfessional(t, pool, tenant)
	var limit ProfessionalLimitError
	if !errors.As(err, &limit) || limit.Limit != 1 || !errors.Is(err, ErrProfessionalLimit) {
		t.Fatalf("o segundo profissional deve exceder o Solo: %v", err)
	}
	// Business: 6 + 2 extras = 8.
	if err := assign(t, pool, AssignInput{TenantID: tenant, PlanKey: "business", Status: "active", ExtraProfessionals: 2}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		if err := addProfessional(t, pool, tenant); err != nil {
			t.Fatalf("profissional %d deve caber no Business+2: %v", i+2, err)
		}
	}
	if err := addProfessional(t, pool, tenant); !errors.Is(err, ErrProfessionalLimit) {
		t.Fatalf("o 9.º deve exceder 6+2: %v", err)
	}
}

func TestCriacoesSimultaneasNaoFuramOLimite(t *testing.T) {
	pool := testPool(t)
	tenant := newTenant(t, pool)
	if err := assign(t, pool, AssignInput{TenantID: tenant, PlanKey: "studio", Status: "active"}); err != nil { // máx. 3
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if addProfessional(t, pool, tenant) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var n int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM professionals WHERE tenant_id = $1`, tenant).Scan(&n)
	if ok != 3 || n != 3 {
		t.Fatalf("esperado exatamente 3 criações, obtidas %d (na base: %d)", ok, n)
	}
}

func TestFeatureDoPlano(t *testing.T) {
	pool := testPool(t)
	tenant := newTenant(t, pool)
	_ = assign(t, pool, AssignInput{TenantID: tenant, PlanKey: "solo", Status: "active"})
	if err := RequireFeature(context.Background(), pool, tenant, FeatureActivityReports); !errors.Is(err, ErrFeatureNotIncluded) {
		t.Fatalf("Solo não inclui relatórios de atividade: %v", err)
	}
	_ = assign(t, pool, AssignInput{TenantID: tenant, PlanKey: "studio", Status: "active"})
	if err := RequireFeature(context.Background(), pool, tenant, FeatureActivityReports); err != nil {
		t.Fatalf("Studio inclui relatórios de atividade: %v", err)
	}
}

func TestFoundersPrecoPromocionalETampoDeVagas(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	key := "t" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := pool.Exec(ctx, `INSERT INTO campaigns (key, name, max_enrollments, starts_at, ends_at, trial_days, promo_months, promo_prices, is_active)
		VALUES ($1, 'Teste', 2, now() - interval '1 day', now() + interval '30 days', 30, 6, '{"solo":990}', true)`, key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tenant_subscriptions WHERE campaign_key = $1`, key)
		_, _ = pool.Exec(ctx, `DELETE FROM campaigns WHERE key = $1`, key)
	})

	a, b, c := newTenant(t, pool), newTenant(t, pool), newTenant(t, pool)
	if err := assign(t, pool, AssignInput{TenantID: a, PlanKey: "solo", Status: "trialing", TrialDays: 30, CampaignKey: key}); err != nil {
		t.Fatal(err)
	}
	e, _ := Load(ctx, pool, a, time.Now())
	if e.PriceCents != 990 || e.Status != "trialing" || e.TrialExpired {
		t.Fatalf("preço promocional esperado 990 em trial: %+v", e)
	}
	// Passados trial (30 d) + 6 meses promocionais, volta ao preço normal do plano.
	late, _ := Load(ctx, pool, a, time.Now().AddDate(0, 7, 0))
	if late.PriceCents != 1290 || !late.TrialExpired {
		t.Fatalf("após a promoção esperado 1290 e trial expirado: %+v", late)
	}
	// Plano sem preço promocional não é elegível.
	if err := assign(t, pool, AssignInput{TenantID: b, PlanKey: "studio", Status: "trialing", TrialDays: 30, CampaignKey: key}); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("studio não tem preço na campanha: %v", err)
	}
	if err := assign(t, pool, AssignInput{TenantID: b, PlanKey: "solo", Status: "trialing", TrialDays: 30, CampaignKey: key}); err != nil {
		t.Fatal(err)
	}
	// 2 vagas ocupadas: a terceira é recusada.
	if err := assign(t, pool, AssignInput{TenantID: c, PlanKey: "solo", Status: "trialing", TrialDays: 30, CampaignKey: key}); !errors.Is(err, ErrCampaignClosed) {
		t.Fatalf("campanha cheia deve recusar: %v", err)
	}
	// Reatribuir a mesma barbearia não consome vaga extra.
	if err := assign(t, pool, AssignInput{TenantID: a, PlanKey: "solo", Status: "active", CampaignKey: key}); err != nil {
		t.Fatalf("reatribuição da mesma barbearia: %v", err)
	}
	st, _ := LoadCampaign(ctx, pool, key, time.Now())
	if st.Remaining != 0 || st.Open {
		t.Fatalf("campanha deve estar cheia: %+v", st)
	}
}

func TestAdesoesSimultaneasNaoUltrapassamVagas(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	key := "c" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if _, err := pool.Exec(ctx, `INSERT INTO campaigns (key, name, max_enrollments, starts_at, ends_at, promo_prices, is_active)
		VALUES ($1, 'Corrida', 3, now() - interval '1 day', now() + interval '30 days', '{"solo":990}', true)`, key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tenant_subscriptions WHERE campaign_key = $1`, key)
		_, _ = pool.Exec(ctx, `DELETE FROM campaigns WHERE key = $1`, key)
	})
	var tenants []uuid.UUID
	for i := 0; i < 12; i++ {
		tenants = append(tenants, newTenant(t, pool))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for _, id := range tenants {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx, err := pool.Begin(ctx)
			if err != nil {
				return
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if Assign(ctx, tx, AssignInput{TenantID: id, PlanKey: "solo", Status: "trialing", TrialDays: 30, CampaignKey: key}, time.Now()) != nil {
				return
			}
			if tx.Commit(ctx) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM tenant_subscriptions WHERE campaign_key = $1`, key).Scan(&n)
	if ok != 3 || n != 3 {
		t.Fatalf("esperadas exatamente 3 adesões, obtidas %d (na base: %d)", ok, n)
	}
}

var _ = pgx.ErrNoRows
