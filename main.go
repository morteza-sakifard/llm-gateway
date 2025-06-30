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
		log.Printf("Loaded config: %+v\n", cfg)
	}

	// Initialize in-memory rate limiter store
	limiterStore := NewRateLimiterStore(cfg)

	// Set up router
	r := SetupRouter(cfg, limiterStore)

	// Start HTTP server
	log.Println("Proxy server started on ")
	log.Fatal(http.ListenAndServe(cfg.Listen, r))
}
