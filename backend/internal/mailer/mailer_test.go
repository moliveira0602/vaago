package mailer

import (
	"context"
	"strings"
	"testing"
)

func TestBuildMessage(t *testing.T) {
	m := New(Config{Host: "mail.example.com", User: "envio@vaago.online", Password: "x"})
	msg, err := m.BuildMessage(Message{To: "Cliente <cliente@example.com>", Subject: "Marcação confirmada — Barbearia", Text: "olá", HTML: "<p>olá</p>", ReplyTo: "barbearia@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(msg)
	for _, want := range []string{"From: \"Vaago\" <envio@vaago.online>", "To: \"Cliente\" <cliente@example.com>", "Subject: =?utf-8?q?", "Reply-To: <barbearia@example.com>", "multipart/alternative", "text/plain", "text/html", "@vaago.online>"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q na mensagem:\n%s", want, s)
		}
	}
}

func TestBuildMessageRejectsHeaderInjection(t *testing.T) {
	m := New(Config{Host: "h", User: "a@b.pt", Password: "x"})
	if _, err := m.BuildMessage(Message{To: "a@b.pt\r\nBcc: x@y.pt", Subject: "s", Text: "t", HTML: "h"}); err == nil {
		t.Error("devia rejeitar destinatário com quebra de linha")
	}
	if _, err := m.BuildMessage(Message{To: "a@b.pt", Subject: "assunto\r\nBcc: x@y.pt", Text: "t", HTML: "h"}); err == nil {
		t.Error("devia rejeitar assunto com quebra de linha")
	}
}

func TestEnabled(t *testing.T) {
	if New(Config{}).Enabled() {
		t.Error("sem credenciais não deve estar ativo")
	}
	if !New(Config{Host: "h", User: "u", Password: "p"}).Enabled() {
		t.Error("com credenciais deve estar ativo")
	}
}

func TestRecipientRejection(t *testing.T) {
	// Endereço inválido: recusa definitiva, sem sequer ligar ao servidor.
	m := New(Config{Host: "127.0.0.1", Port: 1, User: "a@b.pt", Password: "x"})
	err := m.Send(context.Background(), Message{To: "isto não é um e-mail", Subject: "x", Text: "x", HTML: "x"})
	if !IsRecipientRejected(err) {
		t.Fatalf("endereço inválido devia ser recusa definitiva: %v", err)
	}
	// Falhas de ligação são temporárias: o job deve ser repetido.
	err = m.Send(context.Background(), Message{To: "ok@example.com", Subject: "x", Text: "x", HTML: "x"})
	if err == nil || IsRecipientRejected(err) {
		t.Fatalf("falha de ligação não é recusa do destinatário: %v", err)
	}
	for code, want := range map[int]bool{550: true, 551: true, 553: true, 501: true, 450: false, 421: false, 535: false, 554: false} {
		if permanentRecipientCode(code) != want {
			t.Errorf("código %d: esperava %v", code, want)
		}
	}
}
