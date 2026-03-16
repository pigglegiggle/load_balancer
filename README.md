# Reverse Proxy Load Balancer in Go

A load balancer written in Go that sits in front of your servers and splits traffic between them. Built with nothing but the standard library.

---

## Architecture

```
                         ┌────────────────────────────────────────┐
  HTTP Clients  ──────►  │           Load Balancer  :8080          │
                         │                                        │
                         │  ┌─────────────────────────────────┐  │
                         │  │  HealthChecker (every 10 s)     │  │
                         │  │  → probes /health on each       │  │
                         │  │    backend concurrently         │  │
                         │  └─────────────────────────────────┘  │
                         │                                        │
                         │  ┌─────────────────────────────────┐  │
                         │  │  LoadBalancer (round-robin)     │  │
                         │  │  → skips unhealthy backends     │  │
                         │  └─────────────────────────────────┘  │
                         │                                        │
                         │  ┌─────────────────────────────────┐  │
                         │  │  ProxyHandler (reverse proxy)   │  │
                         │  │  → forwards via ReverseProxy    │  │
                         │  │  → retries on backend failure   │  │
                         │  └─────────────────────────────────┘  │
                         └───────────┬──────────┬────────────┬───┘
                                     │          │            │
                              ┌──────▼───┐ ┌───▼──────┐ ┌───▼──────┐
                              │ :9001    │ │ :9002    │ │ :9003    │
                              │ backend  │ │ backend  │ │ backend  │
                              └──────────┘ └──────────┘ └──────────┘
```

---

## Project Structure

```
load_balancer/
├── main.go          — entry point; wires all components together
├── balancer.go      — Backend struct + round-robin LoadBalancer
├── proxy.go         — reverse proxy handler with retry / failover
├── healthcheck.go   — active health checker (background goroutine)
├── logger.go        — StatusRecorder + structured request logger
├── backends/
│   └── main.go      — lightweight test servers (one per port)
├── go.mod
└── README.md
```

All load-balancer source files share `package main` so they see each other's types directly — no import-cycle complexity.  The `backends/` directory is a separate Go command (its own `package main`) inside the same module.

---

## Core Concepts

### Reverse Proxy

A **reverse proxy** sits in front of backend servers and forwards client requests to them on their behalf.  Clients never talk to the backends directly; they only see the proxy.

`net/http/httputil.ReverseProxy` handles the heavy lifting:

- Rewrites the request URL to target the chosen backend host.
- Strips hop-by-hop headers (`Connection`, `Upgrade`, …).
- Streams the response body back to the client without buffering it.
- Appends `X-Forwarded-For` / `X-Forwarded-Host` headers automatically.

### Round-Robin Load Balancing

Round-robin distributes requests across backends in a repeating cycle:

```
request 1  →  backend :9001
request 2  →  backend :9002
request 3  →  backend :9003
request 4  →  backend :9001   (wraps around)
…
```

The implementation uses a single `uint64` counter that is atomically incremented on every selection.  Modulo arithmetic converts the counter to a cyclic index.  Because the increment is atomic, the algorithm is safe for concurrent use without a mutex.

Unhealthy backends are skipped: the loop advances until it finds an alive backend, trying each backend at most once.

### Active Health Checks

A background goroutine fires every 10 seconds and sends `GET /health` to every backend concurrently.  A response with HTTP status `< 500` marks the backend alive; a connection error or server error marks it down.

Status transitions are printed to stdout only when they change (up → down or down → up) so the log stays quiet during normal operation.

### Failover / Retry

When `httputil.ReverseProxy` cannot reach a backend (connection refused, timeout, etc.) it calls the `ErrorHandler` function before writing anything to the client.  The proxy handler uses this to:

1. Set a `failed = true` flag.
2. Mark the backend temporarily unhealthy.
3. Retry the request on the next available backend.

Because `ErrorHandler` is only invoked before any response bytes are written, it is always safe to retry without partially responding to the client.

---

## Getting Started

### Prerequisites

- Go 1.21 or later (`go version` to check).

### 1 — Clone / enter the project

```bash
cd /path/to/load_balancer
```

### 2 — Start the backend servers

Open **Terminal A** and run all three test backends:

```bash
go run ./backends
```

You should see:

```
Starting 3 backend server(s) on ports: [9001 9002 9003]
[backend:9001] listening on :9001
[backend:9002] listening on :9002
[backend:9003] listening on :9003
```

### 3 — Start the load balancer

Open **Terminal B**:

```bash
go run .
```

You should see:

```
╔══════════════════════════════════════════════╗
║       Reverse Proxy Load Balancer            ║
╚══════════════════════════════════════════════╝
  Listening on  : http://localhost:8080
  Backends      : [http://localhost:9001 http://localhost:9002 http://localhost:9003]
  Health checks : every 10 s
  Algorithm     : round-robin with failover

[health] http://localhost:9001   UP    (HTTP 200)
[health] http://localhost:9002   UP    (HTTP 200)
[health] http://localhost:9003   UP    (HTTP 200)
```

### 4 — Send requests and observe distribution

Open **Terminal C** and send several requests:

```bash
for i in $(seq 1 9); do curl -s http://localhost:8080/; echo; done
```

Expected output (rotating through all three backends):

```
Backend: :9001
Path:    /
Method:  GET
Time:    12:34:56.001

Backend: :9002
Path:    /
Method:  GET
Time:    12:34:56.012

Backend: :9003
Path:    /
Method:  GET
Time:    12:34:56.023

Backend: :9001
...
```

The load balancer log in Terminal B shows:

```
[2024-01-15 12:34:56] GET    /                              -> http://localhost:9001         | 200 | 312µs
[2024-01-15 12:34:56] GET    /                              -> http://localhost:9002         | 200 | 287µs
[2024-01-15 12:34:56] GET    /                              -> http://localhost:9003         | 200 | 301µs
```

---

## Observing Failover

While the load balancer and all three backends are running:

1. **Kill one backend** (e.g. press Ctrl+C in the terminal where `:9001` is running, or run `kill $(lsof -ti:9001)`).
2. **Send requests** to the load balancer — they will transparently route to `:9002` and `:9003` only.
3. After the next health check cycle (~10 s) you will see:

```
[health] http://localhost:9001   DOWN  (dial tcp: connection refused)
```

4. **Restart the backend** (`go run ./backends 9001`).
5. After the next health check you will see:

```
[health] http://localhost:9001   UP    (HTTP 200)
```

…and traffic returns to all three backends automatically.

---

## Building Binaries

```bash
# Build the load balancer
go build -o lb .

# Build the test backend servers
go build -o backends-server ./backends

# Run
./backends-server &
./lb
```

---

## Configuration Reference

| What to change | Where |
|---|---|
| Backend server list | `backendURLs` slice in `main.go` |
| Health check interval | `NewHealthChecker(lb, 10*time.Second)` in `main.go` |
| Load balancer listen port | `addr` constant in `main.go` |
| Health probe endpoint | URL constructed in `healthcheck.go` `probe()` |
| Health probe timeout | `http.Client{Timeout: …}` in `healthcheck.go` |

---

## How Each File Contributes

| File | Responsibility |
|---|---|
| `balancer.go` | `Backend` struct (atomic health flag) + `LoadBalancer` with round-robin `NextAliveBackend()` |
| `proxy.go` | `ProxyHandler` — builds `httputil.ReverseProxy` per request, implements retry loop |
| `healthcheck.go` | `HealthChecker` — background ticker, concurrent `probe()` per backend |
| `logger.go` | `StatusRecorder` (captures HTTP status) + `Log()` (formatted stdout line) |
| `main.go` | Wires everything together; starts health checker; starts HTTP server |
| `backends/main.go` | Minimal test servers; respond with port + request metadata |
