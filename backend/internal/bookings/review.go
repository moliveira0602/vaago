package bookings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/tenants"
)

var (
	ErrNotReviewable = errors.New("só é possível avaliar uma marcação concluída")
	ErrAlreadyReview = errors.New("esta marcação já foi avaliada")
)

type ReviewInput struct {
	Token   string `json:"token"`
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

type ReviewView struct {
	Rating    int       `json:"rating"`
	Comment   string    `json:"comment,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// createReview guarda a avaliação de uma marcação concluída. O acesso é validado pelo token da marcação.
func (s *Service) createReview(ctx context.Context, t *tenants.Tenant, refCode string, in ReviewInput) error {
	if in.Rating < 1 || in.Rating > 5 {
		return errors.New("a nota deve ser de 1 a 5")
	}
	comment := strings.TrimSpace(in.Comment)
	if utf8.RuneCountInString(comment) > 500 {
		return errors.New("o comentário não pode ter mais de 500 caracteres")
	}
	var status string
	var bookingID, customerID, professionalID uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT b.status::text, b.id, b.customer_id, b.professional_id
		FROM bookings b
		JOIN booking_access_tokens bat ON bat.tenant_id = b.tenant_id AND bat.booking_id = b.id
		WHERE b.tenant_id = $1 AND b.reference_code = $2
		  AND bat.token_hash = $3 AND bat.revoked_at IS NULL AND bat.expires_at > now()
	`, t.ID, refCode, security.HashToken(in.Token)).Scan(&status, &bookingID, &customerID, &professionalID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBookingNotFound
		}
		return err
	}
	if status != "completed" {
		return ErrNotReviewable
	}
	var c any
	if comment != "" {
		c = comment
	}
	ct, err := s.pool.Exec(ctx, `
		INSERT INTO reviews (tenant_id, booking_id, customer_id, professional_id, rating, comment)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, booking_id) DO NOTHING
	`, t.ID, bookingID, customerID, professionalID, in.Rating, c)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrAlreadyReview
	}
	return nil
}

// reviewFor devolve a avaliação já feita a uma marcação (ou nil).
func (s *Service) reviewFor(ctx context.Context, tenantID, bookingID uuid.UUID) *ReviewView {
	var v ReviewView
	var comment *string
	err := s.pool.QueryRow(ctx, `SELECT rating, comment, created_at FROM reviews WHERE tenant_id = $1 AND booking_id = $2`, tenantID, bookingID).Scan(&v.Rating, &comment, &v.CreatedAt)
	if err != nil {
		return nil
	}
	if comment != nil {
		v.Comment = *comment
	}
	return &v
}

func (h *Handler) CreatePublicReview() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenants.FromContext(r.Context())
		if !ok {
			http.Error(w, `{"error":"estabelecimento não resolvido"}`, http.StatusBadRequest)
			return
		}
		var in ReviewInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil || strings.TrimSpace(in.Token) == "" {
			http.Error(w, `{"error":"payload inválido"}`, http.StatusBadRequest)
			return
		}
		switch err := h.svc.createReview(r.Context(), t, chi.URLParam(r, "reference"), in); {
		case err == nil:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case errors.Is(err, ErrBookingNotFound):
			http.Error(w, `{"error":"marcação não encontrada ou token inválido"}`, http.StatusNotFound)
		case errors.Is(err, ErrNotReviewable), errors.Is(err, ErrAlreadyReview):
			http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusConflict)
		default:
			if strings.HasPrefix(err.Error(), "a nota") || strings.HasPrefix(err.Error(), "o comentário") {
				http.Error(w, `{"error":"`+err.Error()+`"}`, http.StatusBadRequest)
				return
			}
			http.Error(w, `{"error":"erro ao guardar avaliação"}`, http.StatusInternalServerError)
		}
	}
}
