package bookings

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAttemptLimiter(t *testing.T) {
	l := newAttemptLimiter(3, time.Hour)
	for i := 0; i < 3; i++ {
		if !l.allow("a") {
			t.Fatalf("pedido %d devia ser permitido", i+1)
		}
	}
	if l.allow("a") {
		t.Fatal("o 4.º pedido devia ser bloqueado")
	}
	if !l.allow("b") {
		t.Fatal("outra chave não devia ser afetada")
	}
}

func TestValidateBookingInput(t *testing.T) {
	now := time.Now()
	ok := func() CreateInput {
		return CreateInput{
			ServiceIDs: []uuid.UUID{uuid.New()}, StartsAt: now.Add(48 * time.Hour),
			CustomerName: "Rui Martins", CustomerPhone: "+351912345678", CustomerEmail: "rui@example.com",
		}
	}
	valid := ok()
	if msg := validateBookingInput(&valid, now); msg != "" {
		t.Fatalf("entrada válida recusada: %s", msg)
	}
	cases := map[string]func(*CreateInput){
		"nome curto":      func(c *CreateInput) { c.CustomerName = "A" },
		"nome longo":      func(c *CreateInput) { c.CustomerName = strings.Repeat("a", 121) },
		"nome com CRLF":   func(c *CreateInput) { c.CustomerName = "Rui\r\nBcc: x@y.z" },
		"telemóvel":       func(c *CreateInput) { c.CustomerPhone = "912345678" },
		"e-mail":          func(c *CreateInput) { c.CustomerEmail = "nao-e-email" },
		"e-mail com nome": func(c *CreateInput) { c.CustomerEmail = "Rui <rui@example.com>" },
		"sem serviços":    func(c *CreateInput) { c.ServiceIDs = nil },
		"demasiados serv": func(c *CreateInput) {
			c.ServiceIDs = make([]uuid.UUID, 11)
		},
		"no passado":      func(c *CreateInput) { c.StartsAt = now.Add(-time.Hour) },
		"muito no futuro": func(c *CreateInput) { c.StartsAt = now.AddDate(0, 0, 400) },
	}
	for name, mutate := range cases {
		in := ok()
		mutate(&in)
		if msg := validateBookingInput(&in, now); msg == "" {
			t.Errorf("%s: devia ser recusado", name)
		}
	}
	empty := ok()
	empty.CustomerEmail = ""
	if msg := validateBookingInput(&empty, now); msg != "" {
		t.Errorf("e-mail vazio deve ser aceite: %s", msg)
	}
}
