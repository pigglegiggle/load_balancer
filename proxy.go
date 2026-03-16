package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

// ProxyHandler is the central HTTP handler of the load balancer.  For every
// incoming request it:
//
//  1. Picks the next healthy backend using round-robin selection.
//  2. Forwards the request via httputil.ReverseProxy.
//  3. Logs the outcome (backend chosen, status code, elapsed time).
//  4. If the backend is unreachable, marks it down and retries on the next
//     available backend (failover).
type ProxyHandler struct {
	lb *LoadBalancer
}

// NewProxyHandler creates a ProxyHandler backed by the given LoadBalancer.
func NewProxyHandler(lb *LoadBalancer) *ProxyHandler {
	return &ProxyHandler{lb: lb}
}

// ServeHTTP satisfies the http.Handler interface.
//
// Failover / retry logic
//
//	The outer loop runs at most len(backends) times so every backend is
//	attempted exactly once before we give up.  On each iteration:
//
//	  a) NextAliveBackend() selects the next healthy backend (round-robin,
//	     skipping any currently marked down).
//
//	  b) A fresh httputil.ReverseProxy is built for that backend and the
//	     request is forwarded.
//
//	  c) If the backend fails before writing any response bytes, the
//	     ErrorHandler closure sets failed=true.  We mark the backend down
//	     and advance to the next iteration to try a different backend.
//
//	  d) If the backend responds successfully (failed==false), we log and
//	     return — the response has already been streamed to the client.
//
// Important: httputil.ReverseProxy only calls ErrorHandler when the upstream
// connection fails before any response bytes are written, so it is always safe
// to retry on a fresh backend without sending a truncated response body.
func (ph *ProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	maxAttempts := len(ph.lb.Backends())

	for attempt := 0; attempt < maxAttempts; attempt++ {
		backend := ph.lb.NextAliveBackend()
		if backend == nil {
			// Every backend is currently marked unhealthy.
			http.Error(w, "503 Service Unavailable — no healthy backends", http.StatusServiceUnavailable)
			Log(start, r.Method, r.URL.Path, "none", http.StatusServiceUnavailable, time.Since(start))
			return
		}

		// Wrap the ResponseWriter to capture the status code for logging.
		rec := NewStatusRecorder(w)
		failed := false

		proxy := buildReverseProxy(backend.URL)

		// ErrorHandler fires when the upstream TCP connection fails (e.g.
		// connection refused, network timeout).  At that point the proxy has
		// NOT written any bytes to rec/w, so we can safely retry.
		proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
			failed = true
			// Mark the backend temporarily unhealthy.  The health checker will
			// reinstate it automatically once it starts responding again.
			backend.SetAlive(false)
		}

		proxy.ServeHTTP(rec, r)

		if !failed {
			// Success — response has been streamed; log and exit.
			Log(start, r.Method, r.URL.Path, backend.URL.String(), rec.Status, time.Since(start))
			return
		}
		// Backend failed — loop continues to try the next available backend.
	}

	// All backends were tried and all failed.
	http.Error(w, "502 Bad Gateway — all backends unreachable", http.StatusBadGateway)
	Log(start, r.Method, r.URL.Path, "all-failed", http.StatusBadGateway, time.Since(start))
}

// buildReverseProxy creates a httputil.ReverseProxy targeted at a single
// backend URL.
//
// httputil.ReverseProxy (from net/http/httputil) handles:
//   - Cloning the request and rewriting its URL to point at the backend host.
//   - Removing hop-by-hop headers (Connection, Upgrade, etc.).
//   - Copying request and response headers between client and backend.
//   - Streaming the response body back to the client without buffering.
//   - Automatically appending X-Forwarded-For.
//
// We augment the default Director to also preserve the original Host header
// so backends can inspect it if needed.
func buildReverseProxy(target *url.URL) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(target)

	// Wrap the default Director to add X-Forwarded-Host.
	original := proxy.Director
	proxy.Director = func(req *http.Request) {
		original(req)
		req.Header.Set("X-Forwarded-Host", req.Host)
	}

	return proxy
}
