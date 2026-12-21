package auth

import (
	"testing"
	"time"
)

func TestLoginLimiterBlocksAfterMaxFailures(t *testing.T) {
	l := newLoginLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		if l.blocked("a") {
			t.Fatalf("bloqueado cedo demais na tentativa %d", i)
		}
		l.fail("a")
	}
	if !l.blocked("a") {
		t.Fatal("esperava bloqueio após 3 falhas")
	}
	if l.blocked("b") {
		t.Fatal("chaves diferentes não devem partilhar o limite")
	}
	l.reset("a")
	if l.blocked("a") {
		t.Fatal("reset deve limpar o bloqueio")
	}
}

func TestLoginLimiterWindowExpires(t *testing.T) {
	l := newLoginLimiter(1, 10*time.Millisecond)
	l.fail("a")
	time.Sleep(20 * time.Millisecond)
	if l.blocked("a") {
		t.Fatal("falhas fora da janela devem expirar")
	}
}
