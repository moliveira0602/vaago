// Package httpmw reúne middlewares HTTP partilhados.
package httpmw

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// Timeout aplica um limite de duração a cada pedido, exceto aos que terminam num dos sufixos de
// "streams": ligações que são longas por natureza (SSE) e que o limite cortaria a meio.
// Os streams têm a sua própria saída: o cliente fecha, o servidor encerra, ou há um heartbeat.
func Timeout(d time.Duration, streamSuffixes ...string) func(http.Handler) http.Handler {
	limited := middleware.Timeout(d)
	return func(next http.Handler) http.Handler {
		withLimit := limited(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, suffix := range streamSuffixes {
				if strings.HasSuffix(r.URL.Path, suffix) {
					next.ServeHTTP(w, r)
					return
				}
			}
			withLimit.ServeHTTP(w, r)
		})
	}
}
