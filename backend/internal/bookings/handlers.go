package bookings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/tenants"
)

type Handler struct {
	svc         *Service
	availRepo   *availability.Repository
	broadcaster interface{ Broadcast(uuid.UUID, string) }
	// Limites do POST público de marcações. A confirmação é enviada por e-mail para o endereço
	// indicado, por isso sem limites este endpoint serviria para spam e para encher agendas.
	ipLimit    *attemptLimiter
	phoneLimit *attemptLimiter
	emailLimit *attemptLimiter
}

func NewHandler(svc *Service, availRepo *availability.Repository, broadcaster interface{ Broadcast(uuid.UUID, string) }) *Handler {
	return &Handler{
		svc: svc, availRepo: availRepo, broadcaster: broadcaster,
		ipLimit:    newAttemptLimiter(15, 15*time.Minute),
		phoneLimit: newAttemptLimiter(5, time.Hour),
		emailLimit: newAttemptLimiter(5, time.Hour),
	}
}

const (
	maxBookingBody     = 8 * 1024
	maxServicesPerBook = 10
	maxBookAheadDays   = 180
	maxNameRunes       = 120
	maxEmailLen        = 254
)

var bookingPhonePattern = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)

func requestIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ValidateCustomerContact valida e normaliza (apara) os dados de contacto de um cliente. Devolve a mensagem de
// erro, ou "" se estiver tudo bem. É partilhada com os pedidos de horário.
func ValidateCustomerContact(name, phone, email *string) string {
	*name = strings.TrimSpace(*name)
	*phone = strings.TrimSpace(*phone)
	*email = strings.TrimSpace(*email)
	if n := utf8.RuneCountInString(*name); n < 2 || n > maxNameRunes {
		return "nome inválido"
	}
	for _, r := range *name {
		if r < 0x20 || r == 0x7f {
			return "nome inválido"
		}
	}
	if !bookingPhonePattern.MatchString(*phone) {
		return "telemóvel inválido; use o formato internacional, por exemplo +351912345678"
	}
	if *email != "" {
		addr, err := mail.ParseAddress(*email)
		if err != nil || addr.Address != *email || len(*email) > maxEmailLen {
			return "e-mail inválido"
		}
	}
	return ""
}

// validateBookingInput normaliza e valida os dados do cliente. Devolve uma mensagem de erro em português.
func validateBookingInput(in *CreateInput, now time.Time) string {
	if msg := ValidateCustomerContact(&in.CustomerName, &in.CustomerPhone, &in.CustomerEmail); msg != "" {
		return msg
	}
	if len(in.ServiceIDs) == 0 || len(in.ServiceIDs) > maxServicesPerBook {
		return "serviços inválidos"
	}
	if in.StartsAt.Before(now.Add(-time.Minute)) || in.StartsAt.After(now.AddDate(0, 0, maxBookAheadDays)) {
		return "data da marcação inválida"
	}
	return ""
}

func (h *Handler) broadcastBooking(tenantID, bookingID uuid.UUID, eventType string) {
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(tenantID, fmt.Sprintf(`{"type":"%s","bookingId":"%s"}`, eventType, bookingID))
	}
}

func (h *Handler) GetPublicAvailability() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}

		dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
		servicesRaw := strings.TrimSpace(r.URL.Query().Get("serviceIds"))
		if dateStr == "" || servicesRaw == "" {
			http.Error(w, `{"error":"parâmetros date e serviceIds são obrigatórios"}`, http.StatusBadRequest)
			return
		}

		var serviceIDs []uuid.UUID
		for _, part := range strings.Split(servicesRaw, ",") {
			id, err := uuid.Parse(strings.TrimSpace(part))
			if err != nil {
				http.Error(w, `{"error":"serviceId inválido"}`, http.StatusBadRequest)
				return
			}
			serviceIDs = append(serviceIDs, id)
		}

		var profID *uuid.UUID
		if pRaw := strings.TrimSpace(r.URL.Query().Get("professionalId")); pRaw != "" {
			id, err := uuid.Parse(pRaw)
			if err != nil {
				http.Error(w, `{"error":"professionalId inválido"}`, http.StatusBadRequest)
				return
			}
			profID = &id
		}

		slots, err := h.availRepo.GetDayAvailability(r.Context(), t.ID, t.Timezone, dateStr, serviceIDs, profID)
		if err != nil {
			http.Error(w, `{"error":"erro ao calcular disponibilidade"}`, http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"slots": slots})
	}
}

func (h *Handler) CreatePublicBooking() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}

		if !h.ipLimit.allow(requestIP(r)) {
			w.Header().Set("Retry-After", "900")
			http.Error(w, `{"error":"demasiados pedidos; tente novamente dentro de alguns minutos"}`, http.StatusTooManyRequests)
			return
		}
		var in CreateInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBookingBody)).Decode(&in); err != nil {
			http.Error(w, `{"error":"payload inválido"}`, http.StatusBadRequest)
			return
		}
		if msg := validateBookingInput(&in, time.Now()); msg != "" {
			http.Error(w, fmt.Sprintf(`{"error":%q}`, msg), http.StatusBadRequest)
			return
		}
		if !h.phoneLimit.allow(t.ID.String()+"|"+in.CustomerPhone) ||
			(in.CustomerEmail != "" && !h.emailLimit.allow(strings.ToLower(in.CustomerEmail))) {
			w.Header().Set("Retry-After", "3600")
			http.Error(w, `{"error":"demasiadas marcações com estes dados; tente novamente mais tarde"}`, http.StatusTooManyRequests)
			return
		}

		res, err := h.svc.CreateBooking(r.Context(), t, in)
		if err != nil {
			switch {
			case errors.Is(err, ErrSlotConflict):
				http.Error(w, `{"error":"o horário selecionado já não se encontra disponível"}`, http.StatusConflict)
			case errors.Is(err, ErrInvalidServices):
				http.Error(w, `{"error":"serviços inválidos"}`, http.StatusBadRequest)
			default:
				http.Error(w, `{"error":"erro ao criar marcação"}`, http.StatusInternalServerError)
			}
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(res)
		h.broadcastBooking(t.ID, res.ID, "booking_created")
	}
}

func (h *Handler) CancelPublicBooking() http.HandlerFunc {
	type cancelReq struct {
		Token  string `json:"token"`
		Reason string `json:"reason"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		refCode := chi.URLParam(r, "reference")
		var req cancelReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Token) == "" {
			http.Error(w, `{"error":"token de acesso obrigatório"}`, http.StatusBadRequest)
			return
		}

		err := h.svc.CancelByToken(r.Context(), t.ID, refCode, req.Token, req.Reason)
		if err != nil {
			switch {
			case errors.Is(err, ErrBookingNotFound):
				http.Error(w, `{"error":"marcação não encontrada ou token inválido"}`, http.StatusNotFound)
			case errors.Is(err, ErrInvalidTransition):
				http.Error(w, `{"error":"esta marcação já não pode ser cancelada"}`, http.StatusConflict)
			case errors.Is(err, ErrCancellationCutoff):
				http.Error(w, `{"error":"o prazo de cancelamento desta marcação já terminou"}`, http.StatusConflict)
			default:
				http.Error(w, `{"error":"erro ao cancelar marcação"}`, http.StatusInternalServerError)
			}
			return
		}

		if h.broadcaster != nil {
			if details, err := h.svc.GetByToken(r.Context(), t.ID, refCode, req.Token); err == nil {
				h.broadcastBooking(t.ID, details.ID, "booking_cancelled")
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) GetPublicBooking() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		refCode := chi.URLParam(r, "reference")
		rawToken := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if rawToken == "" {
			rawToken = strings.TrimSpace(r.URL.Query().Get("token"))
		}
		if rawToken == "" {
			http.Error(w, `{"error":"token de acesso obrigatório"}`, http.StatusBadRequest)
			return
		}
		details, err := h.svc.GetByToken(r.Context(), t.ID, refCode, rawToken)
		if err != nil {
			if errors.Is(err, ErrBookingNotFound) {
				http.Error(w, `{"error":"marcação não encontrada ou token inválido"}`, http.StatusNotFound)
				return
			}
			http.Error(w, `{"error":"erro ao consultar marcação"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(details)
	}
}

func rescheduleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrBookingNotFound):
		http.Error(w, `{"error":"marcação não encontrada ou token inválido"}`, http.StatusNotFound)
	case errors.Is(err, ErrInvalidTransition):
		http.Error(w, `{"error":"esta marcação já não pode ser reagendada"}`, http.StatusConflict)
	case errors.Is(err, ErrCancellationCutoff):
		http.Error(w, `{"error":"o prazo para reagendar esta marcação já terminou"}`, http.StatusConflict)
	case errors.Is(err, ErrSlotConflict):
		http.Error(w, `{"error":"o horário selecionado já não se encontra disponível"}`, http.StatusConflict)
	case errors.Is(err, ErrInvalidServices):
		http.Error(w, `{"error":"os serviços desta marcação já não estão disponíveis; contacte a barbearia"}`, http.StatusConflict)
	default:
		http.Error(w, `{"error":"erro ao reagendar marcação"}`, http.StatusInternalServerError)
	}
}

func (h *Handler) GetRescheduleAvailability() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		date := strings.TrimSpace(r.URL.Query().Get("date"))
		if token == "" || date == "" {
			http.Error(w, `{"error":"token e data obrigatórios"}`, http.StatusBadRequest)
			return
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			http.Error(w, `{"error":"data inválida"}`, http.StatusBadRequest)
			return
		}
		var professionalID *uuid.UUID
		if raw := strings.TrimSpace(r.URL.Query().Get("professionalId")); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				http.Error(w, `{"error":"profissional inválido"}`, http.StatusBadRequest)
				return
			}
			professionalID = &id
		}
		slots, err := h.svc.GetRescheduleAvailability(r.Context(), t, chi.URLParam(r, "reference"), token, date, professionalID)
		if err != nil {
			rescheduleError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"slots": slots})
	}
}

func (h *Handler) ReschedulePublicBooking() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		var in RescheduleInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || strings.TrimSpace(in.Token) == "" || in.StartsAt.IsZero() || in.ExpectedVersion < 1 {
			http.Error(w, `{"error":"dados de reagendamento inválidos"}`, http.StatusBadRequest)
			return
		}
		res, err := h.svc.RescheduleByToken(r.Context(), t, chi.URLParam(r, "reference"), in)
		if err != nil {
			rescheduleError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
		h.broadcastBooking(t.ID, res.ID, "booking_rescheduled")
	}
}
