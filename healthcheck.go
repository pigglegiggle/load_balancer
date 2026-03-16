package main

import (
	"fmt"
	"net/http"
	"time"
)

// HealthChecker periodically probes every backend and updates its alive status.
//
// This is an "active" health check strategy: the load balancer itself initiates
// a lightweight request to each backend on a fixed interval, independent of
// real traffic.  This is in contrast to "passive" checks which infer health
// from observed request failures.
//
// Benefits of active health checks:
//   - Backends are marked down before real traffic reaches them.
//   - Backends that recover are automatically reinstated.
//   - A single goroutine (per backend) runs in the background without
//     blocking the main request path.
type HealthChecker struct {
	lb       *LoadBalancer
	interval time.Duration
	client   *http.Client
}

// NewHealthChecker creates a HealthChecker that probes all backends every
// interval.  A dedicated HTTP client with a short timeout is used so that a
// hung backend does not tie up the check loop for the full interval.
func NewHealthChecker(lb *LoadBalancer, interval time.Duration) *HealthChecker {
	return &HealthChecker{
		lb:       lb,
		interval: interval,
		client:   &http.Client{Timeout: 5 * time.Second},
	}
}

// Start launches the health check loop in a dedicated background goroutine.
//
// The loop:
//  1. Runs one immediate check so the load balancer has accurate health data
//     before the first tick fires.
//  2. Waits for ticker.C and calls checkAll on every tick thereafter.
//
// Each call to checkAll spawns a goroutine per backend so that slow or
// unresponsive backends are checked concurrently and do not delay each other.
func (hc *HealthChecker) Start() {
	go func() {
		ticker := time.NewTicker(hc.interval)
		defer ticker.Stop()

		// Immediate check before the first tick.
		hc.checkAll()

		for range ticker.C {
			hc.checkAll()
		}
	}()
}

// checkAll launches one goroutine per backend so probes run in parallel.
// Because backend health state is updated atomically, no synchronisation is
// needed between these goroutines.
func (hc *HealthChecker) checkAll() {
	for _, b := range hc.lb.Backends() {
		go hc.probe(b)
	}
}

// probe sends a GET /health request to the given backend and updates its alive
// status based on the result.
//
// Health logic:
//   - Any HTTP response with status < 500 is treated as "alive" — even a 404
//     means the TCP stack and HTTP server are running.
//   - A connection error, DNS failure, or timeout means the backend is down.
//   - Status transitions (up→down, down→up) are printed to stdout so the
//     operator can follow the health of the fleet in real time.
func (hc *HealthChecker) probe(b *Backend) {
	target := b.URL.String() + "/health"

	resp, err := hc.client.Get(target)

	wasAlive := b.IsAlive()

	if err != nil {
		// Could not reach the backend at all (refused, timeout, DNS, etc.).
		b.SetAlive(false)
		if wasAlive {
			fmt.Printf("[health] %-28s  DOWN  (%v)\n", b.URL, err)
		}
		return
	}
	defer resp.Body.Close()

	// Treat any non-5xx HTTP response as alive.
	alive := resp.StatusCode < 500
	b.SetAlive(alive)

	// Only log when the status changes to avoid noise in steady state.
	if wasAlive != alive {
		if alive {
			fmt.Printf("[health] %-28s  UP    (HTTP %d)\n", b.URL, resp.StatusCode)
		} else {
			fmt.Printf("[health] %-28s  DOWN  (HTTP %d)\n", b.URL, resp.StatusCode)
		}
	}
}
