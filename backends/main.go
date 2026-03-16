// backends/main.go — lightweight test servers for the load balancer demo.
//
// Each server runs on a distinct port and responds with its own port number
// so you can watch the load balancer's round-robin distribution in real time.
//
// Usage:
//
//	go run ./backends              # starts :9001, :9002, :9003 (defaults)
//	go run ./backends 9001 9002    # starts only those two ports
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"
)

// startServer launches a single HTTP server on the given port and blocks
// until the server exits.  wg.Done() is deferred so the main goroutine knows
// when all servers have stopped.
func startServer(port string, wg *sync.WaitGroup) {
	defer wg.Done()

	mux := http.NewServeMux()

	// Root handler — responds to every request with readable diagnostics.
	// The port in the response lets you confirm which backend handled each request.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		timestamp := time.Now().Format("15:04:05.000")
		body := fmt.Sprintf(
			"Backend: :%s\nPath:    %s\nMethod:  %s\nTime:    %s\n",
			port, r.URL.Path, r.Method, timestamp,
		)
		fmt.Fprint(w, body)
		log.Printf("[backend:%s] %s %s", port, r.Method, r.URL.Path)
	})

	// /health endpoint — used by the load balancer's active health checker.
	// Returns 200 OK while the server is running.
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"status":"ok","port":"%s"}`, port)
	})

	addr := ":" + port
	log.Printf("[backend:%s] listening on %s", port, addr)

	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("[backend:%s] fatal: %v", port, err)
	}
}

func main() {
	// Default to the three ports referenced in the load balancer config.
	ports := []string{"9001", "9002", "9003"}
	if len(os.Args) > 1 {
		ports = os.Args[1:]
	}

	fmt.Printf("Starting %d backend server(s) on ports: %v\n", len(ports), ports)
	fmt.Println("Press Ctrl+C to stop all servers.")
	fmt.Println()

	var wg sync.WaitGroup
	for _, port := range ports {
		wg.Add(1)
		go startServer(port, &wg)
	}

	wg.Wait()
}
