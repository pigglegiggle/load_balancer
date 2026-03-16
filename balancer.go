package main

import (
	"net/url"
	"sync/atomic"
)

// Backend represents a single upstream server that the load balancer can route to.
//
// URL holds the parsed address of the backend (scheme + host).
// alive is accessed exclusively via atomic operations so that the health
// checker and the proxy handler can read/write it concurrently without a mutex.
type Backend struct {
	URL   *url.URL
	alive int32 // 1 = healthy, 0 = unhealthy
}

// SetAlive marks a backend as healthy (true) or unhealthy (false).
// atomic.StoreInt32 ensures the write is visible to all goroutines immediately.
func (b *Backend) SetAlive(alive bool) {
	if alive {
		atomic.StoreInt32(&b.alive, 1)
	} else {
		atomic.StoreInt32(&b.alive, 0)
	}
}

// IsAlive returns true when the backend is currently considered healthy.
// atomic.LoadInt32 guarantees a consistent read from any goroutine.
func (b *Backend) IsAlive() bool {
	return atomic.LoadInt32(&b.alive) == 1
}

// LoadBalancer holds all registered backends and an atomic counter used to
// implement round-robin selection without a mutex.
type LoadBalancer struct {
	backends []*Backend
	current  uint64 // atomically incremented on every backend selection
}

// NewLoadBalancer parses the provided URL strings into Backend structs and
// returns a LoadBalancer with all backends assumed healthy at startup.
func NewLoadBalancer(rawURLs []string) *LoadBalancer {
	backends := make([]*Backend, 0, len(rawURLs))
	for _, raw := range rawURLs {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		backends = append(backends, &Backend{URL: u, alive: 1})
	}
	return &LoadBalancer{backends: backends}
}

// NextAliveBackend implements round-robin load balancing.
//
// Round-robin works by incrementing a shared counter on every call and using
// modulo arithmetic to cycle through backends in order:
//
//	call 1 → backends[0]
//	call 2 → backends[1]
//	call 3 → backends[2]
//	call 4 → backends[0]  ← wraps around
//	...
//
// If the selected backend is unhealthy it is skipped, and the algorithm
// advances to the next slot. The loop runs at most len(backends) times so
// that it never spins forever when all backends are down.
//
// Returns nil when every backend is currently marked unhealthy.
func (lb *LoadBalancer) NextAliveBackend() *Backend {
	total := uint64(len(lb.backends))
	if total == 0 {
		return nil
	}

	// Try each backend at most once to avoid an infinite loop.
	for i := uint64(0); i < total; i++ {
		// Atomically claim the next slot and convert it to a cyclic index.
		next := atomic.AddUint64(&lb.current, 1)
		idx := (next - 1) % total

		b := lb.backends[idx]
		if b.IsAlive() {
			return b
		}
	}
	return nil // all backends are currently unhealthy
}

// Backends returns the complete list of backends regardless of health status.
// Used by the health checker to iterate over all servers periodically.
func (lb *LoadBalancer) Backends() []*Backend {
	return lb.backends
}
