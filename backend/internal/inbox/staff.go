package inbox

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/availability"
)

// StaffScope é quem está a agir: o barbeiro só vê as conversas das suas marcações e dos pedidos que lhe são dirigidos.
type StaffScope struct {
	TenantID       uuid.UUID
	UserID         uuid.UUID
	Role           string
	ProfessionalID *uuid.UUID // preenchido só para barbeiros
}

func (sc StaffScope) manager() bool { return sc.Role == "owner" || sc.Role == "manager" }

type ConversationItem struct {
	ID               uuid.UUID  `json:"id"`
	Kind             string     `json:"kind"`
	Status           string     `json:"status"`
	Reference        string     `json:"reference"`
	CustomerName     string     `json:"customerName"`
	CustomerPhone    string     `json:"customerPhone"`
	Services         []string   `json:"services"`
	ProfessionalName string     `json:"professionalName"`
	Unread           int        `json:"unread"`
	LastMessage      string     `json:"lastMessage"`
	LastSender       string     `json:"lastSender"`
	LastMessageAt    time.Time  `json:"lastMessageAt"`
	BookingStatus    string     `json:"bookingStatus,omitempty"`
	BookingStartsAt  *time.Time `json:"bookingStartsAt,omitempty"`
}

type Summary struct {
	Unread       int `json:"unread"`       // conversas com mensagens por ler
	OpenRequests int `json:"openRequests"` // pedidos de horário ainda por resolver
}

const scopeFilter = `($2::uuid IS NULL OR c.professional_id = $2 OR b.professional_id = $2)`

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// StaffList devolve as conversas visíveis para quem pergunta: primeiro as por ler, depois as mais recentes.
func (s *Service) StaffList(ctx context.Context, sc StaffScope) ([]ConversationItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.kind, c.status, COALESCE(c.reference_code, b.reference_code, ''),
		       cu.full_name, CASE WHEN cu.erased_at IS NULL THEN cu.phone_e164 ELSE '' END,
		       COALESCE((SELECT array_agg(sv.name ORDER BY sv.name) FROM services sv WHERE sv.tenant_id = c.tenant_id AND sv.id = ANY(c.service_ids)), '{}'),
		       COALESCE(p.name, ''), c.staff_unread,
		       COALESCE(lm.body, ''), COALESCE(lm.sender, ''), c.last_message_at,
		       COALESCE(b.status::text, ''), b.starts_at
		FROM conversations c
		JOIN customers cu ON cu.tenant_id = c.tenant_id AND cu.id = c.customer_id
		LEFT JOIN bookings b ON b.tenant_id = c.tenant_id AND b.id = c.booking_id
		LEFT JOIN professionals p ON p.tenant_id = c.tenant_id AND p.id = COALESCE(b.professional_id, c.professional_id)
		LEFT JOIN LATERAL (SELECT body, sender FROM messages m WHERE m.conversation_id = c.id ORDER BY m.created_at DESC, m.id DESC LIMIT 1) lm ON true
		WHERE c.tenant_id = $1 AND `+scopeFilter+` AND EXISTS (SELECT 1 FROM messages m WHERE m.conversation_id = c.id)
		ORDER BY (c.staff_unread > 0) DESC, c.last_message_at DESC
		LIMIT 100`, sc.TenantID, sc.ProfessionalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConversationItem{}
	for rows.Next() {
		var it ConversationItem
		var last string
		if err := rows.Scan(&it.ID, &it.Kind, &it.Status, &it.Reference, &it.CustomerName, &it.CustomerPhone, &it.Services,
			&it.ProfessionalName, &it.Unread, &last, &it.LastSender, &it.LastMessageAt, &it.BookingStatus, &it.BookingStartsAt); err != nil {
			return nil, err
		}
		it.LastMessage = snippet(last, 120)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Service) StaffSummary(ctx context.Context, sc StaffScope) (Summary, error) {
	var sm Summary
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE c.staff_unread > 0),
		       count(*) FILTER (WHERE c.kind = 'request' AND c.status = 'open')
		FROM conversations c LEFT JOIN bookings b ON b.tenant_id = c.tenant_id AND b.id = c.booking_id
		WHERE c.tenant_id = $1 AND `+scopeFilter, sc.TenantID, sc.ProfessionalID).Scan(&sm.Unread, &sm.OpenRequests)
	return sm, err
}

type StaffThread struct {
	ID               uuid.UUID     `json:"id"`
	Kind             string        `json:"kind"`
	Status           string        `json:"status"`
	Reference        string        `json:"reference"`
	CustomerName     string        `json:"customerName"`
	CustomerPhone    string        `json:"customerPhone"`
	CustomerBlocked  bool          `json:"customerBlocked"`
	Services         []string      `json:"services"`
	ProfessionalID   *uuid.UUID    `json:"professionalId,omitempty"`
	ProfessionalName string        `json:"professionalName,omitempty"`
	PreferredDate    string        `json:"preferredDate,omitempty"`
	PreferredPart    string        `json:"preferredPart,omitempty"`
	Messages         []MessageView `json:"messages"`
	Booking          *BookingRef   `json:"booking,omitempty"`
	BookingID        *uuid.UUID    `json:"bookingId,omitempty"`
	CanPropose       bool          `json:"canPropose"`
	CanWrite         bool          `json:"canWrite"`
}

// staffConv carrega a conversa se o utilizador a pode ver. Fora do âmbito responde "não encontrada".
func (s *Service) staffConv(ctx context.Context, sc StaffScope, id uuid.UUID) (*conv, error) {
	c, err := loadConv(ctx, s.pool, sc.TenantID, id, false)
	if err != nil {
		return nil, err
	}
	if sc.ProfessionalID != nil {
		owns := c.ProfessionalID != nil && *c.ProfessionalID == *sc.ProfessionalID
		if !owns && c.BookingID != nil {
			var bp uuid.UUID
			if err := s.pool.QueryRow(ctx, `SELECT professional_id FROM bookings WHERE tenant_id = $1 AND id = $2`, sc.TenantID, *c.BookingID).Scan(&bp); err == nil {
				owns = bp == *sc.ProfessionalID
			}
		}
		if !owns {
			return nil, ErrNotFound
		}
	}
	return c, nil
}

func (s *Service) StaffThread(ctx context.Context, sc StaffScope, id uuid.UUID) (*StaffThread, error) {
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	t := &StaffThread{
		ID: c.ID, Kind: c.Kind, Status: c.Status, Reference: c.Reference, CustomerName: c.CustomerName,
		CustomerPhone: c.CustomerPhone, CustomerBlocked: c.Blocked, ProfessionalID: c.ProfessionalID, BookingID: c.BookingID,
		PreferredPart: c.PreferredPart, Services: []string{},
	}
	if c.PreferredDate != nil {
		t.PreferredDate = c.PreferredDate.Format("2006-01-02")
	}
	if len(c.ServiceIDs) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT name FROM services WHERE tenant_id = $1 AND id = ANY($2) ORDER BY name`, sc.TenantID, c.ServiceIDs)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return nil, err
			}
			t.Services = append(t.Services, n)
		}
		rows.Close()
	}
	profID := c.ProfessionalID
	if c.BookingID != nil {
		var br BookingRef
		var bp uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT reference_code, status::text, starts_at, professional_id FROM bookings WHERE tenant_id = $1 AND id = $2`, sc.TenantID, *c.BookingID).
			Scan(&br.ReferenceCode, &br.Status, &br.StartsAt, &bp); err == nil {
			t.Booking = &br
			profID = &bp
			if t.Reference == "" {
				t.Reference = br.ReferenceCode
			}
		}
	}
	if profID != nil {
		_ = s.pool.QueryRow(ctx, `SELECT name FROM professionals WHERE tenant_id = $1 AND id = $2`, sc.TenantID, *profID).Scan(&t.ProfessionalName)
	}
	if t.Messages, err = s.loadMessages(ctx, sc.TenantID, c.ID); err != nil {
		return nil, err
	}
	t.CanWrite = c.Status != "closed" && !c.Erased
	t.CanPropose = c.Kind == "request" && c.Status == "open" && !c.Blocked && !c.Erased
	return t, nil
}

func (s *Service) StaffRead(ctx context.Context, sc StaffScope, id uuid.UUID) error {
	if _, err := s.staffConv(ctx, sc, id); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE conversations SET staff_unread = 0 WHERE tenant_id = $1 AND id = $2 AND staff_unread <> 0`, sc.TenantID, id)
	if err == nil {
		s.broadcast(sc.TenantID, id)
	}
	return err
}

// StaffSend envia uma mensagem de texto da barbearia ao cliente.
func (s *Service) StaffSend(ctx context.Context, sc StaffScope, id uuid.UUID, body string) error {
	body, ok := cleanText(body, maxBody)
	if !ok || body == "" {
		return invalid("escreve uma mensagem de até %d caracteres", maxBody)
	}
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return err
	}
	if c.Status == "closed" || c.Erased {
		return ErrClosed
	}
	return s.staffMessage(ctx, sc, c, "text", body, nil, "")
}

// staffMessage grava a mensagem, trata o que a acompanha (propostas, fecho) e avisa o cliente, tudo numa transação.
func (s *Service) staffMessage(ctx context.Context, sc StaffScope, c *conv, kind, body string, slots []SlotOption, newStatus string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	uid := sc.UserID
	if slots != nil {
		// As propostas novas substituem as anteriores ainda abertas.
		if _, err := tx.Exec(ctx, `UPDATE slot_proposals SET status = 'withdrawn' WHERE tenant_id = $1 AND conversation_id = $2 AND status = 'open'`, sc.TenantID, c.ID); err != nil {
			return err
		}
	}
	msgID, err := s.addMessage(ctx, tx, sc.TenantID, c.ID, "staff", &uid, kind, body)
	if err != nil {
		return err
	}
	for _, sl := range slots {
		expires := time.Now().Add(proposalTTL)
		if lim := sl.StartsAt.Add(-minLeadForSlot); lim.Before(expires) {
			expires = lim
		}
		if _, err := tx.Exec(ctx, `INSERT INTO slot_proposals (tenant_id, conversation_id, message_id, professional_id, starts_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, sc.TenantID, c.ID, msgID, sl.ProfessionalID, sl.StartsAt, expires); err != nil {
			return err
		}
	}
	// Responder conta como ter lido tudo.
	status := c.Status
	if newStatus != "" {
		status = newStatus
	}
	if _, err := tx.Exec(ctx, `UPDATE conversations SET staff_unread = 0, status = $3 WHERE tenant_id = $1 AND id = $2`, sc.TenantID, c.ID, status); err != nil {
		return err
	}
	if err := s.enqueueCustomerNotice(ctx, tx, sc.TenantID, c.ID, msgID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.broadcast(sc.TenantID, c.ID)
	return nil
}

type SlotOption struct {
	ProfessionalID   uuid.UUID `json:"professionalId"`
	ProfessionalName string    `json:"professionalName"`
	StartsAt         time.Time `json:"startsAt"`
}

// StaffSlots lista os horários livres de um dia para os serviços do pedido (os mesmos que o cliente veria).
func (s *Service) StaffSlots(ctx context.Context, sc StaffScope, id uuid.UUID, date string) ([]SlotOption, error) {
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return nil, err
	}
	if c.Kind != "request" || len(c.ServiceIDs) == 0 {
		return nil, invalid("só há horários a propor em pedidos de horário")
	}
	var tz string
	if err := s.pool.QueryRow(ctx, `SELECT timezone FROM tenants WHERE id = $1`, sc.TenantID).Scan(&tz); err != nil {
		return nil, err
	}
	loc := tzOf(tz)
	if _, err := time.ParseInLocation("2006-01-02", date, loc); err != nil {
		return nil, invalid("data inválida")
	}
	prof := c.ProfessionalID
	if sc.ProfessionalID != nil {
		prof = sc.ProfessionalID
	}
	slots, err := s.avail.GetDayAvailability(ctx, sc.TenantID, tz, date, c.ServiceIDs, prof)
	if err != nil {
		if errors.Is(err, availability.ErrInvalidServices) {
			return nil, invalid("os serviços do pedido já não estão disponíveis")
		}
		return nil, err
	}
	names := map[uuid.UUID]string{}
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM professionals WHERE tenant_id = $1`, sc.TenantID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pid uuid.UUID
		var n string
		if err := rows.Scan(&pid, &n); err != nil {
			rows.Close()
			return nil, err
		}
		names[pid] = n
	}
	rows.Close()
	out := []SlotOption{}
	cutoff := time.Now().Add(minLeadForSlot)
	for _, sl := range slots {
		if sl.StartsAt.Before(cutoff) {
			continue
		}
		out = append(out, SlotOption{ProfessionalID: sl.ProfessionalID, ProfessionalName: names[sl.ProfessionalID], StartsAt: sl.StartsAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.Before(out[j].StartsAt) })
	return out, nil
}

type SlotInput struct {
	ProfessionalID uuid.UUID `json:"professionalId"`
	StartsAt       time.Time `json:"startsAt"`
}

// StaffPropose envia ao cliente de 1 a 3 horários. Cada um é validado agora e volta a sê-lo quando o cliente aceita.
func (s *Service) StaffPropose(ctx context.Context, sc StaffScope, id uuid.UUID, slots []SlotInput, note string) error {
	note, ok := cleanText(note, 300)
	if !ok {
		return invalid("a nota pode ter no máximo 300 caracteres")
	}
	if len(slots) == 0 || len(slots) > 3 {
		return invalid("propõe entre 1 e 3 horários")
	}
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return err
	}
	if c.Kind != "request" || c.Status != "open" || c.Erased {
		return ErrClosed
	}
	if c.Blocked {
		return ErrBlocked
	}
	var tz string
	if err := s.pool.QueryRow(ctx, `SELECT timezone FROM tenants WHERE id = $1`, sc.TenantID).Scan(&tz); err != nil {
		return err
	}
	loc := tzOf(tz)
	chosen := make([]SlotOption, 0, len(slots))
	seen := map[string]bool{}
	for _, in := range slots {
		key := in.ProfessionalID.String() + in.StartsAt.UTC().Format(time.RFC3339)
		if seen[key] {
			continue
		}
		seen[key] = true
		if sc.ProfessionalID != nil && in.ProfessionalID != *sc.ProfessionalID {
			return ErrNotAllowed
		}
		if c.ProfessionalID != nil && in.ProfessionalID != *c.ProfessionalID {
			return invalid("o pedido é para outro profissional")
		}
		if in.StartsAt.Before(time.Now().Add(minLeadForSlot)) {
			return invalid("esse horário é demasiado próximo")
		}
		date := in.StartsAt.In(loc).Format("2006-01-02")
		pid := in.ProfessionalID
		free, err := s.avail.GetDayAvailability(ctx, sc.TenantID, tz, date, c.ServiceIDs, &pid)
		if err != nil {
			if errors.Is(err, availability.ErrInvalidServices) {
				return invalid("os serviços do pedido já não estão disponíveis")
			}
			return err
		}
		found := false
		for _, f := range free {
			if f.StartsAt.Equal(in.StartsAt) {
				found = true
				break
			}
		}
		if !found {
			return ErrSlotUnavailable
		}
		chosen = append(chosen, SlotOption{ProfessionalID: in.ProfessionalID, StartsAt: in.StartsAt.UTC()})
	}
	body := note
	if body == "" {
		body = "Temos estes horários para ti. Escolhe o que preferires:"
	}
	return s.staffMessage(ctx, sc, c, "proposal", body, chosen, "")
}

// StaffDecline fecha o pedido, com uma mensagem educada ao cliente.
func (s *Service) StaffDecline(ctx context.Context, sc StaffScope, id uuid.UUID, reason string) error {
	reason, ok := cleanText(reason, 300)
	if !ok {
		return invalid("a mensagem pode ter no máximo 300 caracteres")
	}
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return err
	}
	if c.Kind != "request" || c.Status != "open" {
		return ErrClosed
	}
	if reason == "" {
		reason = "Lamentamos, mas não conseguimos encontrar um horário que sirva. Obrigado pelo contacto, e fica à vontade para tentar outro dia."
	}
	if err := s.staffMessage(ctx, sc, c, "text", reason, []SlotOption{}, "declined"); err != nil {
		return err
	}
	return nil
}

// StaffSetBlocked impede (ou volta a permitir) que um cliente envie mensagens e pedidos. Só dono e gerente.
func (s *Service) StaffSetBlocked(ctx context.Context, sc StaffScope, id uuid.UUID, blocked bool) error {
	if !sc.manager() {
		return ErrNotAllowed
	}
	c, err := s.staffConv(ctx, sc, id)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE customers SET messaging_blocked = $3 WHERE tenant_id = $1 AND id = $2`, sc.TenantID, c.CustomerID, blocked)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
