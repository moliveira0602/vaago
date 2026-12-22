package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestIntegrationAnalyticsSummary(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	ck := e.adminCk

	ins := func(name, app string, step *int, flow *uuid.UUID, dur *int, source string) {
		t.Helper()
		var src any
		if source != "" {
			src = source
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO analytics_events (tenant_id, app, name, step, flow_id, duration_s, source) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			e.tenantID, app, name, step, flow, dur, src); err != nil {
			t.Fatal(err)
		}
	}
	n := func(v int) *int { return &v }
	// 3 fluxos: A chega ao fim (vindo da página), B abandona nos dados, C abandona na data.
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	for _, f := range []struct {
		id   uuid.UUID
		upTo int
		src  string
	}{{a, 5, "page"}, {b, 5, ""}, {c, 4, ""}} {
		for s := 1; s <= f.upTo; s++ {
			id := f.id
			ins("booking_step", "customer", n(s), &id, nil, f.src)
		}
	}
	ins("booking_step", "customer", n(2), &a, nil, "page") // voltar atrás não conta duas vezes
	ins("booking_done", "customer", nil, &a, n(100), "page")
	ins("booking_done", "customer", nil, &b, n(200), "")
	ins("install_shown", "customer", nil, nil, nil, "")
	ins("install_accepted", "customer", nil, nil, nil, "")
	ins("pwa_installed", "customer", nil, nil, nil, "")
	ins("push_enabled", "customer", nil, nil, nil, "")
	ins("page_view", "public_page", nil, nil, nil, "")
	ins("page_view", "public_page", nil, nil, nil, "")

	res := e.do(http.MethodGet, "/admin/analytics?days=30&tenant="+e.tenantID.String(), nil, ck)
	if res.Code != http.StatusOK {
		t.Fatalf("resumo: %d %s", res.Code, res.Body.String())
	}
	var out struct {
		Days            int `json:"days"`
		PageViews       int `json:"pageViews"`
		Completed       int `json:"completed"`
		StartedFromPage int `json:"startedFromPage"`
		DoneFromPage    int `json:"completedFromPage"`
		MedianDurationS *int
		Funnel          []struct {
			Step  int `json:"step"`
			Flows int `json:"flows"`
		} `json:"funnel"`
		Install []struct {
			App       string `json:"app"`
			Shown     int    `json:"shown"`
			Accepted  int    `json:"accepted"`
			Installed int    `json:"installed"`
			Push      int    `json:"pushEnabled"`
		} `json:"install"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Days != 30 || out.PageViews != 2 || out.Completed != 2 || out.StartedFromPage != 1 || out.DoneFromPage != 1 {
		t.Fatalf("totais: %+v", out)
	}
	if out.MedianDurationS == nil || *out.MedianDurationS != 150 {
		t.Fatalf("mediana: %v", out.MedianDurationS)
	}
	want := []int{3, 3, 3, 3, 2, 2} // etapas 1..5 e concluída
	if len(out.Funnel) != 6 {
		t.Fatalf("etapas: %+v", out.Funnel)
	}
	for i, st := range out.Funnel {
		if st.Step != i+1 || st.Flows != want[i] {
			t.Errorf("etapa %d: %d fluxos, esperado %d", st.Step, st.Flows, want[i])
		}
	}
	// A etapa 5 foi alcançada por A e B; C ficou na 4.
	if out.Funnel[4].Flows != 2 || out.Funnel[3].Flows != 3 {
		t.Errorf("funil 4→5: %+v", out.Funnel)
	}
	if len(out.Install) != 1 || out.Install[0].App != "customer" || out.Install[0].Shown != 1 || out.Install[0].Accepted != 1 || out.Install[0].Installed != 1 || out.Install[0].Push != 1 {
		t.Fatalf("instalação: %+v", out.Install)
	}

	// Janela: eventos antigos ficam fora dos 7 dias.
	if _, err := e.pool.Exec(ctx, `UPDATE analytics_events SET occurred_at = now() - interval '20 days' WHERE tenant_id = $1 AND name = 'page_view'`, e.tenantID); err != nil {
		t.Fatal(err)
	}
	res = e.do(http.MethodGet, "/admin/analytics?days=7&tenant="+e.tenantID.String(), nil, ck)
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	if out.Days != 7 || out.PageViews != 0 {
		t.Fatalf("janela de 7 dias: %+v", out)
	}
	if res := e.do(http.MethodGet, "/admin/analytics?tenant=nao-e-uuid", nil, ck); res.Code != http.StatusBadRequest {
		t.Fatalf("tenant inválido: %d", res.Code)
	}
	// Valores de dias não suportados caem no padrão de 30.
	res = e.do(http.MethodGet, "/admin/analytics?days=9999", nil, ck)
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	if res.Code != http.StatusOK || out.Days != 30 {
		t.Fatalf("dias inválidos: %d %d", res.Code, out.Days)
	}
	// Só o Superadmin vê as métricas.
	if code := e.status(http.MethodGet, "/admin/analytics", "", e.barberCk); code != http.StatusForbidden && code != http.StatusUnauthorized {
		t.Fatalf("barbeiro não pode ver as métricas: %d", code)
	}
	if code := e.status(http.MethodGet, "/admin/analytics", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("sem sessão: %d", code)
	}
}
