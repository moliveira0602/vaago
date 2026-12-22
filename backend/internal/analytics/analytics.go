// Package analytics recolhe métricas de produto first-party, sem dados pessoais.
//
// Princípios: sem cookies nem armazenamento no dispositivo, sem IP, sem identificador de pessoa.
// O flow_id é um UUID aleatório que só existe em memória durante uma visita ao fluxo de marcação.
// Respeita Do Not Track e Global Privacy Control (o evento nem é gravado). Retenção de 90 dias.
package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/tenants"
)

const RetentionDays = 90

// Eventos aceites em cada superfície. Tudo o resto é recusado: o cliente não escolhe campos livres.
var (
	customerEvents = map[string]bool{"booking_step": true, "booking_done": true, "install_shown": true, "install_accepted": true, "install_dismissed": true, "pwa_installed": true, "push_enabled": true}
	platformEvents = map[string]bool{"install_shown": true, "install_accepted": true, "install_dismissed": true, "pwa_installed": true, "push_enabled": true}
	platforms      = map[string]bool{"ios": true, "android": true, "desktop": true, "other": true}
	sources        = map[string]bool{"page": true, "direct": true}
)

type Event struct {
	Name      string
	App       string
	TenantID  *uuid.UUID
	Step      *int
	FlowID    *uuid.UUID
	DurationS *int
	Platform  string
	Source    string
}

type Store struct{ pool *pgxpool.Pool }

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) Record(ctx context.Context, e Event) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO analytics_events (tenant_id, app, name, step, flow_id, duration_s, platform, source)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		e.TenantID, e.App, e.Name, e.Step, e.FlowID, e.DurationS, nullIfEmpty(e.Platform), nullIfEmpty(e.Source))
	return err
}

// RecordPageView conta uma visita à página pública da barbearia (só se existir e estiver ativa).
func (s *Store) RecordPageView(ctx context.Context, slug string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO analytics_events (tenant_id, app, name)
		SELECT id, 'public_page', 'page_view' FROM tenants WHERE slug = $1 AND status = 'active'`, slug)
	return err
}

func (s *Store) Purge(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM analytics_events WHERE occurred_at < $1`, now.AddDate(0, 0, -RetentionDays))
	return tag.RowsAffected(), err
}

// ---- Limite de pedidos por IP (em memória; o IP nunca é guardado nem registado) ----

type limiter struct {
	mu      sync.Mutex
	hits    map[string][]time.Time
	max     int
	window  time.Duration
	lastGC  time.Time
	nowFunc func() time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{hits: map[string][]time.Time{}, max: max, window: window, nowFunc: time.Now}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.nowFunc()
	if now.Sub(l.lastGC) > time.Minute {
		for k, v := range l.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > l.window {
				delete(l.hits, k)
			}
		}
		l.lastGC = now
	}
	cut := now.Add(-l.window)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

type Handler struct {
	store *Store
	lim   *limiter
}

func NewHandler(store *Store) *Handler {
	return &Handler{store: store, lim: newLimiter(120, time.Minute)}
}

type payload struct {
	Name      string `json:"name"`
	App       string `json:"app"`
	Step      *int   `json:"step"`
	FlowID    string `json:"flowId"`
	DurationS *int   `json:"durationS"`
	Platform  string `json:"platform"`
	Source    string `json:"source"`
}

var errInvalid = errors.New("evento inválido")

// build valida o pedido e devolve o evento a gravar. platform=true: superfície sem barbearia (app de gestão).
func build(p payload, tenantID *uuid.UUID, platform bool) (Event, error) {
	e := Event{Name: p.Name, TenantID: tenantID, Platform: p.Platform, Source: p.Source}
	if platform {
		if !platformEvents[p.Name] || p.App != "business" {
			return e, errInvalid
		}
		e.App = "business"
	} else {
		if !customerEvents[p.Name] || tenantID == nil {
			return e, errInvalid
		}
		e.App = "customer"
	}
	if e.Platform != "" && !platforms[e.Platform] {
		return e, errInvalid
	}
	if e.Source != "" && !sources[e.Source] {
		return e, errInvalid
	}
	if p.FlowID != "" {
		id, err := uuid.Parse(p.FlowID)
		if err != nil {
			return e, errInvalid
		}
		e.FlowID = &id
	}
	switch p.Name {
	case "booking_step":
		if p.Step == nil || *p.Step < 1 || *p.Step > 6 || e.FlowID == nil {
			return e, errInvalid
		}
		e.Step = p.Step
	case "booking_done":
		if e.FlowID == nil || p.DurationS == nil || *p.DurationS < 0 || *p.DurationS > 86400 {
			return e, errInvalid
		}
		e.DurationS = p.DurationS
	default:
		// Nos restantes eventos nada mais é guardado: ignora-se qualquer campo a mais.
		e.FlowID, e.Source = nil, ""
	}
	return e, nil
}

func optedOut(r *http.Request) bool {
	return r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1"
}

func (h *Handler) serve(platform bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if optedOut(r) { // quem pediu para não ser medido não é medido
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !h.lim.allow(auth.ClientIP(r)) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "demasiados pedidos", http.StatusTooManyRequests)
			return
		}
		var p payload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&p); err != nil {
			http.Error(w, "pedido inválido", http.StatusBadRequest)
			return
		}
		var tenantID *uuid.UUID
		if !platform {
			if t, ok := tenants.FromContext(r.Context()); ok {
				id := t.ID
				tenantID = &id
			}
		}
		e, err := build(p, tenantID, platform)
		if err != nil {
			http.Error(w, "evento inválido", http.StatusBadRequest)
			return
		}
		if err := h.store.Record(r.Context(), e); err != nil {
			w.WriteHeader(http.StatusNoContent) // a medição nunca deve dar erro visível ao utilizador
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// TenantHandler: eventos da app de marcação (a barbearia vem do domínio, não do pedido).
func (h *Handler) TenantHandler() http.HandlerFunc { return h.serve(false) }

// PlatformHandler: eventos da app de gestão (sem barbearia associada).
func (h *Handler) PlatformHandler() http.HandlerFunc { return h.serve(true) }

// IsBot evita contar robots e pré-visualizações de links como visitas.
func IsBot(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	if ua == "" {
		return true
	}
	for _, s := range []string{"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "whatsapp", "telegram", "curl", "wget", "python", "go-http", "headless", "lighthouse", "monitor", "uptime"} {
		if strings.Contains(ua, s) {
			return true
		}
	}
	return false
}
