package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Authentication has both a per-address attempt budget and a per-process
// budget. Host-level rate limiting can enforce a shared budget across replicas.
type authBudget struct {
	mu        sync.Mutex
	start     time.Time
	total     int
	byAddress map[string]int
}

func (b *authBudget) take(address string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Sub(b.start) >= time.Minute {
		b.start = now
		b.total = 0
		b.byAddress = make(map[string]int)
	}
	if b.byAddress[address] >= 20 || b.total >= 100 {
		return false
	}
	b.byAddress[address]++
	b.total++
	return true
}
func (s *Server) limitedAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			addr = r.RemoteAddr
		}
		if !s.authAttempts.take(addr, time.Now()) {
			w.Header().Set("Retry-After", "60")
			problem(w, r, 429, "authentication attempt limit reached")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) expensive(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case s.heavySlots <- struct{}{}:
			defer func() { <-s.heavySlots }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "2")
			problem(w, r, 429, "historical query capacity reached")
		}
	})
}
