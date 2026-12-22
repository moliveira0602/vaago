package business

import (
	"net/http"
	"time"

	"github.com/google/uuid"
)

// PendingBookingsHandler lista as marcações à espera de confirmação, de todos os dias (só as futuras: as que já
// passaram já não podem ser aceites). É o que alimenta o contador e o alerta da app de gestão, que não dependem
// de a agenda estar aberta no dia certo nem de o push estar ativo.
func (h *Handler) PendingBookingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem acesso ao estabelecimento"})
			return
		}
		rows, err := h.pool.Query(r.Context(), `
			SELECT b.id, b.reference_code, b.starts_at, b.ends_at, b.total_duration_minutes, b.total_price_cents, b.created_at,
			       c.full_name, CASE WHEN c.erased_at IS NULL THEN c.phone_e164 ELSE '' END, p.id, p.name,
			       COALESCE(array_agg(bs.service_name_snapshot) FILTER (WHERE bs.id IS NOT NULL), '{}'),
			       count(*) OVER ()
			FROM bookings b
			JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
			JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			LEFT JOIN booking_services bs ON bs.tenant_id = b.tenant_id AND bs.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.status = 'pending' AND b.starts_at > now()
			  AND ($2::uuid IS NULL OR b.professional_id = $2)
			GROUP BY b.id, c.id, p.id
			ORDER BY b.starts_at ASC
			LIMIT 50`, scope.tenantID, scope.professionalID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao carregar as marcações pendentes"})
			return
		}
		defer rows.Close()

		type item struct {
			ID               uuid.UUID `json:"id"`
			ReferenceCode    string    `json:"referenceCode"`
			StartsAt         time.Time `json:"startsAt"`
			EndsAt           time.Time `json:"endsAt"`
			DurationMinutes  int       `json:"durationMinutes"`
			PriceCents       int       `json:"priceCents"`
			CreatedAt        time.Time `json:"createdAt"`
			CustomerName     string    `json:"customerName"`
			CustomerPhone    string    `json:"customerPhone"`
			ProfessionalID   uuid.UUID `json:"professionalId"`
			ProfessionalName string    `json:"professionalName"`
			Services         []string  `json:"services"`
		}
		items := []item{}
		total := 0
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.ID, &it.ReferenceCode, &it.StartsAt, &it.EndsAt, &it.DurationMinutes, &it.PriceCents, &it.CreatedAt,
				&it.CustomerName, &it.CustomerPhone, &it.ProfessionalID, &it.ProfessionalName, &it.Services, &total); err != nil {
				writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao ler as marcações pendentes"})
				return
			}
			if scope.role == "barber" {
				it.PriceCents = 0
			}
			items = append(items, it)
		}
		w.Header().Set("Cache-Control", "no-store")
		writeBrandingJSON(w, http.StatusOK, map[string]any{"count": total, "bookings": items})
	}
}
