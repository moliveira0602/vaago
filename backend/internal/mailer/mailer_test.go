package mailer

import (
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
