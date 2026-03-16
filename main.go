package main

import (
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	// -----------------------------------------------------------------------
	// 1. Configuration — the list of backend server addresses.
	//    In a production system these would come from a config file, environment
	//    variables, or a service-discovery mechanism (Consul, etcd, etc.).
	// -----------------------------------------------------------------------
	backendURLs := []string{
		"http://localhost:9001",
		"http://localhost:9002",
		"http://localhost:9003",
	}

	// -----------------------------------------------------------------------
	// 2. Create the load balancer.
	//    All backends start healthy (alive = true).  The health checker will
	//    update their status after the first probe round.
	// -----------------------------------------------------------------------
	lb := NewLoadBalancer(backendURLs)

	// -----------------------------------------------------------------------
	// 3. Start the active health checker in the background.
	//    A goroutine wakes every 10 seconds, probes every backend's /health
	//    endpoint concurrently, and updates each backend's alive flag.
	//    This runs independently of request handling so unhealthy backends are
	//    removed from rotation even when there is no traffic.
	// -----------------------------------------------------------------------
	hc := NewHealthChecker(lb, 10*time.Second)
	hc.Start()

	// -----------------------------------------------------------------------
	// 4. Register the reverse proxy handler and start the HTTP server.
	//    Every incoming request — regardless of path or method — is handled by
	//    ProxyHandler which selects a healthy backend and forwards the request.
	// -----------------------------------------------------------------------
	proxy := NewProxyHandler(lb)

	addr := ":8080"
	fmt.Println("╔══════════════════════════════════════════════╗")
	fmt.Println("║       Reverse Proxy Load Balancer            ║")
	fmt.Println("╚══════════════════════════════════════════════╝")
	fmt.Printf("  Listening on  : http://localhost%s\n", addr)
	fmt.Printf("  Backends      : %v\n", backendURLs)
	fmt.Printf("  Health checks : every 10 s\n")
	fmt.Printf("  Algorithm     : round-robin with failover\n\n")

	if err := http.ListenAndServe(addr, proxy); err != nil {
		log.Fatalf("load balancer error: %v", err)
	}
}
