package main

import (
	"log"
	"net/http"
)

func main() {
	// Load config
	cfg := LoadConfig()

	// Initialize in-memory rate limiter store
	limiterStore := NewRateLimiterStore(cfg)

	// Set up router
	r := SetupRouter(cfg, limiterStore)

	// Start HTTP server
	log.Println("Proxy server started on :8080")
	log.Fatal(http.ListenAndServe(":8080", r))
}
