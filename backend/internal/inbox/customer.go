package inbox

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

// ProposalView é um horário proposto pela barbearia.
type ProposalView struct {
	ID               uuid.UUID `json:"id"`
	ProfessionalID   uuid.UUID `json:"professionalId"`
	ProfessionalName string    `json:"professionalName"`
	StartsAt         time.Time `json:"startsAt"`
	Status           string    `json:"status"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

type MessageView struct {
	ID        uuid.UUID      `json:"id"`
	Sender    string         `json:"sender"` // customer | staff | system
	Kind      string         `json:"kind"`
	Body      string         `json:"body"`
	CreatedAt time.Time      `json:"createdAt"`
	Proposals []ProposalView `json:"proposals,omitempty"`
}

// BookingRef resume a marcação ligada à conversa.
type BookingRef struct {
	ReferenceCode string    `json:"referenceCode"`
	Status        string    `json:"status"`
	StartsAt      time.Time `json:"startsAt"`
}

// CustomerThread é o que o cliente vê.
type CustomerThread struct {
	Reference string        `json:"reference"`
	Kind      string        `json:"kind"`
	Status    string        `json:"status"`
	Unread    int           `json:"unread"`
	Messages  []MessageView `json:"messages"`
	Booking   *BookingRef   `json:"booking,omitempty"`
	// CanWrite diz se o cliente ainda pode escrever (barbearia com mensagens desligadas ou cliente bloqueado: não).
	CanWrite bool `json:"canWrite"`
	// QuickActions só existe em conversas de marcação, perto da hora.
	QuickActions []string `json:"quickActions,omitempty"`
}

var quickTexts = map[string]string{
	"late_10":  "Vou chegar com cerca de 10 minutos de atraso.",
	"late_20":  "Vou chegar com cerca de 20 minutos de atraso.",
	"arriving": "Estou a chegar.",
}

// access é a conversa a que um token dá acesso. Conv é nil numa marcação que ainda não tem mensagens.
type access struct {
	Conv       *conv
	BookingID  *uuid.UUID
	CustomerID uuid.UUID
	Reference  string
}

// resolve encontra a conversa a partir da referência (PD-… ou VG-…) e do token, sem criar nada.
func (s *Service) resolve(ctx context.Context, tenantID uuid.UUID, reference, rawToken string) (*access, error) {
	reference = strings.ToUpper(strings.TrimSpace(reference))
	rawToken = strings.TrimSpace(rawToken)
	if reference == "" || rawToken == "" {
		return nil, ErrNotFound
	}
	hash := security.HashToken(rawToken)
	switch {
	case strings.HasPrefix(reference, "PD-"):
		var id uuid.UUID
		err := s.pool.QueryRow(ctx, `
			SELECT c.id FROM conversations c JOIN conversation_tokens t ON t.conversation_id = c.id
			WHERE c.tenant_id = $1 AND c.reference_code = $2 AND t.token_hash = $3 AND t.revoked_at IS NULL AND t.expires_at > now()`,
			tenantID, reference, hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		c, err := loadConv(ctx, s.pool, tenantID, id, false)
		if err != nil {
			return nil, err
		}
		return &access{Conv: c, BookingID: c.BookingID, CustomerID: c.CustomerID, Reference: reference}, nil
	case strings.HasPrefix(reference, "VG-"):
		var bookingID, customerID uuid.UUID
		err := s.pool.QueryRow(ctx, `
			SELECT b.id, b.customer_id FROM bookings b
			JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
			WHERE b.tenant_id = $1 AND b.reference_code = $2 AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()`,
			tenantID, reference, hash).Scan(&bookingID, &customerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		a := &access{BookingID: &bookingID, CustomerID: customerID, Reference: reference}
		var id uuid.UUID
		err = s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE tenant_id = $1 AND booking_id = $2`, tenantID, bookingID).Scan(&id)
		if err == nil {
			if a.Conv, err = loadConv(ctx, s.pool, tenantID, id, false); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		return a, nil
	}
	return nil, ErrNotFound
}

// ensureConv cria a conversa de uma marcação quando o cliente escreve pela primeira vez.
func (s *Service) ensureConv(ctx context.Context, tenantID uuid.UUID, a *access) (*conv, error) {
	if a.Conv != nil {
		return a.Conv, nil
	}
	if a.BookingID == nil {
		return nil, ErrNotFound
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO conversations (tenant_id, customer_id, booking_id, kind)
		VALUES ($1, $2, $3, 'booking') ON CONFLICT DO NOTHING`, tenantID, a.CustomerID, *a.BookingID); err != nil {
		return nil, err
	}
	var id uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE tenant_id = $1 AND booking_id = $2`, tenantID, *a.BookingID).Scan(&id); err != nil {
		return nil, err
	}
	c, err := loadConv(ctx, s.pool, tenantID, id, false)
	if err != nil {
		return nil, err
	}
	a.Conv = c
	return c, nil
}

func (s *Service) loadMessages(ctx context.Context, tenantID, convID uuid.UUID) ([]MessageView, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, sender, kind, body, created_at FROM messages WHERE tenant_id = $1 AND conversation_id = $2 ORDER BY created_at, id`, tenantID, convID)
	if err != nil {
		return nil, err
	}
	out := []MessageView{}
	index := map[uuid.UUID]int{}
	for rows.Next() {
		var m MessageView
		if err := rows.Scan(&m.ID, &m.Sender, &m.Kind, &m.Body, &m.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		index[m.ID] = len(out)
		out = append(out, m)
	}
	rows.Close()
	prows, err := s.pool.Query(ctx, `
		SELECT sp.id, sp.message_id, sp.professional_id, p.name, sp.starts_at,
		       CASE WHEN sp.status = 'open' AND (sp.expires_at <= now() OR sp.starts_at <= now()) THEN 'expired' ELSE sp.status END, sp.expires_at
		FROM slot_proposals sp JOIN professionals p ON p.tenant_id = sp.tenant_id AND p.id = sp.professional_id
		WHERE sp.tenant_id = $1 AND sp.conversation_id = $2 ORDER BY sp.starts_at`, tenantID, convID)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var p ProposalView
		var msgID uuid.UUID
		if err := prows.Scan(&p.ID, &msgID, &p.ProfessionalID, &p.ProfessionalName, &p.StartsAt, &p.Status, &p.ExpiresAt); err != nil {
			return nil, err
		}
		if i, ok := index[msgID]; ok {
			out[i].Proposals = append(out[i].Proposals, p)
		}
	}
	return out, prows.Err()
}

// Thread devolve a conversa tal como o cliente a vê.
func (s *Service) Thread(ctx context.Context, tenantID uuid.UUID, reference, rawToken string) (*CustomerThread, error) {
	a, err := s.resolve(ctx, tenantID, reference, rawToken)
	if err != nil {
		return nil, err
	}
	t := &CustomerThread{Reference: a.Reference, Kind: "booking", Status: "open", Messages: []MessageView{}}
	if strings.HasPrefix(a.Reference, "PD-") {
		t.Kind = "request"
	}
	blocked := false
	if a.Conv != nil {
		t.Kind, t.Status, t.Unread, blocked = a.Conv.Kind, a.Conv.Status, a.Conv.CustomerUnread, a.Conv.Blocked
		if t.Messages, err = s.loadMessages(ctx, tenantID, a.Conv.ID); err != nil {
			return nil, err
		}
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT messaging_blocked FROM customers WHERE tenant_id = $1 AND id = $2`, tenantID, a.CustomerID).Scan(&blocked)
	}
	var bookingID = a.BookingID
	if bookingID != nil {
		var br BookingRef
		if err := s.pool.QueryRow(ctx, `SELECT reference_code, status::text, starts_at FROM bookings WHERE tenant_id = $1 AND id = $2`, tenantID, *bookingID).
			Scan(&br.ReferenceCode, &br.Status, &br.StartsAt); err == nil {
			t.Booking = &br
			if t.Kind == "booking" || t.Status == "booked" {
				t.QuickActions = quickActionsFor(br, time.Now())
			}
		}
	}
	t.CanWrite = !blocked && t.Status != "declined" && t.Status != "closed" && s.messagesEnabled(ctx, tenantID)
	return t, nil
}

// quickActionsFor: os botões de atraso/chegada só fazem sentido perto da hora e com a marcação ativa.
func quickActionsFor(b BookingRef, now time.Time) []string {
	switch b.Status {
	case "pending", "confirmed", "checked_in":
	default:
		return nil
	}
	if now.Before(b.StartsAt.Add(-6*time.Hour)) || now.After(b.StartsAt.Add(2*time.Hour)) {
		return nil
	}
	return []string{"late_10", "late_20", "arriving"}
}

func (s *Service) customerWriteChecks(ctx context.Context, tenantID uuid.UUID, ip string, c *conv) error {
	if !s.messagesEnabled(ctx, tenantID) {
		return ErrDisabled
	}
	if c.Blocked {
		return ErrBlocked
	}
	if c.Status == "declined" || c.Status == "closed" {
		return ErrClosed
	}
	if !s.ipMessages.allow(ip) {
		return ErrTooMany
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE conversation_id = $1 AND sender = 'customer' AND created_at > now() - interval '1 hour'`, c.ID).Scan(&n); err != nil {
		return err
	}
	if n >= maxMsgsPerHour {
		return ErrTooMany
	}
	return nil
}

// CustomerSend regista uma mensagem de texto do cliente e avisa a equipa.
func (s *Service) CustomerSend(ctx context.Context, tenantID uuid.UUID, ip, reference, rawToken, body string) error {
	body, ok := cleanText(body, maxBody)
	if !ok || body == "" {
		return invalid("escreve uma mensagem de até %d caracteres", maxBody)
	}
	return s.customerMessage(ctx, tenantID, ip, reference, rawToken, "text", body)
}

// CustomerQuick regista um aviso rápido («vou atrasar-me»). O texto vem do servidor, não do cliente.
func (s *Service) CustomerQuick(ctx context.Context, tenantID uuid.UUID, ip, reference, rawToken, action string) error {
	text, ok := quickTexts[action]
	if !ok {
		return invalid("ação inválida")
	}
	return s.customerMessage(ctx, tenantID, ip, reference, rawToken, "quick", text)
}

func (s *Service) customerMessage(ctx context.Context, tenantID uuid.UUID, ip, reference, rawToken, kind, body string) error {
	a, err := s.resolve(ctx, tenantID, reference, rawToken)
	if err != nil {
		return err
	}
	if kind == "quick" {
		if a.BookingID == nil {
			return invalid("ação inválida")
		}
		var br BookingRef
		if err := s.pool.QueryRow(ctx, `SELECT reference_code, status::text, starts_at FROM bookings WHERE tenant_id = $1 AND id = $2`, tenantID, *a.BookingID).
			Scan(&br.ReferenceCode, &br.Status, &br.StartsAt); err != nil {
			return ErrNotFound
		}
		if len(quickActionsFor(br, time.Now())) == 0 {
			return invalid("este aviso só está disponível perto da hora da marcação")
		}
	}
	c, err := s.ensureConv(ctx, tenantID, a)
	if err != nil {
		return err
	}
	if err := s.customerWriteChecks(ctx, tenantID, ip, c); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	msgID, err := s.addMessage(ctx, tx, tenantID, c.ID, "customer", nil, kind, body)
	if err != nil {
		return err
	}
	if err := s.staff.MessageEvent(ctx, tx, tenantID, c.ID, msgID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.broadcast(tenantID, c.ID)
	return nil
}

// CustomerRead marca como lidas as mensagens da barbearia.
func (s *Service) CustomerRead(ctx context.Context, tenantID uuid.UUID, reference, rawToken string) error {
	a, err := s.resolve(ctx, tenantID, reference, rawToken)
	if err != nil {
		return err
	}
	if a.Conv == nil {
		return nil
	}
	_, err = s.pool.Exec(ctx, `UPDATE conversations SET customer_unread = 0 WHERE tenant_id = $1 AND id = $2 AND customer_unread <> 0`, tenantID, a.Conv.ID)
	return err
}

// AcceptResult é o que o cliente recebe ao aceitar um horário: a marcação criada e o acesso a ela.
type AcceptResult struct {
	Booking *bookings.BookingResult `json:"booking"`
}

// AcceptProposal cria a marcação do horário que o cliente escolheu. A disponibilidade é revalidada no servidor
// (bookings.Service.CreateBooking), por isso dois pedidos nunca ficam com o mesmo horário.
func (s *Service) AcceptProposal(ctx context.Context, tenant *tenants.Tenant, ip, reference, rawToken string, proposalID uuid.UUID) (*AcceptResult, error) {
	a, err := s.resolve(ctx, tenant.ID, reference, rawToken)
	if err != nil {
		return nil, err
	}
	if a.Conv == nil || a.Conv.Kind != "request" {
		return nil, ErrNotFound
	}
	c := a.Conv
	if !s.ipMessages.allow(ip) {
		return nil, ErrTooMany
	}
	if c.Blocked {
		return nil, ErrBlocked
	}

	// 1) Reservar a conversa: só um aceite de cada vez (evita duas marcações por toques seguidos).
	var profID uuid.UUID
	var startsAt time.Time
	if err := func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM conversations WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenant.ID, c.ID).Scan(&status); err != nil {
			return err
		}
		if status != "open" {
			return ErrProposalGone
		}
		var pstatus string
		var expires time.Time
		err = tx.QueryRow(ctx, `SELECT professional_id, starts_at, status, expires_at FROM slot_proposals WHERE tenant_id = $1 AND conversation_id = $2 AND id = $3 FOR UPDATE`,
			tenant.ID, c.ID, proposalID).Scan(&profID, &startsAt, &pstatus, &expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if pstatus != "open" || !expires.After(time.Now()) || !startsAt.After(time.Now()) {
			return ErrProposalGone
		}
		if _, err := tx.Exec(ctx, `UPDATE conversations SET status = 'booked' WHERE tenant_id = $1 AND id = $2`, tenant.ID, c.ID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}(); err != nil {
		return nil, err
	}

	release := func(markProposalExpired bool) {
		bg := context.WithoutCancel(ctx)
		_, _ = s.pool.Exec(bg, `UPDATE conversations SET status = 'open' WHERE tenant_id = $1 AND id = $2 AND status = 'booked' AND booking_id IS NULL`, tenant.ID, c.ID)
		if markProposalExpired {
			_, _ = s.pool.Exec(bg, `UPDATE slot_proposals SET status = 'expired' WHERE tenant_id = $1 AND id = $2 AND status = 'open'`, tenant.ID, proposalID)
		}
	}

	// 2) Criar a marcação (valida a disponibilidade real e confirma logo: foi a própria barbearia que propôs).
	res, err := s.bookings.CreateBooking(ctx, tenant, bookings.CreateInput{
		ServiceIDs: c.ServiceIDs, ProfessionalID: &profID, StartsAt: startsAt,
		CustomerName: c.CustomerName, CustomerPhone: c.CustomerPhone, CustomerEmail: c.CustomerEmail,
		SkipApproval: true,
	})
	if err != nil {
		switch {
		case errors.Is(err, bookings.ErrSlotConflict):
			release(true)
			return nil, ErrSlotUnavailable
		default:
			release(false)
			return nil, err
		}
	}

	// 3) Ligar a marcação à conversa e registar o resultado.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE conversations SET booking_id = $3, status = 'booked' WHERE tenant_id = $1 AND id = $2`, tenant.ID, c.ID, res.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE slot_proposals SET status = CASE WHEN id = $3 THEN 'accepted' ELSE 'withdrawn' END
		WHERE tenant_id = $1 AND conversation_id = $2 AND status = 'open'`, tenant.ID, c.ID, proposalID); err != nil {
		return nil, err
	}
	when := startsAt.In(tzOf(tenant.Timezone))
	text := "Horário aceite: " + weekdays[when.Weekday()] + ", " + itoa(when.Day()) + " de " + months[when.Month()] + " às " + when.Format("15:04") + " com " + res.ProfessionalName + ". Marcação confirmada."
	if _, err := s.addMessage(ctx, tx, tenant.ID, c.ID, "system", nil, "system", text); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE conversations SET staff_unread = staff_unread + 1 WHERE tenant_id = $1 AND id = $2`, tenant.ID, c.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.broadcast(tenant.ID, c.ID)
	if s.bc != nil {
		s.bc.Broadcast(tenant.ID, `{"type":"booking_created","bookingId":"`+res.ID.String()+`"}`)
	}
	return &AcceptResult{Booking: res}, nil
}
