// sendtest envia um email de exemplo (dados fictícios) para validar o SMTP e o aspeto dos emails.
// Uso: sendtest destinatario@exemplo.com   (lê SMTP_* do ambiente)
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/config"
	"github.com/vaggo/backend/internal/mailer"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("uso: sendtest destinatario [--html-only dir]")
		os.Exit(2)
	}
	cfg := config.Load()
	loc, _ := time.LoadLocation("Europe/Lisbon")
	start := time.Date(2026, 12, 29, 10, 30, 0, 0, loc)
	b := bookings.EmailBooking{
		Ref: "VG-EXEMPLO1", Tenant: "Barbearia Central", Slug: "barbearia-central", Professional: "João Silva",
		Customer: "Marta Sousa", Phone: "+351 912 345 678", Email: os.Args[1],
		TenantPhone: "+351 289 000 000", TenantEmail: "geral@barbearia-central.example", Color: "#142C24",
		SiteURL: "https://barbearia-central.vaago.online", StartsAt: start.UTC(), TotalCents: 3000,
		Services: []bookings.EmailService{{Name: "Corte de Cabelo", Minutes: 30, PriceCents: 1500}, {Name: "Barba Completa", Minutes: 30, PriceCents: 1500}},
	}
	s, t, h := bookings.CustomerEmail(b, loc)
	if len(os.Args) >= 4 && os.Args[2] == "--html-only" {
		_ = os.WriteFile(os.Args[3], []byte(h), 0o644)
		fmt.Println("html escrito em", os.Args[3])
		return
	}
	m := mailer.New(mailer.Config{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, FromName: "Vaago"})
	if err := m.Send(context.Background(), mailer.Message{To: os.Args[1], Subject: "[Exemplo] " + s, Text: t, HTML: h, ReplyTo: b.TenantEmail}); err != nil {
		fmt.Println("erro:", err)
		os.Exit(1)
	}
	fmt.Println("enviado:", s)
}
