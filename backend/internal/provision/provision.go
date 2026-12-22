// Package provision cria o subdomínio e a app de marcações de cada barbearia nova.
//
// A hospedagem (cPanel, sem root) não tem DNS genérico para *.dominio: cada barbearia precisa de um
// subdomínio próprio. Em vez de depender de uma pessoa, um comando idempotente (corre de minuto a minuto
// por cron) procura barbearias sem pasta e cria-a com `uapi`. Repetir é seguro: só age no que falta.
package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Só identificadores seguros chegam à linha de comandos: minúsculas, dígitos e hífens.
var slugRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

func ValidSlug(s string) bool { return slugRe.MatchString(s) }

// Runner executa comandos externos (substituível nos testes).
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

type Config struct {
	DocRoot     string // ex.: /home/utilizador/public_html
	BaseDomain  string // ex.: vaago.online
	CustomerZip string // zip da app do cliente
	Reserved    map[string]bool
}

type Provisioner struct {
	Cfg    Config
	Run    Runner
	Logger *slog.Logger
}

func (p *Provisioner) dir(slug string) string {
	return filepath.Join(p.Cfg.DocRoot, slug+"."+p.Cfg.BaseDomain)
}

// ready diz se a barbearia já tem a app publicada (pasta com index.html).
func (p *Provisioner) ready(slug string) bool {
	_, err := os.Stat(filepath.Join(p.dir(slug), "index.html"))
	return err == nil
}

// Missing devolve, por ordem, os slugs válidos que ainda não têm a app publicada.
func (p *Provisioner) Missing(slugs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range slugs {
		if seen[s] || !ValidSlug(s) || p.Cfg.Reserved[s] {
			continue
		}
		seen[s] = true
		if !p.ready(s) {
			out = append(out, s)
		}
	}
	return out
}

type uapiResult struct {
	Result struct {
		Status int      `json:"status"`
		Errors []string `json:"errors"`
	} `json:"result"`
}

func (p *Provisioner) addSubdomain(ctx context.Context, slug string) error {
	out, err := p.Run.Run(ctx, "uapi", "--output=json", "SubDomain", "addsubdomain",
		"domain="+slug, "rootdomain="+p.Cfg.BaseDomain, "dir=public_html/"+slug+"."+p.Cfg.BaseDomain)
	var res uapiResult
	if jerr := json.Unmarshal(out, &res); jerr != nil {
		if err != nil {
			return fmt.Errorf("uapi: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("resposta do uapi ilegível: %s", strings.TrimSpace(string(out)))
	}
	if res.Result.Status == 1 {
		return nil
	}
	// Se o subdomínio já existe (corrida anterior que não chegou a copiar a app), segue em frente.
	joined := strings.ToLower(strings.Join(res.Result.Errors, " "))
	if strings.Contains(joined, "already exists") || strings.Contains(joined, "já existe") {
		return nil
	}
	return errors.New("uapi recusou: " + strings.Join(res.Result.Errors, "; "))
}

// Provision cria o subdomínio e copia a app do cliente. Devolve o número de barbearias tratadas.
func (p *Provisioner) Provision(ctx context.Context, slugs []string) (int, error) {
	todo := p.Missing(slugs)
	if len(todo) == 0 {
		return 0, nil
	}
	if _, err := os.Stat(p.Cfg.CustomerZip); err != nil {
		return 0, fmt.Errorf("zip da app do cliente em falta (%s): %w", p.Cfg.CustomerZip, err)
	}
	done := 0
	var firstErr error
	for _, slug := range todo {
		if err := p.addSubdomain(ctx, slug); err != nil {
			p.Logger.Error("provisionar: criar subdomínio", "slug", slug, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if out, err := p.Run.Run(ctx, "unzip", "-oq", p.Cfg.CustomerZip, "-d", p.dir(slug)); err != nil {
			p.Logger.Error("provisionar: copiar a app", "slug", slug, "error", err, "output", strings.TrimSpace(string(out)))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		p.Logger.Info("barbearia provisionada", "slug", slug, "host", slug+"."+p.Cfg.BaseDomain)
		done++
	}
	if done > 0 {
		// O certificado só é emitido pelo AutoSSL: pede já uma verificação para encurtar a espera.
		if out, err := p.Run.Run(ctx, "uapi", "--output=json", "SSL", "start_autossl_check"); err != nil {
			p.Logger.Warn("provisionar: AutoSSL", "error", err, "output", strings.TrimSpace(string(out)))
		}
	}
	return done, firstErr
}
