package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrustLoopbackProxy(t *testing.T) {
	var gotHost, gotAddr string
	h := TrustLoopbackProxy(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotAddr = r.Host, r.RemoteAddr
	}))
	do := func(remote string) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8480/x", nil)
		req.RemoteAddr = remote
		req.Header.Set("X-Forwarded-Host", "barbearia.vaago.online")
		req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	do("127.0.0.1:5555")
	if gotHost != "barbearia.vaago.online" || gotAddr != "203.0.113.9:0" {
		t.Fatalf("loopback devia confiar: %q %q", gotHost, gotAddr)
	}
	do("198.51.100.7:4444")
	if gotHost == "barbearia.vaago.online" || gotAddr != "198.51.100.7:4444" {
		t.Fatalf("cliente externo não pode forjar cabeçalhos: %q %q", gotHost, gotAddr)
	}
}
