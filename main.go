// main.go (updated)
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

	// Get Redis client
	redisClient := GetRedisClient()
	if redisClient == nil {
		log.Fatal("Failed to get Redis client")
	}

	// Initialize Redis-based rate limiter store
	limiterStore := NewRateLimiterStore(redisClient)

	// Set up router
	r := SetupRouter(limiterStore)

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
