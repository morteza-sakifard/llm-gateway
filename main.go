package main

import (
	"log"
	"net/http"
)

func main() {
	cfg, err := LoadConfig("config.json")
	if err != nil {
		log.Fatalf("Config load error: %v", err)
	}

	if cfg.Debug {
		log.Println("Loaded config: config.json")
	}

	// Initialize in-memory rate limiter store
	limiterStore := NewRateLimiterStore(cfg)

	// Set up router
	r := SetupRouter(cfg, limiterStore)

	// Start HTTP server
	log.Printf("Proxy server started on %s\n", cfg.Listen)
	log.Fatal(http.ListenAndServe(cfg.Listen, r))
}
