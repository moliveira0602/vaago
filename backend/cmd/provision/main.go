// Comando provision: cria o subdomínio e a app de marcações das barbearias novas (idempotente).
// Uso (cron, de minuto a minuto): provision -docroot ~/public_html -domain vaago.online -zip ~/vaggo/releases/vaggo-customer.zip
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vaggo/backend/internal/provision"
)

func main() {
	docroot := flag.String("docroot", "", "pasta public_html")
	domain := flag.String("domain", "", "domínio base, p.ex. vaago.online")
	zip := flag.String("zip", "", "zip da app do cliente")
	dry := flag.Bool("dry-run", false, "só mostra o que faria")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if *docroot == "" || *domain == "" || *zip == "" || os.Getenv("DATABASE_URL") == "" {
		logger.Error("faltam -docroot, -domain, -zip ou DATABASE_URL")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		logger.Error("base de dados", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `SELECT slug FROM tenants WHERE status IN ('onboarding', 'active') ORDER BY created_at`)
	if err != nil {
		logger.Error("listar barbearias", "error", err)
		os.Exit(1)
	}
	var slugs []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			logger.Error("ler barbearia", "error", err)
			os.Exit(1)
		}
		slugs = append(slugs, strings.ToLower(s))
	}
	rows.Close()
	p := &provision.Provisioner{
		Cfg: provision.Config{
			DocRoot: *docroot, BaseDomain: *domain, CustomerZip: *zip,
			Reserved: map[string]bool{"app": true, "admin": true, "www": true, "api": true, "mail": true},
		},
		Run: provision.ExecRunner{}, Logger: logger,
	}
	if *dry {
		for _, s := range p.Missing(slugs) {
			logger.Info("faltaria provisionar", "slug", s)
		}
		return
	}
	if _, err := p.Provision(ctx, slugs); err != nil {
		os.Exit(1)
	}
}
