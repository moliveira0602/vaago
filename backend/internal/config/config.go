package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	AppEnv               string
	Port                 string
	DatabaseURL          string
	SessionSecret        string
	CookieSecure         bool
	AllowDevTenantHeader bool
	BindAddr             string
	DemoMode             bool
	DemoTenantSlug       string
	TrustLoopbackProxy   bool
	CORSAllowedOrigins   []string
	PlatformBaseDomain   string
	VAPIDSubject         string
	VAPIDPublicKey       string
	VAPIDPrivateKey      string
	VAPIDKeyVersion      int
	SMTPHost             string
	SMTPPort             int
	SMTPUser             string
	SMTPPassword         string
	SMTPFrom             string
	NotifyEmail          string
	SupportEmail         string // opcional: endereço de ajuda mostrado nos e-mails à equipa
}

func Load() Config {
	originsRaw := getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://localhost:3001,http://localhost:3002")
	var origins []string
	for _, o := range strings.Split(originsRaw, ",") {
		trimmed := strings.TrimSpace(o)
		if trimmed != "" {
			origins = append(origins, trimmed)
		}
	}

	return Config{
		AppEnv:               getEnv("APP_ENV", "development"),
		Port:                 getEnv("API_PORT", "8080"),
		BindAddr:             getEnv("API_BIND", ""),
		DemoMode:             getEnv("DEMO_MODE", "false") == "true",
		DemoTenantSlug:       getEnv("DEMO_TENANT_SLUG", "barbearia-central"),
		TrustLoopbackProxy:   getEnv("TRUST_LOOPBACK_PROXY", "false") == "true",
		DatabaseURL:          getEnv("DATABASE_URL", "postgres://vaggo:vaggo_dev_password_change_me@localhost:5432/vaggo?sslmode=disable"),
		SessionSecret:        getEnv("SESSION_SECRET", ""),
		CookieSecure:         getEnv("COOKIE_SECURE", "false") == "true",
		AllowDevTenantHeader: getEnv("ALLOW_DEV_TENANT_HEADER", "true") == "true",
		CORSAllowedOrigins:   origins,
		PlatformBaseDomain:   getEnv("PLATFORM_BASE_DOMAIN", "localhost"),
		VAPIDSubject:         getEnv("VAPID_SUBJECT", ""),
		VAPIDPublicKey:       getEnv("VAPID_PUBLIC_KEY", ""),
		VAPIDPrivateKey:      getEnv("VAPID_PRIVATE_KEY", ""),
		VAPIDKeyVersion:      1,
		SMTPHost:             getEnv("SMTP_HOST", ""),
		SMTPPort:             getEnvInt("SMTP_PORT", 465),
		SMTPUser:             getEnv("SMTP_USER", ""),
		SMTPPassword:         getEnv("SMTP_PASSWORD", ""),
		SMTPFrom:             getEnv("SMTP_FROM", ""),
		NotifyEmail:          getEnv("NOTIFY_EMAIL", ""),
		SupportEmail:         getEnv("SUPPORT_EMAIL", ""),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}
