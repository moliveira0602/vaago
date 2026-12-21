package recovery

import (
	"context"
	"errors"
	"log/slog"
)

// Sender envia o SMS com o código. Um fornecedor real (Twilio, Infobip, ...) implementa esta interface.
type Sender interface {
	SendSMS(ctx context.Context, phoneE164, message string) error
}

// LogSender escreve a mensagem no log da API. Só deve ser usado em desenvolvimento.
type LogSender struct{ Logger *slog.Logger }

func (s LogSender) SendSMS(_ context.Context, phoneE164, message string) error {
	s.Logger.Info("SMS de teste (não enviado)", "to", phoneE164, "message", message)
	return nil
}

// UnconfiguredSender é usado quando não há fornecedor: falha sem expor o código.
type UnconfiguredSender struct{}

func (UnconfiguredSender) SendSMS(context.Context, string, string) error {
	return errors.New("fornecedor de SMS não configurado")
}
