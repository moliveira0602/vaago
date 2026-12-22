package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/vaggo/backend/internal/admin"
	"github.com/vaggo/backend/internal/analytics"
	"github.com/vaggo/backend/internal/auth"
	"github.com/vaggo/backend/internal/availability"
	"github.com/vaggo/backend/internal/bookings"
	"github.com/vaggo/backend/internal/business"
	"github.com/vaggo/backend/internal/catalog"
	"github.com/vaggo/backend/internal/config"
	"github.com/vaggo/backend/internal/database"
	"github.com/vaggo/backend/internal/entitlements"
	"github.com/vaggo/backend/internal/httpmw"
	"github.com/vaggo/backend/internal/inbox"
	"github.com/vaggo/backend/internal/mailer"
	"github.com/vaggo/backend/internal/onboarding"
	"github.com/vaggo/backend/internal/passwordreset"
	"github.com/vaggo/backend/internal/publicpage"
	"github.com/vaggo/backend/internal/push"
	"github.com/vaggo/backend/internal/recovery"
	"github.com/vaggo/backend/internal/security"
	"github.com/vaggo/backend/internal/staffnotify"
	"github.com/vaggo/backend/internal/tenants"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	if cfg.AppEnv == "production" && (!cfg.CookieSecure || cfg.AllowDevTenantHeader) {
		logger.Error("configuração insegura para produção: defina COOKIE_SECURE=true e ALLOW_DEV_TENANT_HEADER=false")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("falha ao ligar ao PostgreSQL", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := database.MigrateRiver(ctx, pool); err != nil {
		logger.Error("falha ao aplicar migrations River", "error", err)
		os.Exit(1)
	}

	riverClient, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		logger.Error("falha ao criar cliente River (insert-only)", "error", err)
		os.Exit(1)
	}

	tenantRepo := tenants.NewRepository(pool)
	authSvc := auth.NewService(pool, cfg.CookieSecure)
	catalogHandler := catalog.NewHandler(pool)
	availRepo := availability.NewRepository(pool)
	pushGateway := push.NewGateway(pool, push.VAPIDConfig{
		Subject:    cfg.VAPIDSubject,
		PublicKey:  cfg.VAPIDPublicKey,
		PrivateKey: cfg.VAPIDPrivateKey,
		KeyVersion: cfg.VAPIDKeyVersion,
	})
	staffEnqueuer := staffnotify.NewEnqueuer(riverClient)
	bookingSvc := bookings.NewService(pool, availRepo, riverClient).WithStaffNotifier(staffEnqueuer)
	sseBroker := business.NewSSEBroker()
	bookingHandler := bookings.NewHandler(bookingSvc, availRepo, sseBroker)
	inboxSvc := inbox.NewService(pool, availRepo, bookingSvc, riverClient, staffEnqueuer, sseBroker)
	inboxHandler := inbox.NewHandler(inboxSvc)
	businessHandler := business.NewHandler(pool, sseBroker).WithInbox(inboxSvc).WithBookings(bookingSvc).WithPublicPages(publicpage.Config{BaseDomain: cfg.PlatformBaseDomain}).WithStaffNotify(staffEnqueuer, pushGateway)
	adminHandler := admin.NewHandler(pool).WithStaffNotifier(staffEnqueuer)
	var smsSender recovery.Sender = recovery.UnconfiguredSender{}
	if cfg.AppEnv == "development" {
		smsSender = recovery.LogSender{Logger: logger}
	}
	recoveryHandler := recovery.NewHandler(pool, smsSender, logger)

	if cfg.AppEnv == "development" {
		ensureDevOwner(ctx, pool, logger)
		ensureDevBarbers(ctx, pool, logger)
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	if cfg.TrustLoopbackProxy {
		r.Use(security.TrustLoopbackProxy)
	} else {
		r.Use(middleware.RealIP)
	}
	r.Use(middleware.Recoverer)
	// 30 s por pedido, exceto o stream SSE da gestão (ligação longa por natureza; tem heartbeat e fecha no encerramento).
	r.Use(httpmw.Timeout(30*time.Second, "/business/events"))
	r.Use(security.SecurityHeadersMiddleware)
	r.Use(corsMiddleware(cfg.CORSAllowedOrigins))

	// Health checks
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.Ping(r.Context()); err != nil {
			http.Error(w, `{"status":"unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
	})

	// Páginas públicas das barbearias (HTML para pessoas e motores de pesquisa), fora de /api/v1.
	analyticsStore := analytics.NewStore(pool)
	analyticsHandler := analytics.NewHandler(analyticsStore)
	pagesHandler := publicpage.NewHandler(pool, publicpage.Config{BaseDomain: cfg.PlatformBaseDomain}, logger).
		WithViewRecorder(func(ctx context.Context, slug string) { _ = analyticsStore.RecordPageView(ctx, slug) }, analytics.IsBot)
	r.Get("/b/{slug}", pagesHandler.PageHandler())
	r.Head("/b/{slug}", pagesHandler.PageHandler())
	r.Get("/b/{slug}/logo", pagesHandler.LogoHandler())
	r.Get("/b/{slug}/qr.png", pagesHandler.QRHandler())
	r.Get("/sitemap.xml", pagesHandler.SitemapHandler())
	r.Head("/sitemap.xml", pagesHandler.SitemapHandler())
	r.Get("/robots.txt", pagesHandler.RobotsHandler())
	r.Head("/robots.txt", pagesHandler.RobotsHandler())

	r.Route("/api/v1", func(r chi.Router) {
		// Preçário: público e sem barbearia (alimenta a landing da Vaago).
		r.Get("/public/plans", entitlements.PublicPlansHandler(pool))
		r.Post("/public/analytics/platform", analyticsHandler.PlatformHandler())
		// Registo autónomo de barbearias (fora do grupo de tenant: ainda não há barbearia). Desligado por defeito.
		signup := onboarding.NewSignup(pool, authSvc, mailer.New(mailer.Config{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, FromName: "Vaago"}), cfg.NotifyEmail, cfg.PlatformBaseDomain, logger)
		r.Get("/public/signup/status", signup.StatusHandler())
		r.Get("/public/signup/available", signup.AvailableHandler())
		r.Post("/public/signup", signup.SignupHandler())
		// Rotas públicas com resolução multi-tenant por Host / subdomínio
		r.Group(func(r chi.Router) {
			r.Use(tenants.TenantMiddleware(tenantRepo, cfg.PlatformBaseDomain, cfg.AllowDevTenantHeader))
			r.Get("/public/tenant", tenants.PublicProfileHandler(tenantRepo))
			r.Get("/public/manifest.webmanifest", tenants.PublicManifestHandler(tenantRepo))
			r.Get("/public/services", catalogHandler.ListPublicServices())
			r.Get("/public/images/cover", tenants.PublicImageHandler(pool, tenants.ImageCover))
			r.Get("/public/images/service/{id}", tenants.PublicImageHandler(pool, tenants.ImageService))
			r.Get("/public/professionals", catalogHandler.ListPublicProfessionals())
			r.Get("/public/availability", bookingHandler.GetPublicAvailability())
			r.Post("/public/bookings", bookingHandler.CreatePublicBooking())
			r.Get("/public/bookings/{reference}", bookingHandler.GetPublicBooking())
			r.Get("/public/bookings/{reference}/availability", bookingHandler.GetRescheduleAvailability())
			r.Post("/public/bookings/{reference}/reschedule", bookingHandler.ReschedulePublicBooking())
			r.Post("/public/bookings/{reference}/cancel", bookingHandler.CancelPublicBooking())
			r.Post("/public/bookings/{reference}/review", bookingHandler.CreatePublicReview())
			r.Post("/public/bookings/{reference}/handoff", pushGateway.CreateHandoffHandler())
			// Pedidos de horário e mensagens com a barbearia (sem conta: referência + token).
			r.Post("/public/requests", inboxHandler.CreateRequestHandler())
			r.Get("/public/conversations/{reference}", inboxHandler.ThreadHandler())
			r.Post("/public/conversations/{reference}/messages", inboxHandler.SendHandler())
			r.Post("/public/conversations/{reference}/quick", inboxHandler.QuickHandler())
			r.Post("/public/conversations/{reference}/read", inboxHandler.ReadHandler())
			r.Post("/public/conversations/{reference}/proposals/{proposalId}/accept", inboxHandler.AcceptHandler())
			r.Post("/public/recovery/request", recoveryHandler.RequestHandler())
			r.Post("/public/recovery/verify", recoveryHandler.VerifyHandler())
			r.Post("/public/handoff/redeem", pushGateway.RedeemHandoffHandler())
			r.Get("/public/push/vapid-key", pushGateway.VAPIDPublicKeyHandler())
			r.Post("/public/push/subscriptions", pushGateway.RegisterSubscriptionHandler())
			r.Post("/public/push/test", pushGateway.SendTestNotificationHandler())
			r.Post("/public/analytics", analyticsHandler.TenantHandler())
		})

		// Autenticação administrativa (Business & Superadmin)
		r.Post("/auth/login", authSvc.LoginHandler())
		resetMail := mailer.New(mailer.Config{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, FromName: "Vaago"})
		resetScheme := "https"
		if !cfg.CookieSecure {
			resetScheme = "http"
		}
		resetHandler := passwordreset.NewHandler(pool, resetMail, resetScheme+"://app."+cfg.PlatformBaseDomain, logger)
		r.Post("/auth/forgot", resetHandler.RequestHandler())
		r.Post("/auth/reset", resetHandler.ConfirmHandler())
		r.Post("/auth/logout", authSvc.LogoutHandler())

		r.Group(func(r chi.Router) {
			r.Use(authSvc.RequireAuth)
			r.Get("/auth/me", authSvc.MeHandler())
			r.Post("/auth/password", authSvc.ChangePasswordHandler())

			// Barber Business PWA
			r.Get("/business/dashboard", businessHandler.DashboardHandler())
			r.Get("/business/agenda", businessHandler.AgendaHandler())
			r.Get("/business/bookings/pending", businessHandler.PendingBookingsHandler())
			r.Get("/business/inbox", businessHandler.InboxListHandler())
			r.Get("/business/inbox/summary", businessHandler.InboxSummaryHandler())
			r.Get("/business/inbox/{id}", businessHandler.InboxThreadHandler())
			r.Post("/business/inbox/{id}/read", businessHandler.InboxReadHandler())
			r.Post("/business/inbox/{id}/messages", businessHandler.InboxSendHandler())
			r.Get("/business/inbox/{id}/slots", businessHandler.InboxSlotsHandler())
			r.Post("/business/inbox/{id}/proposals", businessHandler.InboxProposeHandler())
			r.Post("/business/inbox/{id}/decline", businessHandler.InboxDeclineHandler())
			r.Post("/business/inbox/{id}/block", businessHandler.InboxBlockHandler())
			r.Patch("/business/bookings/{id}/status", businessHandler.UpdateBookingStatusHandler())
			r.Get("/business/customers", businessHandler.CustomersHandler())
			r.Get("/business/customers/{id}/export", businessHandler.ExportCustomerHandler())
			r.Post("/business/customers/{id}/erase", businessHandler.EraseCustomerHandler())
			r.Get("/business/reports", businessHandler.ReportsHandler())
			r.Get("/business/reviews", businessHandler.ReviewsHandler())
			r.Get("/business/branding", businessHandler.GetBrandingHandler())
			r.Get("/business/notifications", businessHandler.GetNotificationsHandler())
			r.Put("/business/notifications/prefs", businessHandler.UpdateNotificationPrefsHandler())
			r.Post("/business/notifications/subscribe", businessHandler.SubscribeNotificationsHandler())
			r.Delete("/business/notifications/subscribe", businessHandler.UnsubscribeNotificationsHandler())
			r.Post("/business/notifications/test", businessHandler.TestNotificationHandler())
			r.Get("/business/onboarding", businessHandler.GetOnboardingHandler())
			r.Post("/business/onboarding/publish", businessHandler.PublishHandler())
			r.Post("/business/onboarding/shared", businessHandler.MarkSharedHandler())
			r.Post("/business/onboarding/dismiss", businessHandler.DismissOnboardingHandler())
			r.Put("/business/establishment", businessHandler.UpdateEstablishmentHandler())
			r.Get("/business/share", businessHandler.GetShareHandler())
			r.Get("/business/share/qr.png", businessHandler.GetShareQRHandler())
			r.Get("/business/settings", businessHandler.GetSettingsHandler())
			r.Get("/business/subscription", businessHandler.GetSubscriptionHandler())
			r.Put("/business/settings", businessHandler.UpdateSettingsHandler())
			r.Get("/business/shop-status", businessHandler.GetShopStatusHandler())
			r.Put("/business/shop-status", businessHandler.UpdateShopStatusHandler())
			r.Put("/business/branding/logo", businessHandler.SetLogoHandler())
			r.Delete("/business/branding/logo", businessHandler.DeleteLogoHandler())
			r.Get("/business/images/cover", businessHandler.CoverHandler())
			r.Put("/business/images/cover", businessHandler.SetImageHandler(tenants.ImageCover))
			r.Delete("/business/images/cover", businessHandler.DeleteImageHandler(tenants.ImageCover))
			r.Put("/business/images/service/{id}", businessHandler.SetImageHandler(tenants.ImageService))
			r.Delete("/business/images/service/{id}", businessHandler.DeleteImageHandler(tenants.ImageService))
			r.Get("/business/events", businessHandler.SSEHandler())
			r.Get("/business/professionals/access", businessHandler.ListProfessionalAccessHandler())
			r.Post("/business/professionals/{id}/access", businessHandler.CreateProfessionalAccessHandler())
			r.Post("/business/professionals", businessHandler.CreateProfessionalHandler())
			r.Put("/business/professionals/{id}", businessHandler.UpdateProfessionalHandler())
			r.Get("/business/services", businessHandler.ListServicesHandler())
			r.Post("/business/services", businessHandler.CreateServiceHandler())
			r.Put("/business/services/{id}", businessHandler.UpdateServiceHandler())
			r.Get("/business/professionals/{id}/schedule", businessHandler.GetScheduleHandler())
			r.Put("/business/professionals/{id}/schedule", businessHandler.SaveScheduleHandler())
			r.Get("/business/professionals/{id}/exceptions", businessHandler.ListScheduleExceptionsHandler())
			r.Post("/business/professionals/{id}/exceptions", businessHandler.CreateScheduleExceptionHandler())
			r.Put("/business/professionals/{id}/exceptions/{exceptionId}", businessHandler.UpdateScheduleExceptionHandler())
			r.Delete("/business/professionals/{id}/exceptions/{exceptionId}", businessHandler.DeleteScheduleExceptionHandler())

			// Superadmin
			r.Group(func(r chi.Router) {
				r.Use(authSvc.RequireSuperadmin)
				r.Get("/admin/health", func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{"superadmin": "ok"})
				})
				r.Get("/admin/overview", adminHandler.OverviewHandler())
				r.Get("/admin/tenants", adminHandler.ListTenantsHandler())
				r.Post("/admin/tenants", adminHandler.CreateTenantHandler())
				r.Get("/admin/tenants/{id}", adminHandler.TenantDetailHandler())
				r.Patch("/admin/tenants/{id}/status", adminHandler.UpdateTenantStatusHandler())
				r.Put("/admin/tenants/{id}/logo", adminHandler.SetTenantLogoHandler())
				r.Delete("/admin/tenants/{id}/logo", adminHandler.DeleteTenantLogoHandler())
				r.Get("/admin/plans", adminHandler.ListPlansHandler())
				r.Put("/admin/plans/{key}", adminHandler.UpdatePlanHandler())
				r.Put("/admin/campaigns/{key}", adminHandler.UpdateCampaignHandler())
				r.Get("/admin/tenants/{id}/subscription", adminHandler.GetTenantSubscriptionHandler())
				r.Put("/admin/tenants/{id}/subscription", adminHandler.SetTenantSubscriptionHandler())
				r.Get("/admin/analytics", adminHandler.AnalyticsHandler())
				r.Get("/admin/flags", adminHandler.ListFlagsHandler())
				r.Post("/admin/flags", adminHandler.CreateFlagHandler())
				r.Put("/admin/flags/{key}", adminHandler.SetFlagHandler())
				r.Get("/admin/audit", adminHandler.AuditHandler())
				r.Delete("/admin/tenants/{id}", adminHandler.DeleteTenantHandler())
				r.Get("/admin/users", adminHandler.ListUsersHandler())
				r.Patch("/admin/users/{id}", adminHandler.SetUserActiveHandler())
				r.Post("/admin/users/{id}/revoke-sessions", adminHandler.RevokeUserSessionsHandler())
				r.Get("/admin/customers", adminHandler.ListCustomersHandler())
				r.Get("/admin/bookings", adminHandler.ListBookingsHandler())
				r.Get("/admin/deliveries", adminHandler.DeliveriesHandler())
			})
		})
	})

	srv := &http.Server{
		Addr:              cfg.BindAddr + ":" + cfg.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("API Go iniciada", "port", cfg.Port, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("erro no servidor HTTP", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("a encerrar API Go...")
	// Os streams SSE nunca ficam inativos: fechá-los primeiro deixa o Shutdown terminar logo, em vez de esperar pelo limite.
	sseBroker.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if _, ok := allowed[origin]; ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Tenant-Slug")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func ensureDevOwner(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) {
	hash, err := security.HashPassword("Barbearia2026!")
	if err != nil {
		return
	}
	var userID string
	err = pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, full_name, is_superadmin)
		VALUES ('owner@barbearia-central.localhost', $1, 'Proprietário Central', true)
		ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
		RETURNING id::text
	`, hash).Scan(&userID)
	if err != nil {
		logger.Warn("dev owner seed ignorado", "error", err)
		return
	}
	_, _ = pool.Exec(ctx, `
		INSERT INTO tenant_memberships (tenant_id, user_id, role)
		SELECT id, $1::uuid, 'owner'::user_role FROM tenants WHERE slug = 'barbearia-central'
		ON CONFLICT (tenant_id, user_id) DO NOTHING
	`, userID)
}

func ensureDevBarbers(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) {
	hash, err := security.HashPassword("Barbeiro2026!")
	if err != nil {
		logger.Warn("dev barber seed ignorado", "error", err)
		return
	}
	accounts := []struct {
		email, name, professionalID string
	}{
		{"joao@barbearia-central.localhost", "João Silva", "33333333-3333-3333-3333-333333333331"},
		{"tiago@barbearia-central.localhost", "Tiago Costa", "33333333-3333-3333-3333-333333333332"},
	}
	for _, account := range accounts {
		var userID string
		err := pool.QueryRow(ctx, `
			INSERT INTO users (email, password_hash, full_name)
			VALUES ($1, $2, $3)
			ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
			RETURNING id::text
		`, account.email, hash, account.name).Scan(&userID)
		if err != nil {
			logger.Warn("dev barber seed ignorado", "email", account.email, "error", err)
			continue
		}
		_, err = pool.Exec(ctx, `
			INSERT INTO tenant_memberships (tenant_id, user_id, role)
			SELECT id, $1::uuid, 'barber'::user_role FROM tenants WHERE slug = 'barbearia-central'
			ON CONFLICT (tenant_id, user_id) DO NOTHING
		`, userID)
		if err != nil {
			logger.Warn("dev barber membership ignorada", "email", account.email, "error", err)
			continue
		}
		_, err = pool.Exec(ctx, `
			UPDATE professionals SET user_id = $1::uuid
			WHERE tenant_id = (SELECT id FROM tenants WHERE slug = 'barbearia-central')
			  AND id = $2::uuid AND (user_id IS NULL OR user_id = $1::uuid)
		`, userID, account.professionalID)
		if err != nil {
			logger.Warn("dev barber professional ignorado", "email", account.email, "error", err)
		}
	}
}
