package business

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// sseServer monta um servidor com o stream SSE (sem autenticação: ela é testada à parte) e devolve
// um canal que fecha quando o handler termina.
func sseServer(t *testing.T, broker *SSEBroker, tenant uuid.UUID, heartbeat time.Duration) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	finished := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := broker.Subscribe(tenant)
		defer broker.Unsubscribe(tenant, ch)
		defer func() { finished <- struct{}{} }()
		streamEvents(w, r, ch, broker.done, heartbeat)
	}))
	t.Cleanup(srv.Close)
	return srv, finished
}

func readUntil(t *testing.T, r *bufio.Reader, want string, within time.Duration) {
	t.Helper()
	found := make(chan bool, 1)
	go func() {
		for {
			line, err := r.ReadString('\n')
			if strings.Contains(line, want) {
				found <- true
				return
			}
			if err != nil {
				found <- false
				return
			}
		}
	}()
	select {
	case ok := <-found:
		if !ok {
			t.Fatalf("o stream terminou sem enviar %q", want)
		}
	case <-time.After(within):
		t.Fatalf("não chegou %q em %v", want, within)
	}
}

func TestSSEStreamHeadersHeartbeatAndEvents(t *testing.T) {
	broker, tenant := NewSSEBroker(), uuid.New()
	srv, _ := sseServer(t, broker, tenant, 40*time.Millisecond)
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type: %q", ct)
	}
	if res.Header.Get("X-Accel-Buffering") != "no" || !strings.Contains(res.Header.Get("Cache-Control"), "no-transform") {
		t.Fatalf("cabeçalhos anti-buffer em falta: %v", res.Header)
	}
	r := bufio.NewReader(res.Body)
	readUntil(t, r, "retry: 5000", time.Second)
	readUntil(t, r, `"connected"`, time.Second)
	readUntil(t, r, ": ping", time.Second) // heartbeat sem eventos
	broker.Broadcast(tenant, `{"type":"booking_created"}`)
	readUntil(t, r, `booking_created`, time.Second)
	broker.Broadcast(uuid.New(), `{"type":"de_outra_barbearia"}`) // outra barbearia não chega aqui
	broker.Broadcast(tenant, `{"type":"seguinte"}`)
	readUntil(t, r, `seguinte`, time.Second)
}

func TestSSEClientDisconnectReleasesHandler(t *testing.T) {
	broker, tenant := NewSSEBroker(), uuid.New()
	srv, finished := sseServer(t, broker, tenant, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readUntil(t, bufio.NewReader(res.Body), `"connected"`, time.Second)
	cancel()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("o handler não terminou depois de o cliente sair")
	}
	broker.mu.RLock()
	defer broker.mu.RUnlock()
	if n := len(broker.clients[tenant]); n != 0 {
		t.Fatalf("subscrição por libertar: %d", n)
	}
}

func TestSSEBrokerCloseEndsStreamsAndLetsShutdownFinish(t *testing.T) {
	run := func(closeBroker bool) (time.Duration, error) {
		broker, tenant := NewSSEBroker(), uuid.New()
		srv, finished := sseServer(t, broker, tenant, time.Hour)
		res, err := http.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		readUntil(t, bufio.NewReader(res.Body), `"connected"`, time.Second)

		start := time.Now()
		if closeBroker {
			broker.Close()
			broker.Close() // idempotente
		}
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		err = srv.Config.Shutdown(ctx)
		if closeBroker {
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("o stream não terminou ao fechar o broker")
			}
		}
		return time.Since(start), err
	}
	// Sem fechar o broker, o Shutdown fica preso no stream até ao limite: era isto que mantinha a API antiga viva nos deploys.
	if _, err := run(false); err == nil {
		t.Fatal("sem Close, o Shutdown devia ficar preso à ligação SSE")
	}
	if took, err := run(true); err != nil || took > 200*time.Millisecond {
		t.Fatalf("com Close, o Shutdown devia terminar de imediato: %v em %v", err, took)
	}
}

func TestSSEBroadcastNeverBlocksOnSlowClient(t *testing.T) {
	broker, tenant := NewSSEBroker(), uuid.New()
	_ = broker.Subscribe(tenant) // cliente que nunca lê
	done := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ {
			broker.Broadcast(tenant, "x")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("o Broadcast ficou preso num cliente lento")
	}
}

func TestSSESubscribeAfterCloseEndsImmediately(t *testing.T) {
	broker, tenant := NewSSEBroker(), uuid.New()
	broker.Close()
	srv, finished := sseServer(t, broker, tenant, time.Hour)
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("um stream aberto depois do encerramento devia terminar logo")
	}
}
