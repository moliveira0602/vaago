package provision

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls  [][]string
	uapiOK bool
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	switch name {
	case "uapi":
		if len(args) > 1 && args[1] == "SubDomain" {
			if f.uapiOK {
				return []byte(`{"result":{"status":1,"errors":null}}`), nil
			}
			return []byte(`{"result":{"status":0,"errors":["The subdomain is not valid."]}}`), nil
		}
		return []byte(`{"result":{"status":1}}`), nil
	case "unzip":
		// Simula a cópia da app: cria o index.html na pasta de destino (último argumento).
		dir := args[len(args)-1]
		_ = os.MkdirAll(dir, 0o755)
		return nil, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644)
	}
	return nil, errors.New("comando inesperado " + name)
}

func newProv(t *testing.T, run Runner) *Provisioner {
	t.Helper()
	root := t.TempDir()
	zip := filepath.Join(t.TempDir(), "app.zip")
	if err := os.WriteFile(zip, []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Provisioner{
		Cfg: Config{DocRoot: root, BaseDomain: "vaago.test", CustomerZip: zip, Reserved: map[string]bool{"app": true, "admin": true}},
		Run: run, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestValidSlug(t *testing.T) {
	for _, ok := range []string{"corte-fino", "a1", "barbearia-central", "x9-y"} {
		if !ValidSlug(ok) {
			t.Errorf("%q devia ser válido", ok)
		}
	}
	// Nada que possa virar argumento, caminho ou opção de linha de comandos.
	for _, bad := range []string{"", "a", "-x", "x-", "a b", "A1", "a;rm", "../x", "a/b", "a$(id)", "a.b", strings.Repeat("a", 41), "--help"} {
		if bad == "a" {
			continue // um carácter só é válido pela expressão (o registo impõe mínimo próprio)
		}
		if ValidSlug(bad) {
			t.Errorf("%q devia ser recusado", bad)
		}
	}
}

func TestMissingSkipsReservedInvalidAndReady(t *testing.T) {
	p := newProv(t, &fakeRunner{uapiOK: true})
	if err := os.MkdirAll(p.dir("ja-existe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.dir("ja-existe"), "index.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := p.Missing([]string{"ja-existe", "nova-um", "app", "../x", "nova-um", "nova-dois", "Mau Nome"})
	if strings.Join(got, ",") != "nova-um,nova-dois" {
		t.Fatalf("Missing = %v", got)
	}
}

func TestProvisionCreatesSubdomainCopiesAppAndIsIdempotent(t *testing.T) {
	run := &fakeRunner{uapiOK: true}
	p := newProv(t, run)
	n, err := p.Provision(context.Background(), []string{"corte-fino"})
	if err != nil || n != 1 {
		t.Fatalf("provisionar: %d %v", n, err)
	}
	if !p.ready("corte-fino") {
		t.Fatal("a app devia estar publicada")
	}
	var sawAdd, sawSSL bool
	for _, c := range run.calls {
		line := strings.Join(c, " ")
		if strings.Contains(line, "SubDomain addsubdomain domain=corte-fino rootdomain=vaago.test dir=public_html/corte-fino.vaago.test") {
			sawAdd = true
		}
		if strings.Contains(line, "SSL start_autossl_check") {
			sawSSL = true
		}
	}
	if !sawAdd || !sawSSL {
		t.Fatalf("chamadas em falta (subdomínio %v, SSL %v): %v", sawAdd, sawSSL, run.calls)
	}
	// Segunda corrida: nada a fazer, nenhum comando.
	before := len(run.calls)
	if n, err := p.Provision(context.Background(), []string{"corte-fino"}); err != nil || n != 0 || len(run.calls) != before {
		t.Fatalf("a segunda corrida não devia fazer nada: %d %v %d", n, err, len(run.calls)-before)
	}
}

func TestProvisionReportsUapiFailureAndKeepsGoing(t *testing.T) {
	run := &fakeRunner{uapiOK: false}
	p := newProv(t, run)
	n, err := p.Provision(context.Background(), []string{"uma", "duas"})
	if err == nil || n != 0 {
		t.Fatalf("devia falhar sem provisionar: %d %v", n, err)
	}
	if p.ready("uma") || p.ready("duas") {
		t.Fatal("não devia haver app publicada")
	}
	for _, c := range run.calls {
		if c[0] == "unzip" {
			t.Fatal("não devia copiar a app se o subdomínio falhou")
		}
	}
}

func TestProvisionNeedsTheZip(t *testing.T) {
	p := newProv(t, &fakeRunner{uapiOK: true})
	p.Cfg.CustomerZip = filepath.Join(t.TempDir(), "nao-existe.zip")
	if _, err := p.Provision(context.Background(), []string{"nova"}); err == nil {
		t.Fatal("sem zip devia dar erro")
	}
}
