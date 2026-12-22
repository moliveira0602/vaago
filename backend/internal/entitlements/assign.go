package entitlements

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AssignInput atribui um plano a uma barbearia (feito pelo Superadmin ou no registo).
type AssignInput struct {
	TenantID           uuid.UUID
	PlanKey            string
	Status             string // trialing | active | past_due | cancelled
	TrialDays          int    // só com Status=trialing
	ExtraProfessionals int
	CampaignKey        string // opcional: Founders
	Note               string
}

// Assign grava a subscrição dentro da transação. Com campanha, bloqueia a campanha
// (FOR UPDATE) para o limite de vagas nunca ser ultrapassado em adesões simultâneas.
func Assign(ctx context.Context, tx pgx.Tx, in AssignInput, now time.Time) error {
	var active bool
	if err := tx.QueryRow(ctx, `SELECT is_active FROM plans WHERE key = $1`, in.PlanKey).Scan(&active); err != nil || !active {
		return ErrUnknownPlan
	}
	var trialEnds *time.Time
	if in.Status == "trialing" {
		t := now.AddDate(0, 0, in.TrialDays)
		trialEnds = &t
	}
	var campaign *string
	var promoPrice *int
	var promoEnds *time.Time
	if in.CampaignKey != "" {
		var (
			isActive         bool
			startsAt, endsAt time.Time
			maxEnroll, trial int
			promoMonths      int
			pricesRaw        []byte
		)
		err := tx.QueryRow(ctx, `SELECT is_active, starts_at, ends_at, max_enrollments, trial_days, promo_months, promo_prices
			FROM campaigns WHERE key = $1 FOR UPDATE`, in.CampaignKey).
			Scan(&isActive, &startsAt, &endsAt, &maxEnroll, &trial, &promoMonths, &pricesRaw)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!isActive || now.Before(startsAt) || now.After(endsAt))) {
			return ErrCampaignClosed
		}
		if err != nil {
			return err
		}
		var enrolled int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_subscriptions WHERE campaign_key = $1 AND tenant_id <> $2`, in.CampaignKey, in.TenantID).Scan(&enrolled); err != nil {
			return err
		}
		if enrolled >= maxEnroll {
			return ErrCampaignClosed
		}
		prices := map[string]int{}
		if err := json.Unmarshal(pricesRaw, &prices); err != nil {
			return err
		}
		price, ok := prices[in.PlanKey]
		if !ok {
			return ErrNotEligible
		}
		promoPrice = &price
		// O preço promocional conta a partir do fim do período experimental.
		start := now
		if trialEnds != nil {
			start = *trialEnds
		}
		end := start.AddDate(0, promoMonths, 0)
		promoEnds = &end
		campaign = &in.CampaignKey
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO tenant_subscriptions (tenant_id, plan_key, status, trial_ends_at, extra_professionals, campaign_key, promo_price_cents, promo_ends_at, note)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))
		ON CONFLICT (tenant_id) DO UPDATE SET
		  plan_key = EXCLUDED.plan_key, status = EXCLUDED.status, trial_ends_at = EXCLUDED.trial_ends_at,
		  extra_professionals = EXCLUDED.extra_professionals, campaign_key = EXCLUDED.campaign_key,
		  promo_price_cents = EXCLUDED.promo_price_cents, promo_ends_at = EXCLUDED.promo_ends_at,
		  note = EXCLUDED.note, updated_at = now()
	`, in.TenantID, in.PlanKey, in.Status, trialEnds, in.ExtraProfessionals, campaign, promoPrice, promoEnds, in.Note)
	return err
}

// CampaignStatus resume uma campanha para mostrar ao público (vagas restantes).
type CampaignStatus struct {
	Key            string         `json:"key"`
	Name           string         `json:"name"`
	TrialDays      int            `json:"trialDays"`
	PromoMonths    int            `json:"promoMonths"`
	PromoPrices    map[string]int `json:"promoPrices"`
	MaxEnrollments int            `json:"maxEnrollments"`
	Remaining      int            `json:"remaining"`
	StartsAt       time.Time      `json:"startsAt"`
	EndsAt         time.Time      `json:"endsAt"`
	IsActive       bool           `json:"isActive"`
	Open           bool           `json:"open"` // ativa, dentro das datas e com vagas
}

func LoadCampaign(ctx context.Context, q Querier, key string, now time.Time) (*CampaignStatus, error) {
	var c CampaignStatus
	var raw []byte
	var enrolled int
	err := q.QueryRow(ctx, `
		SELECT c.key, c.name, c.trial_days, c.promo_months, c.promo_prices, c.max_enrollments, c.starts_at, c.ends_at, c.is_active,
		       (SELECT count(*) FROM tenant_subscriptions s WHERE s.campaign_key = c.key)
		FROM campaigns c WHERE c.key = $1`, key).
		Scan(&c.Key, &c.Name, &c.TrialDays, &c.PromoMonths, &raw, &c.MaxEnrollments, &c.StartsAt, &c.EndsAt, &c.IsActive, &enrolled)
	if err != nil {
		return nil, err
	}
	c.PromoPrices = map[string]int{}
	if err := json.Unmarshal(raw, &c.PromoPrices); err != nil {
		return nil, err
	}
	c.Remaining = c.MaxEnrollments - enrolled
	if c.Remaining < 0 {
		c.Remaining = 0
	}
	c.Open = c.IsActive && !now.Before(c.StartsAt) && !now.After(c.EndsAt) && c.Remaining > 0
	return &c, nil
}
