package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/vaggo/backend/internal/analytics"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/config"
	"github.com/vaggo/backend/internal/database"
	"github.com/vaggo/backend/internal/inbox"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/staffnotify"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("worker: falha ao ligar ao PostgreSQL", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := database.MigrateRiver(ctx, pool); err != nil {
		logger.Error("worker: falha ao aplicar migrations River", "error", err)
		os.Exit(1)
	}

	gateway := push.NewGateway(pool, push.VAPIDConfig{
		Subject:    cfg.VAPIDSubject,
		PublicKey:  cfg.VAPIDPublicKey,
		PrivateKey: cfg.VAPIDPrivateKey,
		KeyVersion: cfg.VAPIDKeyVersion,
	})

	workers := river.NewWorkers()
	mail := mailer.New(mailer.Config{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, FromName: "Vaago"})
	if !mail.Enabled() {
		logger.Info("SMTP não configurado: os emails de marcação estão desativados")
	}
	river.AddWorker(workers, &bookings.BookingConfirmationWorker{Pool: pool, Gateway: gateway, Logger: logger, Mailer: mail, NotifyEmail: cfg.NotifyEmail, BaseDomain: cfg.PlatformBaseDomain})
	river.AddWorker(workers, &bookings.BookingReminderWorker{Pool: pool, Gateway: gateway, Logger: logger, Mailer: mail, BaseDomain: cfg.PlatformBaseDomain})

	// Avisos à equipa (nova marcação, cancelamento, reagendamento, horários, subscrição) e fim do período experimental.
	staffNotifier := &staffnotify.Notifier{
		D:            &staffnotify.Deliverer{Pool: pool, Push: gateway, Mail: mail, Logger: logger},
		BaseDomain:   cfg.PlatformBaseDomain,
		SupportEmail: cfg.SupportEmail,
	}
	river.AddWorker(workers, &staffnotify.BookingEventWorker{N: staffNotifier})
	river.AddWorker(workers, &staffnotify.MessageEventWorker{N: staffNotifier})
	river.AddWorker(workers, &inbox.NotifyCustomerWorker{N: &inbox.Notifier{Pool: pool, Push: gateway, Mail: mail, Logger: logger, BaseDomain: cfg.PlatformBaseDomain}})
	river.AddWorker(workers, &staffnotify.DirectWorker{N: staffNotifier})
	river.AddWorker(workers, &staffnotify.TrialCheckWorker{N: staffNotifier})
	river.AddWorker(workers, &analytics.PurgeWorker{Store: analytics.NewStore(pool), Logger: logger})

	riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 20},
		},
		Workers:      workers,
		PeriodicJobs: append(staffnotify.PeriodicJobs(), analytics.PeriodicJobs()...),
	})
	if err != nil {
		logger.Error("worker: falha ao inicializar cliente River", "error", err)
		os.Exit(1)
	}

	if err := riverClient.Start(ctx); err != nil {
		logger.Error("worker: falha ao arrancar River", "error", err)
		os.Exit(1)
	}

	logger.Info("Worker River iniciado")
	<-ctx.Done()
	logger.Info("a encerrar Worker River...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := riverClient.Stop(shutdownCtx); err != nil {
		logger.Error("worker: erro no graceful shutdown", "error", err)
	}
}
