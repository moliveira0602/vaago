// Package inbox trata das mensagens entre clientes e barbearia e dos pedidos de horário.
//
// O cliente pede um horário («corte, amanhã à tarde») ou escreve sobre uma marcação; a barbearia responde na app,
// com propostas de horário que o cliente aceita com um toque. Não há contas de cliente: o acesso é por referência
// e token (guardado só como hash), como nas marcações. As marcações que daqui nascem passam sempre pela mesma
// validação de disponibilidade das marcações normais (bookings.Service.CreateBooking).
package inbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/staffnotify"
	"github.com/vaggo/backend/internal/tenants"
)

const (
	maxBody           = 1000
	maxNote           = 500
	maxServices       = 10
	maxOpenPerPhone   = 3
	maxRequestsPerDay = 6
	maxMsgsPerHour    = 20
	tokenTTL          = 90 * 24 * time.Hour
	proposalTTL       = 48 * time.Hour
	minLeadForSlot    = 30 * time.Minute
	maxBookAhead      = 90
)

var (
	ErrNotFound        = errors.New("conversa não encontrada")
	ErrDisabled        = errors.New("esta barbearia não recebe mensagens pela app")
	ErrBlocked         = errors.New("não é possível enviar mensagens a esta barbearia")
	ErrClosed          = errors.New("esta conversa já está fechada")
	ErrTooMany         = errors.New("demasiadas mensagens; tenta novamente mais tarde")
	ErrSlotUnavailable = errors.New("esse horário já não está disponível")
	ErrProposalGone    = errors.New("esta proposta já não está disponível")
	ErrNotAllowed      = errors.New("sem permissão para esta conversa")
)

// InvalidError é um erro de validação com mensagem para mostrar ao utilizador.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &InvalidError{Msg: fmt.Sprintf(format, a...)} }

// Broadcaster avisa as apps de gestão abertas (SSE).
type Broadcaster interface {
	Broadcast(tenantID uuid.UUID, payload string)
}

type Service struct {
	pool     *pgxpool.Pool
	avail    *availability.Repository
	bookings *bookings.Service
	river    *river.Client[pgx.Tx]
	staff    *staffnotify.Enqueuer
	bc       Broadcaster

	ipRequests *limiter
	ipMessages *limiter
}

func NewService(pool *pgxpool.Pool, avail *availability.Repository, bk *bookings.Service, rc *river.Client[pgx.Tx], staff *staffnotify.Enqueuer, bc Broadcaster) *Service {
	return &Service{
		pool: pool, avail: avail, bookings: bk, river: rc, staff: staff, bc: bc,
		ipRequests: newLimiter(5, 15*time.Minute),
		ipMessages: newLimiter(40, 15*time.Minute),
	}
}

func (s *Service) broadcast(tenantID, convID uuid.UUID) {
	if s.bc != nil {
		s.bc.Broadcast(tenantID, fmt.Sprintf(`{"type":"inbox_updated","conversationId":"%s"}`, convID))
	}
}

type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// conv é a conversa carregada da base de dados, já com o cliente.
type conv struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	CustomerID     uuid.UUID
	BookingID      *uuid.UUID
	Kind           string
	Status         string
	Reference      string
	ServiceIDs     []uuid.UUID
	ProfessionalID *uuid.UUID
	PreferredDate  *time.Time
	PreferredPart  string
	StaffUnread    int
	CustomerUnread int
	CustomerName   string
	CustomerPhone  string
	CustomerEmail  string
	Erased         bool
	Blocked        bool
	CreatedAt      time.Time
}

const convColumns = `c.id, c.tenant_id, c.customer_id, c.booking_id, c.kind, c.status, COALESCE(c.reference_code, ''),
	c.service_ids, c.professional_id, c.preferred_date, COALESCE(c.preferred_part, ''), c.staff_unread, c.customer_unread,
	cu.full_name, cu.phone_e164, COALESCE(cu.email, ''), cu.erased_at IS NOT NULL, cu.messaging_blocked, c.created_at`

func scanConv(row pgx.Row) (*conv, error) {
	var c conv
	err := row.Scan(&c.ID, &c.TenantID, &c.CustomerID, &c.BookingID, &c.Kind, &c.Status, &c.Reference,
		&c.ServiceIDs, &c.ProfessionalID, &c.PreferredDate, &c.PreferredPart, &c.StaffUnread, &c.CustomerUnread,
		&c.CustomerName, &c.CustomerPhone, &c.CustomerEmail, &c.Erased, &c.Blocked, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if c.Erased {
		c.CustomerPhone, c.CustomerEmail = "", ""
	}
	return &c, nil
}

func loadConv(ctx context.Context, q queryer, tenantID, id uuid.UUID, forUpdate bool) (*conv, error) {
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE OF c"
	}
	return scanConv(q.QueryRow(ctx, `SELECT `+convColumns+`
		FROM conversations c JOIN customers cu ON cu.tenant_id = c.tenant_id AND cu.id = c.customer_id
		WHERE c.tenant_id = $1 AND c.id = $2`+lock, tenantID, id))
}

func (s *Service) messagesEnabled(ctx context.Context, tenantID uuid.UUID) bool {
	var on bool
	if err := s.pool.QueryRow(ctx, `SELECT messages_enabled FROM tenant_settings WHERE tenant_id = $1`, tenantID).Scan(&on); err != nil {
		return false
	}
	return on
}

// --- Pedidos de horário ---------------------------------------------------------------------------------

type RequestInput struct {
	ServiceIDs     []uuid.UUID `json:"serviceIds"`
	ProfessionalID *uuid.UUID  `json:"professionalId"`
	PreferredDate  string      `json:"preferredDate"` // AAAA-MM-DD, opcional
	PreferredPart  string      `json:"preferredPart"` // morning | afternoon | evening | any
	Note           string      `json:"note"`
	CustomerName   string      `json:"customerName"`
	CustomerPhone  string      `json:"customerPhone"`
	CustomerEmail  string      `json:"customerEmail"`
	Website        string      `json:"website"` // campo-isco: tem de vir vazio
}

type RequestCreated struct {
	ID            uuid.UUID `json:"id"`
	ReferenceCode string    `json:"referenceCode"`
	AccessToken   string    `json:"accessToken"`
}

var (
	weekdays = []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	months   = []string{"", "janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
	parts    = map[string]string{"morning": "de manhã", "afternoon": "à tarde", "evening": "ao fim do dia"}
)

func cleanText(s string, limit int) (string, bool) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > limit {
		return "", false
	}
	for _, r := range s {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

func randomReference() (string, error) {
	code, err := bookings.GenerateReferenceCode()
	if err != nil {
		return "", err
	}
	return "PD-" + strings.TrimPrefix(code, "VG-"), nil
}

// CreateRequest regista um pedido de horário e avisa a equipa. Devolve a referência e o token do cliente.
func (s *Service) CreateRequest(ctx context.Context, tenant *tenants.Tenant, ip string, in RequestInput) (*RequestCreated, error) {
	if strings.TrimSpace(in.Website) != "" {
		// Campo-isco preenchido por robôs: responde como se tivesse corrido bem, sem criar nada.
		return &RequestCreated{ID: uuid.New(), ReferenceCode: "PD-00000000", AccessToken: "x"}, nil
	}
	if !s.messagesEnabled(ctx, tenant.ID) {
		return nil, ErrDisabled
	}
	if !s.ipRequests.allow(ip) {
		return nil, ErrTooMany
	}
	if msg := bookings.ValidateCustomerContact(&in.CustomerName, &in.CustomerPhone, &in.CustomerEmail); msg != "" {
		return nil, invalid("%s", msg)
	}
	if len(in.ServiceIDs) == 0 || len(in.ServiceIDs) > maxServices {
		return nil, invalid("escolhe o que queres marcar")
	}
	note, ok := cleanText(in.Note, maxNote)
	if !ok {
		return nil, invalid("a nota pode ter no máximo %d caracteres", maxNote)
	}
	part := strings.TrimSpace(in.PreferredPart)
	if part == "" {
		part = "any"
	}
	if part != "any" && parts[part] == "" {
		return nil, invalid("altura do dia inválida")
	}
	loc, err := time.LoadLocation(tenant.Timezone)
	if err != nil {
		loc = time.UTC
	}
	var prefDate *time.Time
	if d := strings.TrimSpace(in.PreferredDate); d != "" {
		t, err := time.ParseInLocation("2006-01-02", d, loc)
		if err != nil {
			return nil, invalid("data inválida")
		}
		today := time.Now().In(loc)
		todayStart := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
		if t.Before(todayStart) || t.After(todayStart.AddDate(0, 0, maxBookAhead)) {
			return nil, invalid("escolhe uma data dos próximos %d dias", maxBookAhead)
		}
		prefDate = &t
	}
	if prefDate == nil && part == "any" && note == "" {
		return nil, invalid("diz-nos quando preferes ou escreve uma nota")
	}

	rawToken, tokenHash, err := security.GenerateToken(32)
	if err != nil {
		return nil, err
	}
	ref, err := randomReference()
	if err != nil {
		return nil, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serviços e profissional têm de existir e estar ativos nesta barbearia.
	rows, err := tx.Query(ctx, `SELECT name FROM services WHERE tenant_id = $1 AND is_active AND id = ANY($2) ORDER BY name`, tenant.ID, in.ServiceIDs)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	rows.Close()
	if len(names) != len(in.ServiceIDs) {
		return nil, invalid("serviços inválidos")
	}
	if in.ProfessionalID != nil {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM professionals WHERE tenant_id = $1 AND id = $2 AND is_active`, tenant.ID, *in.ProfessionalID).Scan(&one); err != nil {
			return nil, invalid("profissional inválido")
		}
	}

	var emailPtr *string
	if in.CustomerEmail != "" {
		emailPtr = &in.CustomerEmail
	}
	var customerID uuid.UUID
	var blocked bool
	if err := tx.QueryRow(ctx, `
		INSERT INTO customers (tenant_id, full_name, phone_e164, email)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, phone_e164) DO UPDATE
		SET full_name = EXCLUDED.full_name, email = COALESCE(EXCLUDED.email, customers.email), updated_at = now()
		RETURNING id, messaging_blocked`, tenant.ID, in.CustomerName, in.CustomerPhone, emailPtr).Scan(&customerID, &blocked); err != nil {
		return nil, err
	}
	if blocked {
		return nil, ErrBlocked
	}
	var open, today int
	if err := tx.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE status = 'open'),
		count(*) FILTER (WHERE created_at > now() - interval '24 hours')
		FROM conversations WHERE tenant_id = $1 AND customer_id = $2 AND kind = 'request'`, tenant.ID, customerID).Scan(&open, &today); err != nil {
		return nil, err
	}
	if open >= maxOpenPerPhone || today >= maxRequestsPerDay {
		return nil, ErrTooMany
	}

	var convID uuid.UUID
	var partVal any = part
	var dateVal any
	if prefDate != nil {
		dateVal = prefDate.Format("2006-01-02")
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO conversations (tenant_id, customer_id, kind, reference_code, service_ids, professional_id, preferred_date, preferred_part)
		VALUES ($1, $2, 'request', $3, $4, $5, $6::date, $7) RETURNING id`,
		tenant.ID, customerID, ref, in.ServiceIDs, in.ProfessionalID, dateVal, partVal).Scan(&convID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_tokens (tenant_id, conversation_id, token_hash, expires_at) VALUES ($1, $2, $3, $4)`,
		tenant.ID, convID, tokenHash, time.Now().Add(tokenTTL)); err != nil {
		return nil, err
	}
	body := requestBody(names, prefDate, part, note)
	msgID, err := s.addMessage(ctx, tx, tenant.ID, convID, "customer", nil, "request", body)
	if err != nil {
		return nil, err
	}
	if err := s.staff.MessageEvent(ctx, tx, tenant.ID, convID, msgID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.broadcast(tenant.ID, convID)
	return &RequestCreated{ID: convID, ReferenceCode: ref, AccessToken: rawToken}, nil
}

func requestBody(services []string, date *time.Time, part, note string) string {
	var b strings.Builder
	b.WriteString("Pedido de horário: " + strings.Join(services, " + ") + ".")
	if date != nil {
		b.WriteString(fmt.Sprintf(" Dia preferido: %s, %d de %s.", weekdays[date.Weekday()], date.Day(), months[date.Month()]))
	}
	if p := parts[part]; p != "" {
		b.WriteString(" Altura: " + p + ".")
	}
	if note != "" {
		b.WriteString("\n" + note)
	}
	return b.String()
}

// addMessage grava a mensagem e atualiza os contadores de não lidas da conversa.
func (s *Service) addMessage(ctx context.Context, tx pgx.Tx, tenantID, convID uuid.UUID, sender string, staffUser *uuid.UUID, kind, body string) (uuid.UUID, error) {
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO messages (tenant_id, conversation_id, sender, staff_user_id, kind, body)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, tenantID, convID, sender, staffUser, kind, body).Scan(&id); err != nil {
		return uuid.Nil, err
	}
	staffInc, custInc := 0, 0
	switch sender {
	case "customer":
		staffInc = 1
	case "staff":
		custInc = 1
	}
	if _, err := tx.Exec(ctx, `UPDATE conversations SET last_message_at = now(), staff_unread = staff_unread + $3, customer_unread = customer_unread + $4
		WHERE tenant_id = $1 AND id = $2`, tenantID, convID, staffInc, custInc); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// enqueueCustomerNotice enfileira (na transação) o aviso ao cliente sobre uma mensagem da barbearia.
func (s *Service) enqueueCustomerNotice(ctx context.Context, tx pgx.Tx, tenantID, convID, msgID uuid.UUID) error {
	if s.river == nil {
		return nil
	}
	_, err := s.river.InsertTx(ctx, tx, NotifyCustomerArgs{TenantID: tenantID, ConversationID: convID, MessageID: msgID}, nil)
	return err
}

func tzOf(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
