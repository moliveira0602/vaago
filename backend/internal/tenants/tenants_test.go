package tenants

import "testing"

func TestExtractSubdomainSlug(t *testing.T) {
	cases := []struct {
		host       string
		baseDomain string
		want       string
	}{
		{"barbearia-central.dominio.pt", "dominio.pt", "barbearia-central"},
		{"barbearia-central.localhost:3000", "localhost", "barbearia-central"},
		{"app.dominio.pt", "dominio.pt", ""},
		{"admin.dominio.pt", "dominio.pt", ""},
		{"www.dominio.pt", "dominio.pt", ""},
		{"dominio.pt", "dominio.pt", ""},
	}
	for _, tc := range cases {
		got := ExtractSubdomainSlug(tc.host, tc.baseDomain)
		if got != tc.want {
			t.Errorf("ExtractSubdomainSlug(%q, %q) = %q, want %q", tc.host, tc.baseDomain, got, tc.want)
		}
	}
}
