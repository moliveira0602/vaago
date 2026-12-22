package business

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/inbox"
	"github.com/vaggo/backend/internal/onboarding"
	"github.com/vaggo/backend/internal/publicpage"
	"github.com/vaggo/backend/internal/staffnotify"
)

type SSEBroker struct {
	mu        sync.RWMutex
	clients   map[uuid.UUID]map[chan string]struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func NewSSEBroker() *SSEBroker {
	return &SSEBroker{clients: make(map[uuid.UUID]map[chan string]struct{}), done: make(chan struct{})}
}

// Close termina todos os streams abertos. Chama-se ao começar o encerramento do servidor: sem isto,
// as ligações SSE (que nunca ficam inativas) seguram o processo até ao limite do Shutdown.
func (b *SSEBroker) Close() { b.closeOnce.Do(func() { close(b.done) }) }

func (b *SSEBroker) Subscribe(tenantID uuid.UUID) chan string {
	ch := make(chan string, 16)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.clients[tenantID] == nil {
		b.clients[tenantID] = make(map[chan string]struct{})
	}
	b.clients[tenantID][ch] = struct{}{}
	return ch
}

func (b *SSEBroker) Unsubscribe(tenantID uuid.UUID, ch chan string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if subs, ok := b.clients[tenantID]; ok {
		delete(subs, ch)
		close(ch)
	}
}

func (b *SSEBroker) Broadcast(tenantID uuid.UUID, event string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.clients[tenantID] {
		select {
		case ch <- event:
		default:
		}
	}
}

type Handler struct {
	pool        *pgxpool.Pool
	broker      *SSEBroker
	bookings    *bookings.Service // aceitação de marcações (envia email + push ao cliente)
	publicPages publicpage.Config // endereços públicos (página, marcação, QR)
	checker     *onboarding.Checker
	staff       *staffnotify.Enqueuer // avisos à equipa em alterações de horário
	pusher      staffnotify.Pusher    // push de teste e estado da configuração
	inbox       *inbox.Service        // mensagens e pedidos de horário
}

// WithStaffNotify liga as notificações à equipa (fila de avisos e envio de push).
func (h *Handler) WithStaffNotify(e *staffnotify.Enqueuer, p staffnotify.Pusher) *Handler {
	h.staff, h.pusher = e, p
	return h
}

// WithPublicPages define os endereços públicos usados na partilha da página da barbearia.
func (h *Handler) WithPublicPages(cfg publicpage.Config) *Handler {
	h.publicPages = cfg
	h.checker = onboarding.NewChecker(cfg.BaseDomain)
	return h
}

// WithBookings liga o serviço de marcações, necessário para aceitar marcações pendentes.
func (h *Handler) WithBookings(svc *bookings.Service) *Handler {
	h.bookings = svc
	return h
}

func NewHandler(pool *pgxpool.Pool, broker *SSEBroker) *Handler {
	return &Handler{pool: pool, broker: broker, checker: onboarding.NewChecker("localhost")}
}

type accessScope struct {
	tenantID       uuid.UUID
	role           string
	professionalID *uuid.UUID
}

func resolveAuthorizedTenant(r *http.Request) (accessScope, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok || len(u.Memberships) == 0 {
		return accessScope{}, false
	}
	makeScope := func(m auth.Membership) (accessScope, bool) {
		if m.Role == "barber" && m.ProfessionalID == nil {
			return accessScope{}, false
		}
		var professionalID *uuid.UUID
		if m.Role == "barber" {
			professionalID = m.ProfessionalID
		}
		return accessScope{tenantID: m.TenantID, role: m.Role, professionalID: professionalID}, true
	}
	requested := strings.TrimSpace(r.Header.Get("X-Tenant-ID"))
	if requested != "" {
		for _, m := range u.Memberships {
			if m.TenantID.String() == requested {
				return makeScope(m)
			}
		}
		return accessScope{}, false
	}
	return makeScope(u.Memberships[0])
}

func (h *Handler) DashboardHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}

		var timezone string
		_ = h.pool.QueryRow(r.Context(), `SELECT timezone FROM tenants WHERE id = $1`, scope.tenantID).Scan(&timezone)
		loc, err := time.LoadLocation(timezone)
		if err != nil {
			loc = time.UTC
		}
		now := time.Now().In(loc)
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).UTC()
		dayEnd := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc).UTC()

		var totalToday, completedToday, cancelledToday, expectedCents, recordedCents int
		err = h.pool.QueryRow(r.Context(), `
			SELECT
			  COUNT(*) FILTER (WHERE status NOT IN ('cancelled', 'no_show')),
			  COUNT(*) FILTER (WHERE status = 'completed'),
			  COUNT(*) FILTER (WHERE status = 'cancelled'),
			  COALESCE(SUM(total_price_cents) FILTER (WHERE status NOT IN ('cancelled', 'no_show')), 0),
			  COALESCE(SUM(paid_cents) FILTER (WHERE status = 'completed'), 0)
			FROM bookings
			WHERE tenant_id = $1 AND starts_at >= $2 AND starts_at < $3
		  AND ($4::uuid IS NULL OR professional_id = $4)
		`, scope.tenantID, dayStart, dayEnd, scope.professionalID).Scan(&totalToday, &completedToday, &cancelledToday, &expectedCents, &recordedCents)
		if err != nil {
			http.Error(w, `{"error":"erro ao calcular métricas"}`, http.StatusInternalServerError)
			return
		}

		type nextBooking struct {
			ID               uuid.UUID `json:"id"`
			ReferenceCode    string    `json:"referenceCode"`
			StartsAt         time.Time `json:"startsAt"`
			CustomerName     string    `json:"customerName"`
			ProfessionalName string    `json:"professionalName"`
			DurationMinutes  int       `json:"durationMinutes"`
		}
		var next *nextBooking
		var nb nextBooking
		err = h.pool.QueryRow(r.Context(), `
			SELECT b.id, b.reference_code, b.starts_at, c.full_name, p.name, b.total_duration_minutes
			FROM bookings b
			JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
			JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			WHERE b.tenant_id = $1 AND b.status IN ('confirmed', 'checked_in') AND b.starts_at >= $2 AND b.starts_at < $3
			  AND ($4::uuid IS NULL OR b.professional_id = $4)
			ORDER BY b.starts_at ASC
			LIMIT 1
		`, scope.tenantID, now.UTC(), dayEnd, scope.professionalID).Scan(&nb.ID, &nb.ReferenceCode, &nb.StartsAt, &nb.CustomerName, &nb.ProfessionalName, &nb.DurationMinutes)
		if err == nil {
			next = &nb
		}
		if scope.role == "barber" {
			expectedCents = 0
			recordedCents = 0
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"timezone":             timezone,
			"totalToday":           totalToday,
			"completedToday":       completedToday,
			"cancelledToday":       cancelledToday,
			"expectedRevenueCents": expectedCents,
			"recordedRevenueCents": recordedCents,
			"nextBooking":          next,
		})
	}
}

func (h *Handler) AgendaHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}

		var timezone string
		_ = h.pool.QueryRow(r.Context(), `SELECT timezone FROM tenants WHERE id = $1`, scope.tenantID).Scan(&timezone)
		loc, err := time.LoadLocation(timezone)
		if err != nil {
			loc = time.UTC
		}

		dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
		if dateStr == "" {
			dateStr = time.Now().In(loc).Format("2006-01-02")
		}
		target, err := time.ParseInLocation("2006-01-02", dateStr, loc)
		if err != nil {
			http.Error(w, `{"error":"data inválida"}`, http.StatusBadRequest)
			return
		}
		dayStart := target.UTC()
		dayEnd := target.AddDate(0, 0, 1).UTC()

		// Vistas semana e mês: intervalo from..to (inclusivo), no máximo 42 dias.
		fromStr, toStr := strings.TrimSpace(r.URL.Query().Get("from")), strings.TrimSpace(r.URL.Query().Get("to"))
		if fromStr != "" || toStr != "" {
			from, errFrom := time.ParseInLocation("2006-01-02", fromStr, loc)
			to, errTo := time.ParseInLocation("2006-01-02", toStr, loc)
			if errFrom != nil || errTo != nil || to.Before(from) {
				http.Error(w, `{"error":"intervalo inválido"}`, http.StatusBadRequest)
				return
			}
			// Por datas, não por duração: a mudança de hora faz um dia ter 23 ou 25 horas.
			if to.After(from.AddDate(0, 0, 41)) {
				http.Error(w, `{"error":"o intervalo máximo é de 42 dias"}`, http.StatusBadRequest)
				return
			}
			dayStart = from.UTC()
			dayEnd = to.AddDate(0, 0, 1).UTC()
			dateStr = fromStr
		}

		rows, err := h.pool.Query(r.Context(), `
			SELECT b.id, b.reference_code, b.status::text, b.starts_at, b.ends_at,
			       b.total_duration_minutes, b.total_price_cents,
			       c.full_name, CASE WHEN c.erased_at IS NULL THEN c.phone_e164 ELSE '' END, p.id, p.name,
			       COALESCE(array_agg(bs.service_name_snapshot) FILTER (WHERE bs.id IS NOT NULL), '{}')
			FROM bookings b
			JOIN customers c ON c.tenant_id = b.tenant_id AND c.id = b.customer_id
			JOIN professionals p ON p.tenant_id = b.tenant_id AND p.id = b.professional_id
			LEFT JOIN booking_services bs ON bs.tenant_id = b.tenant_id AND bs.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.starts_at >= $2 AND b.starts_at < $3
			  AND ($4::uuid IS NULL OR b.professional_id = $4)
			GROUP BY b.id, c.id, p.id
			ORDER BY b.starts_at ASC
		`, scope.tenantID, dayStart, dayEnd, scope.professionalID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar agenda"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		type agendaItem struct {
			ID               uuid.UUID `json:"id"`
			ReferenceCode    string    `json:"referenceCode"`
			Status           string    `json:"status"`
			StartsAt         time.Time `json:"startsAt"`
			EndsAt           time.Time `json:"endsAt"`
			DurationMinutes  int       `json:"durationMinutes"`
			PriceCents       int       `json:"priceCents"`
			CustomerName     string    `json:"customerName"`
			CustomerPhone    string    `json:"customerPhone"`
			ProfessionalID   uuid.UUID `json:"professionalId"`
			ProfessionalName string    `json:"professionalName"`
			Services         []string  `json:"services"`
		}

		items := []agendaItem{}
		for rows.Next() {
			var it agendaItem
			if err := rows.Scan(
				&it.ID, &it.ReferenceCode, &it.Status, &it.StartsAt, &it.EndsAt,
				&it.DurationMinutes, &it.PriceCents,
				&it.CustomerName, &it.CustomerPhone, &it.ProfessionalID, &it.ProfessionalName, &it.Services,
			); err != nil {
				http.Error(w, `{"error":"erro ao ler agenda"}`, http.StatusInternalServerError)
				return
			}
			if scope.role == "barber" {
				it.PriceCents = 0
			}
			items = append(items, it)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"bookings": items, "date": dateStr})
	}
}

func (h *Handler) UpdateBookingStatusHandler() http.HandlerFunc {
	type statusReq struct {
		Status string `json:"status"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}
		bookingID, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			http.Error(w, `{"error":"id inválido"}`, http.StatusBadRequest)
			return
		}
		var req statusReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"payload inválido"}`, http.StatusBadRequest)
			return
		}
		if scope.role == "barber" && req.Status != "checked_in" && req.Status != "in_progress" && req.Status != "completed" && req.Status != "no_show" {
			http.Error(w, `{"error":"ação não permitida ao barbeiro"}`, http.StatusForbidden)
			return
		}

		var currentStatus string
		var priceCents int
		err = h.pool.QueryRow(r.Context(), `
			SELECT status::text, total_price_cents FROM bookings
			WHERE tenant_id = $1 AND id = $2 AND ($3::uuid IS NULL OR professional_id = $3)
		`, scope.tenantID, bookingID, scope.professionalID).Scan(&currentStatus, &priceCents)
		if err != nil {
			http.Error(w, `{"error":"marcação não encontrada"}`, http.StatusNotFound)
			return
		}
		if !bookings.CanTransition(currentStatus, req.Status) {
			http.Error(w, `{"error":"transição de estado não permitida"}`, http.StatusConflict)
			return
		}

		// Aceitar uma marcação pendente: confirma e notifica o cliente por email e push.
		if currentStatus == "pending" && req.Status == "confirmed" && h.bookings != nil {
			var actor *uuid.UUID
			if u, ok := auth.UserFromContext(r.Context()); ok {
				actor = &u.ID
			}
			switch err := h.bookings.Accept(r.Context(), scope.tenantID, bookingID, scope.professionalID, actor); {
			case err == nil:
				h.broker.Broadcast(scope.tenantID, fmt.Sprintf(`{"type":"booking_updated","bookingId":"%s","status":"confirmed"}`, bookingID))
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, bookings.ErrBookingNotFound):
				http.Error(w, `{"error":"marcação não encontrada"}`, http.StatusNotFound)
			case errors.Is(err, bookings.ErrInvalidTransition):
				http.Error(w, `{"error":"estado da marcação alterado por outro utilizador"}`, http.StatusConflict)
			case errors.Is(err, bookings.ErrBookingInPast):
				http.Error(w, `{"error":"a marcação já passou e não pode ser aceite"}`, http.StatusConflict)
			default:
				http.Error(w, `{"error":"erro ao aceitar marcação"}`, http.StatusInternalServerError)
			}
			return
		}

		// Cancelar ou recusar: avisa o cliente por e-mail e push (CancelByStaff enfileira o aviso na mesma transação).
		if req.Status == "cancelled" && h.bookings != nil {
			var actor *uuid.UUID
			if u, ok := auth.UserFromContext(r.Context()); ok {
				actor = &u.ID
			}
			switch err := h.bookings.CancelByStaff(r.Context(), scope.tenantID, bookingID, scope.professionalID, actor); {
			case err == nil:
				h.broker.Broadcast(scope.tenantID, fmt.Sprintf(`{"type":"booking_updated","bookingId":"%s","status":"cancelled"}`, bookingID))
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, bookings.ErrBookingNotFound):
				http.Error(w, `{"error":"marcação não encontrada"}`, http.StatusNotFound)
			case errors.Is(err, bookings.ErrInvalidTransition):
				http.Error(w, `{"error":"estado da marcação alterado por outro utilizador"}`, http.StatusConflict)
			default:
				http.Error(w, `{"error":"erro ao cancelar marcação"}`, http.StatusInternalServerError)
			}
			return
		}

		paidCents := 0
		if req.Status == "completed" {
			paidCents = priceCents
		}
		tag, err := h.pool.Exec(r.Context(), `
			UPDATE bookings
			SET status = $3::booking_status,
			    paid_cents = CASE WHEN $3 = 'completed' THEN $4 ELSE paid_cents END,
			    version = version + 1,
			    updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND status = $5::booking_status
			  AND ($6::uuid IS NULL OR professional_id = $6)
		`, scope.tenantID, bookingID, req.Status, paidCents, currentStatus, scope.professionalID)
		if err != nil {
			http.Error(w, `{"error":"erro ao atualizar estado"}`, http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, `{"error":"estado da marcação alterado por outro utilizador"}`, http.StatusConflict)
			return
		}

		h.broker.Broadcast(scope.tenantID, fmt.Sprintf(`{"type":"booking_updated","bookingId":"%s","status":"%s"}`, bookingID, req.Status))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) CustomersHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso ao estabelecimento"}`, http.StatusForbidden)
			return
		}
		if scope.role == "barber" {
			http.Error(w, `{"error":"acesso restrito à gestão"}`, http.StatusForbidden)
			return
		}

		rows, err := h.pool.Query(r.Context(), `
			SELECT c.id, c.full_name, c.phone_e164, c.email,
			       COUNT(b.id) FILTER (WHERE b.status NOT IN ('cancelled', 'no_show')),
			       COALESCE(SUM(b.paid_cents) FILTER (WHERE b.status = 'completed'), 0),
			       MAX(b.starts_at)
			FROM customers c
			LEFT JOIN bookings b ON b.tenant_id = c.tenant_id AND b.customer_id = c.id
			WHERE c.tenant_id = $1 AND c.erased_at IS NULL
			GROUP BY c.id
			ORDER BY c.created_at DESC
			LIMIT 100
		`, scope.tenantID)
		if err != nil {
			http.Error(w, `{"error":"erro ao carregar clientes"}`, http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		type customerDTO struct {
			ID             uuid.UUID  `json:"id"`
			FullName       string     `json:"fullName"`
			PhoneE164      string     `json:"phoneE164"`
			Email          *string    `json:"email,omitempty"`
			VisitsCount    int        `json:"visitsCount"`
			TotalPaidCents int        `json:"totalPaidCents"`
			LastVisitAt    *time.Time `json:"lastVisitAt,omitempty"`
		}
		items := []customerDTO{}
		for rows.Next() {
			var c customerDTO
			if err := rows.Scan(&c.ID, &c.FullName, &c.PhoneE164, &c.Email, &c.VisitsCount, &c.TotalPaidCents, &c.LastVisitAt); err != nil {
				http.Error(w, `{"error":"erro ao ler clientes"}`, http.StatusInternalServerError)
				return
			}
			items = append(items, c)
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"customers": items})
	}
}

// sseHeartbeat é o intervalo entre comentários de "ainda estou aqui". Mantém a ligação viva através de
// proxies com limite de inatividade e deixa o cliente perceber depressa que o servidor deixou de responder.
const sseHeartbeat = 15 * time.Second

func (h *Handler) SSEHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, ok := resolveAuthorizedTenant(r)
		if !ok {
			http.Error(w, `{"error":"sem acesso"}`, http.StatusForbidden)
			return
		}
		if scope.role == "barber" {
			http.Error(w, `{"error":"streaming indisponível para barbeiros"}`, http.StatusForbidden)
			return
		}
		ch := h.broker.Subscribe(scope.tenantID)
		defer h.broker.Unsubscribe(scope.tenantID, ch)
		streamEvents(w, r, ch, h.broker.done, sseHeartbeat)
	}
}

// streamEvents escreve o stream SSE até o cliente sair, o servidor encerrar (done) ou o canal fechar.
func streamEvents(w http.ResponseWriter, r *http.Request, ch <-chan string, done <-chan struct{}, heartbeat time.Duration) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming não suportado", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// retry: o browser volta a ligar 5 s depois de uma quebra (o valor por defeito varia entre browsers).
	_, _ = fmt.Fprint(w, "retry: 5000\ndata: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-done:
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case msg, open := <-ch:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
