package business

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/vaggo/backend/internal/entitlements"
)

type reportDay struct {
	Date         string `json:"date"`
	Bookings     int    `json:"bookings"`
	RevenueCents int    `json:"revenueCents"`
}

type reportItem struct {
	Name         string `json:"name"`
	Count        int    `json:"count"`
	RevenueCents int    `json:"revenueCents"`
}

type reportsResponse struct {
	Days    int `json:"days"`
	Summary struct {
		Bookings          int     `json:"bookings"`
		Completed         int     `json:"completed"`
		Cancelled         int     `json:"cancelled"`
		NoShow            int     `json:"noShow"`
		RevenueCents      int     `json:"revenueCents"`
		AvgTicketCents    int     `json:"avgTicketCents"`
		CancellationRate  float64 `json:"cancellationRate"`
		NoShowRate        float64 `json:"noShowRate"`
		NewCustomers      int     `json:"newCustomers"`
		ReturningCustomer int     `json:"returningCustomers"`
	} `json:"summary"`
	ByDay          []reportDay  `json:"byDay"`
	TopServices    []reportItem `json:"topServices"`
	ByProfessional []reportItem `json:"byProfessional"`
	ByWeekday      []int        `json:"byWeekday"` // 0 = domingo
	ShowMoney      bool         `json:"showMoney"`
}

// ReportsHandler devolve indicadores de negócio dos últimos N dias (7, 30 ou 90).
func (h *Handler) ReportsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}
		if err := entitlements.RequireFeature(r.Context(), h.pool, scope.tenantID, entitlements.FeatureActivityReports); err != nil {
			if errors.Is(err, entitlements.ErrFeatureNotIncluded) {
				http.Error(w, `{"error":"os relatórios de atividade não estão incluídos no seu plano","code":"plan_feature"}`, http.StatusPaymentRequired)
				return
			}
			http.Error(w, `{"error":"erro ao validar o plano"}`, http.StatusInternalServerError)
			return
		}
		days, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("days")))
		if days != 7 && days != 90 {
			days = 30
		}
		ctx := r.Context()

		var timezone string
		_ = h.pool.QueryRow(ctx, `SELECT timezone FROM tenants WHERE id = $1`, scope.tenantID).Scan(&timezone)
		loc, err := time.LoadLocation(timezone)
		if err != nil {
			loc, timezone = time.UTC, "UTC"
		}
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		from := today.AddDate(0, 0, -(days - 1))
		to := today.AddDate(0, 0, 1)

		out := reportsResponse{Days: days, ShowMoney: scope.role != "barber", ByDay: []reportDay{}, TopServices: []reportItem{}, ByProfessional: []reportItem{}, ByWeekday: make([]int, 7)}

		err = h.pool.QueryRow(ctx, `
			SELECT COUNT(*) FILTER (WHERE status NOT IN ('cancelled','no_show')),
			       COUNT(*) FILTER (WHERE status = 'completed'),
			       COUNT(*) FILTER (WHERE status = 'cancelled'),
			       COUNT(*) FILTER (WHERE status = 'no_show'),
			       COALESCE(SUM(total_price_cents) FILTER (WHERE status = 'completed'), 0)
			FROM bookings
			WHERE tenant_id = $1 AND starts_at >= $2 AND starts_at < $3 AND ($4::uuid IS NULL OR professional_id = $4)
		`, scope.tenantID, from.UTC(), to.UTC(), scope.professionalID).Scan(
			&out.Summary.Bookings, &out.Summary.Completed, &out.Summary.Cancelled, &out.Summary.NoShow, &out.Summary.RevenueCents)
		if err != nil {
			http.Error(w, `{"error":"erro ao calcular relatórios"}`, http.StatusInternalServerError)
			return
		}
		if out.Summary.Completed > 0 {
			out.Summary.AvgTicketCents = out.Summary.RevenueCents / out.Summary.Completed
		}
		if all := out.Summary.Bookings + out.Summary.Cancelled + out.Summary.NoShow; all > 0 {
			out.Summary.CancellationRate = float64(out.Summary.Cancelled) / float64(all)
			out.Summary.NoShowRate = float64(out.Summary.NoShow) / float64(all)
		}

		_ = h.pool.QueryRow(ctx, `
			WITH first_b AS (
			  SELECT customer_id, MIN(starts_at) AS first_at
			  FROM bookings WHERE tenant_id = $1 AND status NOT IN ('cancelled','no_show') AND ($4::uuid IS NULL OR professional_id = $4)
			  GROUP BY customer_id
			), in_period AS (
			  SELECT DISTINCT customer_id FROM bookings
			  WHERE tenant_id = $1 AND status NOT IN ('cancelled','no_show') AND starts_at >= $2 AND starts_at < $3
			    AND ($4::uuid IS NULL OR professional_id = $4)
			)
			SELECT COUNT(*) FILTER (WHERE f.first_at >= $2),
			       COUNT(*) FILTER (WHERE f.first_at < $2)
			FROM in_period i JOIN first_b f ON f.customer_id = i.customer_id
		`, scope.tenantID, from.UTC(), to.UTC(), scope.professionalID).Scan(&out.Summary.NewCustomers, &out.Summary.ReturningCustomer)

		rows, err := h.pool.Query(ctx, `
			SELECT to_char(d, 'YYYY-MM-DD'), COALESCE(x.n, 0), COALESCE(x.rev, 0)
			FROM generate_series($2::date, $3::date, interval '1 day') d
			LEFT JOIN (
			  SELECT (starts_at AT TIME ZONE $5)::date AS day,
			         COUNT(*) FILTER (WHERE status NOT IN ('cancelled','no_show')) AS n,
			         SUM(total_price_cents) FILTER (WHERE status = 'completed') AS rev
			  FROM bookings WHERE tenant_id = $1 AND starts_at >= $6 AND starts_at < $7 AND ($4::uuid IS NULL OR professional_id = $4)
			  GROUP BY 1
			) x ON x.day = d::date
			ORDER BY d
		`, scope.tenantID, from.Format("2006-01-02"), today.Format("2006-01-02"), scope.professionalID, timezone, from.UTC(), to.UTC())
		if err == nil {
			for rows.Next() {
				var d reportDay
				if rows.Scan(&d.Date, &d.Bookings, &d.RevenueCents) == nil {
					out.ByDay = append(out.ByDay, d)
				}
			}
			rows.Close()
		}

		if rows, err := h.pool.Query(ctx, `
			SELECT bs.service_name_snapshot, COUNT(*), COALESCE(SUM(bs.price_cents_snapshot), 0)
			FROM booking_services bs JOIN bookings b ON b.tenant_id = bs.tenant_id AND b.id = bs.booking_id
			WHERE b.tenant_id = $1 AND b.status = 'completed' AND b.starts_at >= $2 AND b.starts_at < $3 AND ($4::uuid IS NULL OR b.professional_id = $4)
			GROUP BY 1 ORDER BY 2 DESC, 3 DESC LIMIT 5
		`, scope.tenantID, from.UTC(), to.UTC(), scope.professionalID); err == nil {
			for rows.Next() {
				var it reportItem
				if rows.Scan(&it.Name, &it.Count, &it.RevenueCents) == nil {
					out.TopServices = append(out.TopServices, it)
				}
			}
			rows.Close()
		}

		if rows, err := h.pool.Query(ctx, `
			SELECT p.name, COUNT(*), COALESCE(SUM(b.total_price_cents), 0)
			FROM bookings b JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			WHERE b.tenant_id = $1 AND b.status = 'completed' AND b.starts_at >= $2 AND b.starts_at < $3 AND ($4::uuid IS NULL OR b.professional_id = $4)
			GROUP BY p.name ORDER BY 2 DESC, 3 DESC LIMIT 8
		`, scope.tenantID, from.UTC(), to.UTC(), scope.professionalID); err == nil {
			for rows.Next() {
				var it reportItem
				if rows.Scan(&it.Name, &it.Count, &it.RevenueCents) == nil {
					out.ByProfessional = append(out.ByProfessional, it)
				}
			}
			rows.Close()
		}

		if rows, err := h.pool.Query(ctx, `
			SELECT EXTRACT(dow FROM starts_at AT TIME ZONE $5)::int, COUNT(*)
			FROM bookings WHERE tenant_id = $1 AND status NOT IN ('cancelled','no_show') AND starts_at >= $2 AND starts_at < $3 AND ($4::uuid IS NULL OR professional_id = $4)
			GROUP BY 1
		`, scope.tenantID, from.UTC(), to.UTC(), scope.professionalID, timezone); err == nil {
			for rows.Next() {
				var dow, n int
				if rows.Scan(&dow, &n) == nil && dow >= 0 && dow < 7 {
					out.ByWeekday[dow] = n
				}
			}
			rows.Close()
		}

		if !out.ShowMoney {
			out.Summary.RevenueCents, out.Summary.AvgTicketCents = 0, 0
			for i := range out.ByDay {
				out.ByDay[i].RevenueCents = 0
			}
			for i := range out.TopServices {
				out.TopServices[i].RevenueCents = 0
			}
			for i := range out.ByProfessional {
				out.ByProfessional[i].RevenueCents = 0
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

type reviewItem struct {
	Rating       int       `json:"rating"`
	Comment      string    `json:"comment,omitempty"`
	Customer     string    `json:"customer"`
	Professional string    `json:"professional"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ReviewsHandler devolve a média, a distribuição e as avaliações mais recentes.
func (h *Handler) ReviewsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}
		ctx := r.Context()
		out := struct {
			Average      float64      `json:"average"`
			Count        int          `json:"count"`
			Distribution [5]int       `json:"distribution"` // índice 0 = 1 estrela
			Items        []reviewItem `json:"items"`
		}{Items: []reviewItem{}}

		_ = h.pool.QueryRow(ctx, `
			SELECT COALESCE(ROUND(AVG(rating)::numeric, 1), 0)::float8, COUNT(*)
			FROM reviews WHERE tenant_id = $1 AND is_visible AND ($2::uuid IS NULL OR professional_id = $2)
		`, scope.tenantID, scope.professionalID).Scan(&out.Average, &out.Count)

		if rows, err := h.pool.Query(ctx, `
			SELECT rating, COUNT(*) FROM reviews
			WHERE tenant_id = $1 AND is_visible AND ($2::uuid IS NULL OR professional_id = $2) GROUP BY rating
		`, scope.tenantID, scope.professionalID); err == nil {
			for rows.Next() {
				var rt, n int
				if rows.Scan(&rt, &n) == nil && rt >= 1 && rt <= 5 {
					out.Distribution[rt-1] = n
				}
			}
			rows.Close()
		}

		if rows, err := h.pool.Query(ctx, `
			SELECT rv.rating, COALESCE(rv.comment, ''), c.full_name, p.name, rv.created_at
			FROM reviews rv
			JOIN customers c ON c.tenant_id = rv.tenant_id AND c.id = rv.customer_id
			JOIN professionals p ON p.tenant_id = rv.tenant_id AND p.id = rv.professional_id
			WHERE rv.tenant_id = $1 AND rv.is_visible AND ($2::uuid IS NULL OR rv.professional_id = $2)
			ORDER BY rv.created_at DESC LIMIT 20
		`, scope.tenantID, scope.professionalID); err == nil {
			for rows.Next() {
				var it reviewItem
				var full string
				if rows.Scan(&it.Rating, &it.Comment, &full, &it.Professional, &it.CreatedAt) == nil {
					f := strings.Fields(full)
					it.Customer = full
					if len(f) > 1 {
						it.Customer = f[0] + " " + string([]rune(f[len(f)-1])[:1]) + "."
					}
					out.Items = append(out.Items, it)
				}
			}
			rows.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}
