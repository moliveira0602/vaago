package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/entitlements"
)

// Só estas funcionalidades são aplicadas pelo backend; outras chaves são recusadas para o
// Superadmin não "ativar" no plano algo que a plataforma não implementa.
var knownFeatures = map[string]bool{
	entitlements.FeatureTeamManagement:  true,
	entitlements.FeatureActivityReports: true,
	entitlements.FeaturePermissions:     true,
}

type planRow struct {
	Key                    string          `json:"key"`
	Name                   string          `json:"name"`
	PriceCents             int             `json:"priceCents"`
	ExtraProfessionalCents int             `json:"extraProfessionalCents"`
	MaxProfessionals       *int            `json:"maxProfessionals"`
	Features               map[string]bool `json:"features"`
	IsPublic               bool            `json:"isPublic"`
	IsActive               bool            `json:"isActive"`
	SortOrder              int             `json:"sortOrder"`
	Tenants                int             `json:"tenants"`
}

// ListPlansHandler: planos (com nº de barbearias) e campanhas.
func (h *Handler) ListPlansHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := h.pool.Query(r.Context(), `
			SELECT p.key, p.name, p.price_cents, p.extra_professional_cents, p.max_professionals, p.features,
			       p.is_public, p.is_active, p.sort_order,
			       (SELECT count(*) FROM tenant_subscriptions s WHERE s.plan_key = p.key)
			FROM plans p ORDER BY p.sort_order, p.key`)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao carregar planos")
			return
		}
		defer rows.Close()
		plans := []planRow{}
		for rows.Next() {
			var p planRow
			var raw []byte
			if err := rows.Scan(&p.Key, &p.Name, &p.PriceCents, &p.ExtraProfessionalCents, &p.MaxProfessionals, &raw, &p.IsPublic, &p.IsActive, &p.SortOrder, &p.Tenants); err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao carregar planos")
				return
			}
			p.Features = map[string]bool{}
			_ = json.Unmarshal(raw, &p.Features)
			plans = append(plans, p)
		}
		campaigns := []*entitlements.CampaignStatus{}
		crow, err := h.pool.Query(r.Context(), `SELECT key FROM campaigns ORDER BY key`)
		if err == nil {
			var keys []string
			for crow.Next() {
				var k string
				if crow.Scan(&k) == nil {
					keys = append(keys, k)
				}
			}
			crow.Close()
			for _, k := range keys {
				if c, err := entitlements.LoadCampaign(r.Context(), h.pool, k, time.Now()); err == nil {
					campaigns = append(campaigns, c)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"plans": plans, "campaigns": campaigns, "knownFeatures": []string{
			entitlements.FeatureTeamManagement, entitlements.FeatureActivityReports, entitlements.FeaturePermissions}})
	}
}

// UpdatePlanHandler altera preço, limites e funcionalidades de um plano (auditado).
func (h *Handler) UpdatePlanHandler() http.HandlerFunc {
	type request struct {
		Name                   string          `json:"name"`
		PriceCents             int             `json:"priceCents"`
		ExtraProfessionalCents int             `json:"extraProfessionalCents"`
		MaxProfessionals       *int            `json:"maxProfessionals"`
		Features               map[string]bool `json:"features"`
		IsPublic               bool            `json:"isPublic"`
		IsActive               bool            `json:"isActive"`
		SortOrder              int             `json:"sortOrder"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		key := chi.URLParam(r, "key")
		var req request
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		switch {
		case req.Name == "" || len(req.Name) > 60:
			writeError(w, http.StatusBadRequest, "nome do plano inválido")
			return
		case req.PriceCents < 0 || req.PriceCents > 1_000_00 || req.ExtraProfessionalCents < 0 || req.ExtraProfessionalCents > 1_000_00:
			writeError(w, http.StatusBadRequest, "preço inválido")
			return
		case req.MaxProfessionals != nil && (*req.MaxProfessionals < 1 || *req.MaxProfessionals > 500):
			writeError(w, http.StatusBadRequest, "limite de profissionais inválido")
			return
		}
		for f := range req.Features {
			if !knownFeatures[f] {
				writeError(w, http.StatusBadRequest, "funcionalidade desconhecida: "+f)
				return
			}
		}
		if key == entitlements.LegacyPlan && (!req.IsActive || req.MaxProfessionals != nil) {
			writeError(w, http.StatusBadRequest, "o plano interno não pode ser limitado nem desativado")
			return
		}
		feat, _ := json.Marshal(req.Features)
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar o plano")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		tag, err := tx.Exec(r.Context(), `
			UPDATE plans SET name = $2, price_cents = $3, extra_professional_cents = $4, max_professionals = $5,
			       features = $6::jsonb, is_public = $7, is_active = $8, sort_order = $9, updated_at = now()
			WHERE key = $1`, key, req.Name, req.PriceCents, req.ExtraProfessionalCents, req.MaxProfessionals, string(feat), req.IsPublic, req.IsActive, req.SortOrder)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar o plano")
			return
		}
		if tag.RowsAffected() == 0 {
			writeError(w, http.StatusNotFound, "plano não encontrado")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, nil, "plan.updated", "plan", key, map[string]any{
			"priceCents": req.PriceCents, "maxProfessionals": req.MaxProfessionals, "features": req.Features, "isPublic": req.IsPublic, "isActive": req.IsActive}); err != nil || tx.Commit(r.Context()) != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar o plano")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// UpdateCampaignHandler configura a campanha (vagas, datas, descontos, conversão).
func (h *Handler) UpdateCampaignHandler() http.HandlerFunc {
	type request struct {
		Name           string         `json:"name"`
		MaxEnrollments int            `json:"maxEnrollments"`
		StartsAt       time.Time      `json:"startsAt"`
		EndsAt         time.Time      `json:"endsAt"`
		TrialDays      int            `json:"trialDays"`
		PromoMonths    int            `json:"promoMonths"`
		PromoPrices    map[string]int `json:"promoPrices"`
		IsActive       bool           `json:"isActive"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		key := chi.URLParam(r, "key")
		var req request
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		switch {
		case req.Name == "" || len(req.Name) > 80:
			writeError(w, http.StatusBadRequest, "nome inválido")
			return
		case req.MaxEnrollments < 1 || req.MaxEnrollments > 100000:
			writeError(w, http.StatusBadRequest, "número de vagas inválido")
			return
		case !req.EndsAt.After(req.StartsAt):
			writeError(w, http.StatusBadRequest, "a data de fim tem de ser posterior à de início")
			return
		case req.TrialDays < 0 || req.TrialDays > 365 || req.PromoMonths < 0 || req.PromoMonths > 36:
			writeError(w, http.StatusBadRequest, "duração inválida")
			return
		}
		for plan, cents := range req.PromoPrices {
			var normal int
			if err := h.pool.QueryRow(r.Context(), `SELECT price_cents FROM plans WHERE key = $1 AND is_public`, plan).Scan(&normal); err != nil {
				writeError(w, http.StatusBadRequest, "plano inválido na campanha: "+plan)
				return
			}
			if cents < 0 || cents > normal {
				writeError(w, http.StatusBadRequest, "o preço promocional de "+plan+" não pode exceder o preço normal")
				return
			}
		}
		prices, _ := json.Marshal(req.PromoPrices)
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a campanha")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		tag, err := tx.Exec(r.Context(), `
			UPDATE campaigns SET name = $2, max_enrollments = $3, starts_at = $4, ends_at = $5, trial_days = $6,
			       promo_months = $7, promo_prices = $8::jsonb, is_active = $9, updated_at = now()
			WHERE key = $1`, key, req.Name, req.MaxEnrollments, req.StartsAt, req.EndsAt, req.TrialDays, req.PromoMonths, string(prices), req.IsActive)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a campanha")
			return
		}
		if tag.RowsAffected() == 0 {
			writeError(w, http.StatusNotFound, "campanha não encontrada")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, nil, "campaign.updated", "campaign", key, map[string]any{
			"maxEnrollments": req.MaxEnrollments, "isActive": req.IsActive, "promoPrices": req.PromoPrices}); err != nil || tx.Commit(r.Context()) != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a campanha")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// SetTenantSubscriptionHandler atribui plano/estado/campanha a uma barbearia (cobrança manual).
func (h *Handler) SetTenantSubscriptionHandler() http.HandlerFunc {
	type request struct {
		PlanKey            string `json:"planKey"`
		Status             string `json:"status"`
		TrialDays          int    `json:"trialDays"`
		ExtraProfessionals int    `json:"extraProfessionals"`
		CampaignKey        string `json:"campaignKey"`
		Note               string `json:"note"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "não autenticado")
			return
		}
		tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "identificador inválido")
			return
		}
		var req request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "pedido inválido")
			return
		}
		switch req.Status {
		case "trialing", "active", "past_due", "cancelled":
		default:
			writeError(w, http.StatusBadRequest, "estado inválido")
			return
		}
		if req.TrialDays < 0 || req.TrialDays > 365 || req.ExtraProfessionals < 0 || req.ExtraProfessionals > 100 || len(req.Note) > 500 {
			writeError(w, http.StatusBadRequest, "valores inválidos")
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a subscrição")
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		var exists bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM tenants WHERE id = $1)`, tenantID).Scan(&exists); err != nil || !exists {
			writeError(w, http.StatusNotFound, "barbearia não encontrada")
			return
		}
		if err := entitlements.Assign(r.Context(), tx, entitlements.AssignInput{
			TenantID: tenantID, PlanKey: strings.TrimSpace(req.PlanKey), Status: req.Status, TrialDays: req.TrialDays,
			ExtraProfessionals: req.ExtraProfessionals, CampaignKey: strings.TrimSpace(req.CampaignKey), Note: strings.TrimSpace(req.Note),
		}, time.Now()); err != nil {
			if errors.Is(err, entitlements.ErrUnknownPlan) || errors.Is(err, entitlements.ErrCampaignClosed) || errors.Is(err, entitlements.ErrNotEligible) {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, "erro ao guardar a subscrição")
			return
		}
		if err := h.staff.SubscriptionChanged(r.Context(), tx, tenantID); err != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a subscrição")
			return
		}
		if err := audit(r.Context(), tx, actor.ID, &tenantID, "subscription.set", "subscription", tenantID.String(), map[string]any{
			"planKey": req.PlanKey, "status": req.Status, "campaignKey": req.CampaignKey, "extraProfessionals": req.ExtraProfessionals}); err != nil || tx.Commit(r.Context()) != nil {
			writeError(w, http.StatusInternalServerError, "erro ao guardar a subscrição")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// GetTenantSubscriptionHandler devolve os direitos em vigor de uma barbearia.
func (h *Handler) GetTenantSubscriptionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "identificador inválido")
			return
		}
		e, err := entitlements.Load(r.Context(), h.pool, tenantID, time.Now())
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusInternalServerError, "erro ao carregar a subscrição")
			return
		}
		writeJSON(w, http.StatusOK, e)
	}
}
