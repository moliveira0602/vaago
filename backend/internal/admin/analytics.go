package admin

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
)

type funnelStep struct {
	Step  int    `json:"step"`
	Label string `json:"label"`
	Flows int    `json:"flows"`
}

type installRow struct {
	App       string `json:"app"`
	Shown     int    `json:"shown"`
	Accepted  int    `json:"accepted"`
	Dismissed int    `json:"dismissed"`
	Installed int    `json:"installed"`
	Push      int    `json:"pushEnabled"`
}

type analyticsSummary struct {
	Days  int       `json:"days"`
	Since time.Time `json:"since"`

	PageViews        int          `json:"pageViews"`
	Funnel           []funnelStep `json:"funnel"`
	Completed        int          `json:"completed"`
	StartedFromPage  int          `json:"startedFromPage"`
	DoneFromPage     int          `json:"completedFromPage"`
	MedianDurationS  *int         `json:"medianDurationS"`
	Install          []installRow `json:"install"`
	BookingsCreated  int          `json:"bookingsCreated"`
	BookingsCanceled int          `json:"bookingsCancelled"`

	Onboarding struct {
		Signups      int `json:"signups"`
		Published    int `json:"published"`
		Shared       int `json:"shared"`
		FirstBooking int `json:"firstBooking"`
	} `json:"onboarding"`
	Subscriptions map[string]int `json:"subscriptions"`
}

var funnelLabels = map[int]string{1: "Início", 2: "Serviço", 3: "Profissional", 4: "Data e hora", 5: "Dados do cliente"}

// AnalyticsHandler resume as métricas de produto dos últimos 7, 30 ou 90 dias. Só números agregados:
// a tabela de eventos não tem dados pessoais.
func (h *Handler) AnalyticsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		days := 30
		if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && (d == 7 || d == 30 || d == 90) {
			days = d
		}
		since := time.Now().AddDate(0, 0, -days)
		ctx := r.Context()
		// Filtro opcional por barbearia (só afeta os eventos e as marcações; o onboarding e as subscrições são globais).
		var tenantFilter *uuid.UUID
		if raw := r.URL.Query().Get("tenant"); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "barbearia inválida")
				return
			}
			tenantFilter = &id
		}
		out := analyticsSummary{Days: days, Since: since, Funnel: []funnelStep{}, Install: []installRow{}, Subscriptions: map[string]int{}}

		fail := func(err error) bool {
			if err != nil {
				writeError(w, http.StatusInternalServerError, "erro ao carregar as métricas")
				return true
			}
			return false
		}

		if fail(h.pool.QueryRow(ctx, `SELECT count(*) FROM analytics_events WHERE name = 'page_view' AND occurred_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2)`, since, tenantFilter).Scan(&out.PageViews)) {
			return
		}
		perStep := map[int]int{}
		rows, err := h.pool.Query(ctx, `SELECT step, count(DISTINCT flow_id) FROM analytics_events WHERE name = 'booking_step' AND occurred_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2) GROUP BY step`, since, tenantFilter)
		if fail(err) {
			return
		}
		for rows.Next() {
			var step, n int
			if fail(rows.Scan(&step, &n)) {
				rows.Close()
				return
			}
			perStep[step] = n
		}
		rows.Close()
		for s := 1; s <= 5; s++ {
			out.Funnel = append(out.Funnel, funnelStep{Step: s, Label: funnelLabels[s], Flows: perStep[s]})
		}
		if fail(h.pool.QueryRow(ctx, `SELECT count(DISTINCT flow_id) FROM analytics_events WHERE name = 'booking_done' AND occurred_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2)`, since, tenantFilter).Scan(&out.Completed)) {
			return
		}
		var median int
		if fail(h.pool.QueryRow(ctx, `SELECT COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY duration_s), -1)::int
			FROM analytics_events WHERE name = 'booking_done' AND occurred_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2)`, since, tenantFilter).Scan(&median)) {
			return
		}
		if median >= 0 {
			out.MedianDurationS = &median
		}
		out.Funnel = append(out.Funnel, funnelStep{Step: 6, Label: "Marcação concluída", Flows: out.Completed})
		if fail(h.pool.QueryRow(ctx, `
			SELECT count(DISTINCT flow_id) FILTER (WHERE name = 'booking_step' AND step = 1 AND source = 'page'),
			       count(DISTINCT flow_id) FILTER (WHERE name = 'booking_done' AND source = 'page')
			FROM analytics_events WHERE occurred_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2)`, since, tenantFilter).Scan(&out.StartedFromPage, &out.DoneFromPage)) {
			return
		}

		rows, err = h.pool.Query(ctx, `
			SELECT app,
			       count(*) FILTER (WHERE name = 'install_shown'),
			       count(*) FILTER (WHERE name = 'install_accepted'),
			       count(*) FILTER (WHERE name = 'install_dismissed'),
			       count(*) FILTER (WHERE name = 'pwa_installed'),
			       count(*) FILTER (WHERE name = 'push_enabled')
			FROM analytics_events
			WHERE occurred_at >= $1 AND app IN ('customer', 'business') AND ($2::uuid IS NULL OR tenant_id = $2)
			GROUP BY app ORDER BY app`, since, tenantFilter)
		if fail(err) {
			return
		}
		for rows.Next() {
			var ir installRow
			if fail(rows.Scan(&ir.App, &ir.Shown, &ir.Accepted, &ir.Dismissed, &ir.Installed, &ir.Push)) {
				rows.Close()
				return
			}
			out.Install = append(out.Install, ir)
		}
		rows.Close()

		// Números reais da base de dados (não dependem de consentimento nem do navegador).
		if fail(h.pool.QueryRow(ctx, `
			SELECT count(*), count(*) FILTER (WHERE status = 'cancelled')
			FROM bookings WHERE created_at >= $1 AND ($2::uuid IS NULL OR tenant_id = $2)`, since, tenantFilter).Scan(&out.BookingsCreated, &out.BookingsCanceled)) {
			return
		}
		if fail(h.pool.QueryRow(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE published_at IS NOT NULL),
			       count(*) FILTER (WHERE shared_at IS NOT NULL),
			       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM bookings b WHERE b.tenant_id = o.tenant_id))
			FROM tenant_onboarding o WHERE o.terms_accepted_at IS NOT NULL AND o.terms_accepted_at >= $1`, since).Scan(
			&out.Onboarding.Signups, &out.Onboarding.Published, &out.Onboarding.Shared, &out.Onboarding.FirstBooking)) {
			return
		}
		rows, err = h.pool.Query(ctx, `
			SELECT CASE WHEN plan_key = 'legacy' THEN 'interno' ELSE status END, count(*)
			FROM tenant_subscriptions GROUP BY 1`)
		if fail(err) {
			return
		}
		for rows.Next() {
			var k string
			var n int
			if fail(rows.Scan(&k, &n)) {
				rows.Close()
				return
			}
			out.Subscriptions[k] = n
		}
		rows.Close()

		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, out)
	}
}
