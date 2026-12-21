package security

import (
	"net"
	"net/http"
	"strings"
)

// TrustLoopbackProxy usa X-Forwarded-Host e X-Forwarded-For (último valor, acrescentado pelo
// nosso proxy) apenas quando o pedido vem de um endereço loopback. Serve o caso em que o Apache
// do próprio servidor encaminha para a API sem preservar o Host. Ligue só com a API a escutar
// em 127.0.0.1, senão qualquer cliente externo poderia forjar estes cabeçalhos.
func TrustLoopbackProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				if fh := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); fh != "" {
					r.Host = fh
				}
				if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
					parts := strings.Split(xff, ",")
					if client := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(client) != nil {
						r.RemoteAddr = net.JoinHostPort(client, "0")
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
