package httpmw

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTimeoutCutsNormalRequestsButNotStreams(t *testing.T) {
	const limit = 80 * time.Millisecond
	h := Timeout(limit, "/business/events")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			// cortado pelo limite
		case <-time.After(4 * limit):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("terminou"))
		}
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()

	// Pedido normal: o contexto é cancelado ao fim do limite (o handler vê-o) e a resposta é 504.
	start := time.Now()
	res, err := http.Get(srv.URL + "/business/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusGatewayTimeout || time.Since(start) > 3*limit {
		t.Fatalf("pedido normal devia ser cortado ao fim de %v: %d em %v", limit, res.StatusCode, time.Since(start))
	}

	// Stream: vive para lá do limite e chega ao fim por si.
	start = time.Now()
	res, err = http.Get(srv.URL + "/api/v1/business/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line, _ := bufio.NewReader(res.Body).ReadString('\n')
	if res.StatusCode != http.StatusOK || !strings.Contains(line, "terminou") || time.Since(start) < 3*limit {
		t.Fatalf("o stream foi cortado pelo limite: %d %q em %v", res.StatusCode, line, time.Since(start))
	}
}

func TestTimeoutKeepsRequestContext(t *testing.T) {
	var got context.Context
	h := Timeout(time.Second, "/x")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Context() }))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/y", nil))
	if _, has := got.Deadline(); !has {
		t.Fatal("pedido normal sem limite de tempo")
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))
	if _, has := got.Deadline(); has {
		t.Fatal("o stream não devia ter limite de tempo")
	}
}
