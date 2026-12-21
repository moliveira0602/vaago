package push

import (
	"context"
	"testing"
)

func TestDialPublicPushEndpointRejectsUnsafeTargets(t *testing.T) {
	for _, address := range []string{
		"127.0.0.1:443",
		"10.0.0.1:443",
		"localhost:443",
		"8.8.8.8:8443",
	} {
		if conn, err := dialPublicPushEndpoint(context.Background(), "tcp", address); err == nil {
			_ = conn.Close()
			t.Errorf("destino %s deveria ser rejeitado", address)
		}
	}
}
