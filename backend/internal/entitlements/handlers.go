package entitlements

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PublicPlan struct {
	Key                    string          `json:"key"`
	Name                   string          `json:"name"`
	PriceCents             int             `json:"priceCents"` // por mês, sem IVA
	ExtraProfessionalCents int             `json:"extraProfessionalCents"`
	MaxProfessionals       *int            `json:"maxProfessionals"`
	Features               map[string]bool `json:"features"`
}

// PublicPlansHandler devolve o preçário e a campanha Founders (se estiver aberta).
// É a única fonte de preços para a landing: nada está escrito nos componentes.
func PublicPlansHandler(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := pool.Query(r.Context(), `
			SELECT key, name, price_cents, extra_professional_cents, max_professionals, features
			FROM plans WHERE is_public AND is_active ORDER BY sort_order, key`)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar planos"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		plans := []PublicPlan{}
		for rows.Next() {
			var p PublicPlan
			var raw []byte
			if err := rows.Scan(&p.Key, &p.Name, &p.PriceCents, &p.ExtraProfessionalCents, &p.MaxProfessionals, &raw); err != nil {
				http.Error(w, `{"error":"erro ao carregar planos"}`, http.StatusInternalServerError)
				return
			}
			p.Features = map[string]bool{}
			_ = json.Unmarshal(raw, &p.Features)
			plans = append(plans, p)
		}
		out := map[string]any{"currency": "EUR", "vatIncluded": false, "plans": plans, "commission": 0}
		if c, err := LoadCampaign(r.Context(), pool, "founders", time.Now()); err == nil && c.Open {
			out["campaign"] = c
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_ = json.NewEncoder(w).Encode(out)
	}
}
