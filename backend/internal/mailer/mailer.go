// Package mailer envia email transacional por SMTP (biblioteca padrão, sem dependências).
package mailer

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

type Config struct {
	Host     string // ex.: mail.vaago.online
	Port     int    // 465 (TLS implícito) ou 587 (STARTTLS)
	User     string
	Password string
	From     string // endereço do remetente; por omissão, User
	FromName string // ex.: Vaago
}

type Mailer struct{ cfg Config }

func New(cfg Config) *Mailer {
	if cfg.From == "" {
		cfg.From = cfg.User
	}
	if cfg.FromName == "" {
		cfg.FromName = "Vaago"
	}
	if cfg.Port == 0 {
		cfg.Port = 465
	}
	return &Mailer{cfg: cfg}
}

// Enabled indica se há credenciais SMTP configuradas.
func (m *Mailer) Enabled() bool {
	return m != nil && m.cfg.Host != "" && m.cfg.User != "" && m.cfg.Password != ""
}

func cleanHeader(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("cabeçalho de email inválido")
	}
	return strings.TrimSpace(v), nil
}

// Message é um email a enviar.
type Message struct {
	To, Subject, Text, HTML string
	ReplyTo                 string // opcional
}

// BuildMessage monta a mensagem MIME (multipart/alternative: texto + HTML).
func (m *Mailer) BuildMessage(msg Message) ([]byte, error) {
	to, subject, text, html := msg.To, msg.Subject, msg.Text, msg.HTML
	toClean, err := cleanHeader(to)
	if err != nil {
		return nil, err
	}
	addr, err := mail.ParseAddress(toClean)
	if err != nil {
		return nil, fmt.Errorf("destinatário inválido: %w", err)
	}
	subj, err := cleanHeader(subject)
	if err != nil {
		return nil, err
	}
	rb := make([]byte, 12)
	_, _ = rand.Read(rb)
	boundary := "vaago-" + hex.EncodeToString(rb)
	domain := "vaago.online"
	if i := strings.LastIndex(m.cfg.From, "@"); i >= 0 {
		domain = m.cfg.From[i+1:]
	}
	from := mail.Address{Name: m.cfg.FromName, Address: m.cfg.From}

	var b strings.Builder
	b.WriteString("From: " + from.String() + "\r\n")
	b.WriteString("To: " + addr.String() + "\r\n")
	if rt, err := cleanHeader(msg.ReplyTo); err == nil && rt != "" {
		if ra, err := mail.ParseAddress(rt); err == nil {
			b.WriteString("Reply-To: " + ra.String() + "\r\n")
		}
	}
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subj) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: <" + hex.EncodeToString(rb) + "@" + domain + ">\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=" + boundary + "\r\n\r\n")
	part := func(ctype, body string) {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString("Content-Type: " + ctype + "; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n") + "\r\n")
	}
	part("text/plain", text)
	part("text/html", html)
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String()), nil
}

// RecipientError indica que o servidor recusou o destinatário de forma definitiva (ex.: 550, caixa ou domínio
// inexistente) ou que o endereço é inválido. Repetir o envio nunca resolve, por isso quem chama não deve tentar de novo.
type RecipientError struct{ Err error }

func (e *RecipientError) Error() string { return "destinatário recusado: " + e.Err.Error() }
func (e *RecipientError) Unwrap() error { return e.Err }

// IsRecipientRejected diz se o erro é uma recusa definitiva do destinatário.
func IsRecipientRejected(err error) bool {
	var re *RecipientError
	return errors.As(err, &re)
}

// permanentRecipientCode: recusas 5xx do RCPT TO que dizem respeito ao destinatário.
// 550/551/553 (caixa inexistente, não local, nome inválido) e 501/510/511 (sintaxe/endereço inválido).
func permanentRecipientCode(code int) bool {
	switch code {
	case 501, 510, 511, 550, 551, 553:
		return true
	}
	return false
}

// Send envia a mensagem a um destinatário.
func (m *Mailer) Send(ctx context.Context, msgIn Message) error {
	if !m.Enabled() {
		return errors.New("SMTP não configurado")
	}
	// Um endereço inválido nunca passa a ser válido: é uma recusa definitiva, e não um erro a repetir.
	rcpt, perr := mail.ParseAddress(strings.TrimSpace(msgIn.To))
	if perr != nil || rcpt == nil {
		return &RecipientError{Err: fmt.Errorf("endereço inválido: %q", msgIn.To)}
	}
	msg, err := m.BuildMessage(msgIn)
	if err != nil {
		return err
	}

	d := &net.Dialer{Timeout: 15 * time.Second}
	addr := net.JoinHostPort(m.cfg.Host, fmt.Sprint(m.cfg.Port))
	tlsCfg := &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	if m.cfg.Port == 465 {
		conn, err = tls.DialWithDialer(d, "tcp", addr, tlsCfg)
	} else {
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("ligação SMTP: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return fmt.Errorf("cliente SMTP: %w", err)
	}
	defer c.Close()
	if m.cfg.Port != 465 {
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if err := c.Auth(smtp.PlainAuth("", m.cfg.User, m.cfg.Password, m.cfg.Host)); err != nil {
		return fmt.Errorf("autenticação SMTP: %w", err)
	}
	if err := c.Mail(m.cfg.From); err != nil {
		return err
	}
	if err := c.Rcpt(rcpt.Address); err != nil {
		var te *textproto.Error
		if errors.As(err, &te) && permanentRecipientCode(te.Code) {
			return &RecipientError{Err: err}
		}
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
