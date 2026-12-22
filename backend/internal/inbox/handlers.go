package inbox

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/tenants"
)

// Handler expõe os endpoints públicos (cliente, sem conta: acesso por referência e token).
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

const maxBodyBytes = 16 * 1024

func requestIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError traduz os erros do serviço em respostas HTTP com mensagem em português.
func WriteError(w http.ResponseWriter, err error) {
	var inv *InvalidError
	switch {
	case errors.As(err, &inv):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": inv.Msg})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "conversa não encontrada ou acesso inválido"})
	case errors.Is(err, ErrNotAllowed):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrDisabled), errors.Is(err, ErrBlocked):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrTooMany):
		w.Header().Set("Retry-After", "900")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrClosed), errors.Is(err, ErrProposalGone), errors.Is(err, ErrSlotUnavailable):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "erro ao processar o pedido"})
	}
}

func tokenFrom(r *http.Request, bodyToken string) string {
	if t := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); t != "" {
		return t
	}
	if t := strings.TrimSpace(bodyToken); t != "" {
		return t
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func (h *Handler) tenant(w http.ResponseWriter, r *http.Request) (*tenants.Tenant, bool) {
	t, ok := tenants.FromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "estabelecimento não resolvido"})
	}
	return t, ok
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pedido inválido"})
		return false
	}
	return true
}

// CreateRequestHandler: POST /public/requests
func (h *Handler) CreateRequestHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		var in RequestInput
		if !decode(w, r, &in) {
			return
		}
		res, err := h.svc.CreateRequest(r.Context(), t, requestIP(r), in)
		if err != nil {
			WriteError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	}
}

// ThreadHandler: GET /public/conversations/{reference}
func (h *Handler) ThreadHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		th, err := h.svc.Thread(r.Context(), t.ID, chi.URLParam(r, "reference"), tokenFrom(r, ""))
		if err != nil {
			WriteError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, th)
	}
}

type sendBody struct {
	Token  string `json:"token"`
	Body   string `json:"body"`
	Action string `json:"action"`
}

func (h *Handler) SendHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		var in sendBody
		if !decode(w, r, &in) {
			return
		}
		if err := h.svc.CustomerSend(r.Context(), t.ID, requestIP(r), chi.URLParam(r, "reference"), tokenFrom(r, in.Token), in.Body); err != nil {
			WriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) QuickHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		var in sendBody
		if !decode(w, r, &in) {
			return
		}
		if err := h.svc.CustomerQuick(r.Context(), t.ID, requestIP(r), chi.URLParam(r, "reference"), tokenFrom(r, in.Token), in.Action); err != nil {
			WriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) ReadHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		var in sendBody
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&in)
		if err := h.svc.CustomerRead(r.Context(), t.ID, chi.URLParam(r, "reference"), tokenFrom(r, in.Token)); err != nil {
			WriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) AcceptHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := h.tenant(w, r)
		if !ok {
			return
		}
		var in sendBody
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&in)
		pid, err := uuid.Parse(chi.URLParam(r, "proposalId"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "proposta inválida"})
			return
		}
		res, err := h.svc.AcceptProposal(r.Context(), t, requestIP(r), chi.URLParam(r, "reference"), tokenFrom(r, in.Token), pid)
		if err != nil {
			WriteError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, res)
	}
}
