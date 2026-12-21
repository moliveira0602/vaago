package bookings

import (
	"sync"
	"time"
)

// attemptLimiter limita pedidos por chave numa janela deslizante, em memória.
// Protege uma instância; com várias réplicas o limite é por réplica.
type attemptLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
	calls  int
}

func newAttemptLimiter(max int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{hits: make(map[string][]time.Time), max: max, window: window}
}

// allow regista o pedido e indica se ainda está dentro do limite.
func (l *attemptLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.calls++
	if l.calls%512 == 0 { // limpeza periódica para a memória não crescer sem fim
		for k, v := range l.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) >= l.window {
				delete(l.hits, k)
			}
		}
	}
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}
