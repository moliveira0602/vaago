package business

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/inbox"
)

// WithInbox liga as mensagens e pedidos de horário.
func (h *Handler) WithInbox(s *inbox.Service) *Handler {
	h.inbox = s
	return h
}

func (h *Handler) inboxScope(w http.ResponseWriter, r *http.Request) (inbox.StaffScope, bool) {
	scope, ok := resolveAuthorizedTenant(r)
	if !ok || h.inbox == nil {
		writeBrandingJSON(w, http.StatusForbidden, map[string]string{"error": "sem acesso ao estabelecimento"})
		return inbox.StaffScope{}, false
	}
	u, _ := auth.UserFromContext(r.Context())
	return inbox.StaffScope{TenantID: scope.tenantID, UserID: u.ID, Role: scope.role, ProfessionalID: scope.professionalID}, true
}

func inboxError(w http.ResponseWriter, err error) { inbox.WriteError(w, err) }

func convID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "conversa inválida"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) InboxListHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		items, err := h.inbox.StaffList(r.Context(), sc)
		if err != nil {
			inboxError(w, err)
			return
		}
		sum, err := h.inbox.StaffSummary(r.Context(), sc)
		if err != nil {
			inboxError(w, err)
			return
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"conversations": items, "summary": sum})
	}
}

func (h *Handler) InboxSummaryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		sum, err := h.inbox.StaffSummary(r.Context(), sc)
		if err != nil {
			inboxError(w, err)
			return
		}
		writeBrandingJSON(w, http.StatusOK, sum)
	}
}

func (h *Handler) InboxThreadHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		t, err := h.inbox.StaffThread(r.Context(), sc, id)
		if err != nil {
			inboxError(w, err)
			return
		}
		writeBrandingJSON(w, http.StatusOK, t)
	}
}

func (h *Handler) InboxReadHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		if err := h.inbox.StaffRead(r.Context(), sc, id); err != nil {
			inboxError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) InboxSendHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		var in struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		if err := h.inbox.StaffSend(r.Context(), sc, id, in.Body); err != nil {
			inboxError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) InboxSlotsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		slots, err := h.inbox.StaffSlots(r.Context(), sc, id, r.URL.Query().Get("date"))
		if err != nil {
			inboxError(w, err)
			return
		}
		writeBrandingJSON(w, http.StatusOK, map[string]any{"slots": slots})
	}
}

func (h *Handler) InboxProposeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		var in struct {
			Slots []struct {
				ProfessionalID uuid.UUID `json:"professionalId"`
				StartsAt       time.Time `json:"startsAt"`
			} `json:"slots"`
			Note string `json:"note"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		slots := make([]inbox.SlotInput, 0, len(in.Slots))
		for _, s := range in.Slots {
			slots = append(slots, inbox.SlotInput{ProfessionalID: s.ProfessionalID, StartsAt: s.StartsAt})
		}
		if err := h.inbox.StaffPropose(r.Context(), sc, id, slots, in.Note); err != nil {
			inboxError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) InboxDeclineHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		var in struct {
			Reason string `json:"reason"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in)
		if err := h.inbox.StaffDecline(r.Context(), sc, id, in.Reason); err != nil {
			inboxError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) InboxBlockHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sc, ok := h.inboxScope(w, r)
		if !ok {
			return
		}
		id, ok := convID(w, r)
		if !ok {
			return
		}
		var in struct {
			Blocked bool `json:"blocked"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
			writeBrandingJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
			return
		}
		if err := h.inbox.StaffSetBlocked(r.Context(), sc, id, in.Blocked); err != nil {
			inboxError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
