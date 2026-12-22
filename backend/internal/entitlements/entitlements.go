// Package entitlements centraliza planos, limites e funcionalidades por barbearia.
// A validação é sempre feita no backend; o frontend só mostra o que esta camada devolve.
package entitlements

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Funcionalidades que o backend realmente aplica. Chaves em `plans.features` que não constem
// daqui são apenas informativas e nunca desbloqueiam nada.
const (
	FeatureTeamManagement  = "team_management"
	FeatureActivityReports = "activity_reports"
	FeaturePermissions     = "permissions"
)

const LegacyPlan = "legacy"

var (
	ErrProfessionalLimit  = errors.New("limite de profissionais do plano atingido")
	ErrFeatureNotIncluded = errors.New("funcionalidade não incluída no plano")
	ErrCampaignClosed     = errors.New("campanha encerrada ou sem vagas")
	ErrNotEligible        = errors.New("o plano não é elegível para esta campanha")
	ErrUnknownPlan        = errors.New("plano inexistente ou inativo")
)

// Querier é satisfeito por *pgxpool.Pool e pgx.Tx.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type Entitlements struct {
	PlanKey          string          `json:"planKey"`
	PlanName         string          `json:"planName"`
	Status           string          `json:"status"`
	MaxProfessionals *int            `json:"maxProfessionals"` // nil = sem limite (já com extras)
	Features         map[string]bool `json:"features"`
	TrialEndsAt      *time.Time      `json:"trialEndsAt,omitempty"`
	TrialExpired     bool            `json:"trialExpired"`
	CampaignKey      *string         `json:"campaignKey,omitempty"`
	PriceCents       int             `json:"priceCents"` // preço mensal em vigor (promocional ou normal), sem IVA
}

func (e *Entitlements) Allows(feature string) bool { return e.Features[feature] }

// Load devolve os direitos da barbearia. Sem subscrição aplica-se o plano interno (sem limites),
// para nunca bloquear barbearias anteriores a este modelo.
func Load(ctx context.Context, q Querier, tenantID uuid.UUID, now time.Time) (*Entitlements, error) {
	var (
		e                 Entitlements
		maxProf           *int
		extra             int
		featuresRaw       []byte
		planPrice         int
		promoPrice        *int
		promoEnds         *time.Time
		subscriptionFound = true
	)
	err := q.QueryRow(ctx, `
		SELECT p.key, p.name, s.status, p.max_professionals, s.extra_professionals, p.features,
		       s.trial_ends_at, s.campaign_key, p.price_cents, s.promo_price_cents, s.promo_ends_at
		FROM tenant_subscriptions s JOIN plans p ON p.key = s.plan_key
		WHERE s.tenant_id = $1
	`, tenantID).Scan(&e.PlanKey, &e.PlanName, &e.Status, &maxProf, &extra, &featuresRaw,
		&e.TrialEndsAt, &e.CampaignKey, &planPrice, &promoPrice, &promoEnds)
	if errors.Is(err, pgx.ErrNoRows) {
		subscriptionFound = false
		err = q.QueryRow(ctx, `SELECT key, name, max_professionals, features FROM plans WHERE key = $1`, LegacyPlan).
			Scan(&e.PlanKey, &e.PlanName, &maxProf, &featuresRaw)
		e.Status = "active"
	}
	if err != nil {
		return nil, err
	}
	e.Features = map[string]bool{}
	if err := json.Unmarshal(featuresRaw, &e.Features); err != nil {
		return nil, fmt.Errorf("features do plano %s: %w", e.PlanKey, err)
	}
	if maxProf != nil {
		n := *maxProf + extra
		e.MaxProfessionals = &n
	}
	e.PriceCents = planPrice
	if promoPrice != nil && promoEnds != nil && now.Before(*promoEnds) {
		e.PriceCents = *promoPrice
	}
	e.TrialExpired = e.Status == "trialing" && e.TrialEndsAt != nil && now.After(*e.TrialEndsAt)
	_ = subscriptionFound
	return &e, nil
}

// RequireFeature devolve ErrFeatureNotIncluded se o plano não inclui a funcionalidade.
func RequireFeature(ctx context.Context, q Querier, tenantID uuid.UUID, feature string) error {
	e, err := Load(ctx, q, tenantID, time.Now())
	if err != nil {
		return err
	}
	if !e.Allows(feature) {
		return ErrFeatureNotIncluded
	}
	return nil
}

// ProfessionalLimitError indica o limite que foi atingido.
type ProfessionalLimitError struct{ Limit int }

func (e ProfessionalLimitError) Error() string { return ErrProfessionalLimit.Error() }
func (e ProfessionalLimitError) Unwrap() error { return ErrProfessionalLimit }

// CheckCanActivateProfessional deve ser chamada dentro da transação que cria ou reativa um
// profissional. Serializa por barbearia, para duas criações em simultâneo não furarem o limite.
func CheckCanActivateProfessional(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, tenantID.String()+":professionals:limit"); err != nil {
		return err
	}
	e, err := Load(ctx, tx, tenantID, time.Now())
	if err != nil {
		return err
	}
	if e.MaxProfessionals == nil {
		return nil
	}
	var active int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM professionals WHERE tenant_id = $1 AND is_active = true`, tenantID).Scan(&active); err != nil {
		return err
	}
	if active >= *e.MaxProfessionals {
		return ProfessionalLimitError{Limit: *e.MaxProfessionals}
	}
	return nil
}
