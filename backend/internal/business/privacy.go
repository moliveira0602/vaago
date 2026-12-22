package business

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vaggo/backend/internal/auth"
)

// Direitos RGPD sobre os dados de um cliente: exportar (acesso/portabilidade) e eliminar.
// Só dono e gerente. A eliminação anonimiza: as marcações ficam (registo comercial e
// contabilístico), mas sem nome, telefone, e-mail, notas, dispositivos nem texto livre.

type exportBooking struct {
	ReferenceCode      string     `json:"referenceCode"`
	Status             string     `json:"status"`
	StartsAt           time.Time  `json:"startsAt"`
	EndsAt             time.Time  `json:"endsAt"`
	Professional       string     `json:"professional"`
	Services           []string   `json:"services"`
	TotalPriceCents    int        `json:"totalPriceCents"`
	PaidCents          int        `json:"paidCents"`
	Source             string     `json:"source"`
	CancellationReason *string    `json:"cancellationReason,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	Review             *exportRev `json:"review,omitempty"`
}

type exportMessage struct {
	Conversation string    `json:"conversation"` // referência do pedido ou da marcação
	From         string    `json:"from"`         // customer | staff | system
	Kind         string    `json:"kind"`
	Body         string    `json:"body"`
	SentAt       time.Time `json:"sentAt"`
}

type exportRev struct {
	Rating    int       `json:"rating"`
	Comment   *string   `json:"comment,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

func customerIDParam(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	return id, err == nil
}

// ExportCustomerHandler devolve todos os dados pessoais guardados sobre o cliente, em JSON.
func (h *Handler) ExportCustomerHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para exportar dados de clientes"})
			return
		}
		customerID, ok := customerIDParam(r)
		if !ok {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "id inválido"})
			return
		}

		var (
			fullName, phone       string
			email, notes          *string
			marketing             bool
			marketingAt, erasedAt *time.Time
			createdAt, updatedAt  time.Time
		)
		err := h.pool.QueryRow(r.Context(), `
			SELECT full_name, phone_e164, email, notes, marketing_opt_in, marketing_opt_in_at, erased_at, created_at, updated_at
			FROM customers WHERE tenant_id = $1 AND id = $2
		`, scope.tenantID, customerID).Scan(&fullName, &phone, &email, &notes, &marketing, &marketingAt, &erasedAt, &createdAt, &updatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			writeBrandingJSON(w, http.StatusNotFound, map[string]string{"error": "cliente não encontrado"})
			return
		}
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao exportar os dados"})
			return
		}
		if erasedAt != nil {
			writeBrandingJSON(w, http.StatusGone, map[string]string{"error": "os dados deste cliente já foram eliminados"})
			return
		}

		rows, err := h.pool.Query(r.Context(), `
			SELECT b.reference_code, b.status::text, b.starts_at, b.ends_at, p.name,
			       COALESCE(array_agg(bs.service_name_snapshot) FILTER (WHERE bs.id IS NOT NULL), '{}'),
			       b.total_price_cents, b.paid_cents, b.source, b.cancellation_reason, b.created_at,
			       rv.rating, rv.comment, rv.created_at
			FROM bookings b
			JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			LEFT JOIN booking_services bs ON bs.tenant_id = b.tenant_id AND bs.booking_id = b.id
			LEFT JOIN reviews rv ON rv.tenant_id = b.tenant_id AND rv.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.customer_id = $2
			GROUP BY b.id, p.name, rv.rating, rv.comment, rv.created_at
			ORDER BY b.starts_at DESC
		`, scope.tenantID, customerID)
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao exportar os dados"})
			return
		}
		defer rows.Close()
		bookings := []exportBooking{}
		for rows.Next() {
			var b exportBooking
			var rating *int
			var comment *string
			var reviewAt *time.Time
			if err := rows.Scan(&b.ReferenceCode, &b.Status, &b.StartsAt, &b.EndsAt, &b.Professional, &b.Services,
				&b.TotalPriceCents, &b.PaidCents, &b.Source, &b.CancellationReason, &b.CreatedAt, &rating, &comment, &reviewAt); err != nil {
				writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao exportar os dados"})
				return
			}
			if rating != nil && reviewAt != nil {
				b.Review = &exportRev{Rating: *rating, Comment: comment, CreatedAt: *reviewAt}
			}
			bookings = append(bookings, b)
		}
		if rows.Err() != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao exportar os dados"})
			return
		}

		// Mensagens e pedidos de horário trocados com a barbearia.
		messages := []exportMessage{}
		if mrows, err := h.pool.Query(r.Context(), `
			SELECT COALESCE(c.reference_code, bk.reference_code, ''), m.sender, m.kind, m.body, m.created_at
			FROM messages m
			JOIN conversations c ON c.id = m.conversation_id AND c.tenant_id = m.tenant_id
			LEFT JOIN bookings bk ON bk.tenant_id = c.tenant_id AND bk.id = c.booking_id
			WHERE c.tenant_id = $1 AND c.customer_id = $2
			ORDER BY m.created_at, m.id`, scope.tenantID, customerID); err == nil {
			for mrows.Next() {
				var m exportMessage
				if err := mrows.Scan(&m.Conversation, &m.From, &m.Kind, &m.Body, &m.SentAt); err == nil {
					messages = append(messages, m)
				}
			}
			mrows.Close()
		}

		var devices, subscriptions int
		_ = h.pool.QueryRow(r.Context(), `
			SELECT COUNT(DISTINCT d.id), COUNT(ps.id) FILTER (WHERE ps.is_active)
			FROM devices d LEFT JOIN push_subscriptions ps ON ps.tenant_id = d.tenant_id AND ps.device_id = d.id
			WHERE d.tenant_id = $1 AND d.customer_id = $2
		`, scope.tenantID, customerID).Scan(&devices, &subscriptions)

		actor, _ := auth.UserFromContext(r.Context())
		_, _ = h.pool.Exec(r.Context(), `
			INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'customer.data_exported', 'customer', $3, '{}'::jsonb)
		`, scope.tenantID, actor.ID, customerID.String())

		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="vaago-cliente-%s.json"`, customerID.String()[:8]))
		writeBrandingJSON(w, http.StatusOK, map[string]any{
			"exportedAt": time.Now().UTC(),
			"customer": map[string]any{
				"id": customerID, "fullName": fullName, "phone": phone, "email": email, "notes": notes,
				"marketingConsent": marketing, "marketingConsentAt": marketingAt, "createdAt": createdAt, "updatedAt": updatedAt,
			},
			"bookings": bookings,
			"messages": messages,
			"notifications": map[string]any{
				"devices": devices, "activePushSubscriptions": subscriptions,
				"note": "Os endpoints e chaves de push não são exportados: são credenciais técnicas do dispositivo.",
			},
		})
	}
}

// EraseCustomerHandler elimina os dados pessoais do cliente (anonimização irreversível).
// Recusa quando há marcações futuras ou em curso: primeiro é preciso concluí-las ou cancelá-las.
func (h *Handler) EraseCustomerHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok || !canManageAccess(scope.role) {
			writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem permissão para eliminar dados de clientes"})
			return
		}
		customerID, ok := customerIDParam(r)
		if !ok {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "id inválido"})
			return
		}
		tx, err := h.pool.Begin(r.Context())
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao eliminar os dados"})
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()

		var phone string
		var erasedAt *time.Time
		err = tx.QueryRow(r.Context(),
			`SELECT phone_e164, erased_at FROM customers WHERE tenant_id = $1 AND id = $2 FOR UPDATE`,
			scope.tenantID, customerID).Scan(&phone, &erasedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			writeBrandingJSON(w, http.StatusNotFound, map[string]string{"error": "cliente não encontrado"})
			return
		}
		if err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao eliminar os dados"})
			return
		}
		if erasedAt != nil {
			writeBrandingJSON(w, http.StatusGone, map[string]string{"error": "os dados deste cliente já foram eliminados"})
			return
		}

		var open int
		if err := tx.QueryRow(r.Context(), `
			SELECT COUNT(*) FROM bookings
			WHERE tenant_id = $1 AND customer_id = $2
			  AND status IN ('pending', 'confirmed', 'checked_in', 'in_progress')
		`, scope.tenantID, customerID).Scan(&open); err != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao eliminar os dados"})
			return
		}
		if open > 0 {
			writeBrandingJSON(w, http.StatusConflict, map[string]string{"error": "Este cliente tem marcações por concluir. Conclui ou cancela-as antes de eliminar os dados."})
			return
		}

		steps := []struct {
			sql  string
			args []any
		}{
			// Dispositivos e subscrições push (apaga em cascata as subscrições e as tentativas de envio).
			{`DELETE FROM devices WHERE tenant_id = $1 AND customer_id = $2`, []any{scope.tenantID, customerID}},
			{`DELETE FROM notification_preferences WHERE tenant_id = $1 AND customer_id = $2`, []any{scope.tenantID, customerID}},
			{`DELETE FROM phone_recovery_codes WHERE tenant_id = $1 AND phone_e164 = $2`, []any{scope.tenantID, phone}},
			// Ligações de acesso às marcações deixam de funcionar.
			{`UPDATE booking_access_tokens SET revoked_at = COALESCE(revoked_at, now())
			  WHERE tenant_id = $1 AND booking_id IN (SELECT id FROM bookings WHERE tenant_id = $1 AND customer_id = $2)`, []any{scope.tenantID, customerID}},
			// Mensagens e pedidos de horário (apaga em cascata as mensagens, propostas, acessos e avisos).
			{`DELETE FROM conversations WHERE tenant_id = $1 AND customer_id = $2`, []any{scope.tenantID, customerID}},
			// Texto livre que o cliente pode ter escrito.
			{`UPDATE bookings SET cancellation_reason = NULL WHERE tenant_id = $1 AND customer_id = $2`, []any{scope.tenantID, customerID}},
			{`UPDATE booking_events SET payload = payload - 'reason'
			  WHERE tenant_id = $1 AND booking_id IN (SELECT id FROM bookings WHERE tenant_id = $1 AND customer_id = $2)`, []any{scope.tenantID, customerID}},
			{`UPDATE reviews SET comment = NULL WHERE tenant_id = $1 AND customer_id = $2`, []any{scope.tenantID, customerID}},
			// O telemóvel é único por barbearia: um valor derivado do id liberta o número original.
			{`UPDATE customers SET full_name = 'Cliente removido', phone_e164 = 'removido:' || id::text, email = NULL, notes = NULL,
			         marketing_opt_in = false, marketing_opt_in_at = NULL, erased_at = now(), updated_at = now()
			  WHERE tenant_id = $1 AND id = $2`, []any{scope.tenantID, customerID}},
		}
		for _, s := range steps {
			if _, err := tx.Exec(r.Context(), s.sql, s.args...); err != nil {
				writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao eliminar os dados"})
				return
			}
		}
		actor, _ := auth.UserFromContext(r.Context())
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO audit_logs (tenant_id, actor_user_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, 'customer.erased', 'customer', $3, '{}'::jsonb)
		`, scope.tenantID, actor.ID, customerID.String()); err != nil || tx.Commit(r.Context()) != nil {
			writeBrandingJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao eliminar os dados"})
			return
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"erased": true})
	}
}
