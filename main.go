package main

import (
	"log"
	"net/http"
	"runtime"
	"time"
)

func main() {
	// Optimize Go runtime for better performance
	runtime.GOMAXPROCS(runtime.NumCPU())

	cfg, err := LoadConfig("config.json")
	if err != nil {
		log.Fatalf("Config load error: %v", err)
	}
	log.Println("Loaded config: config.json")

	// Initialize in-memory rate limiter store
	limiterStore := NewRateLimiterStore(cfg)

	// Set up router
	r := SetupRouter(cfg, limiterStore)

	// Create optimized HTTP server
	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           r,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Start HTTP server
	log.Printf("Proxy server started on %s\n", cfg.Listen)
	log.Fatal(server.ListenAndServe())
}
