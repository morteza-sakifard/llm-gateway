package main

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

// Gateway manages the lifecycle of both config and main servers
type Gateway struct {
	configReceived bool
	configMutex    sync.RWMutex
	mainServer     *http.Server
	configServer   *ConfigServer
	configWaitChan chan struct{}
	shutdownChan   chan struct{}
}

// NewGateway creates a new gateway instance
func NewGateway() *Gateway {
	return &Gateway{
		configWaitChan: make(chan struct{}),
		shutdownChan:   make(chan struct{}),
	}
}

// Start begins the gateway operation
func (g *Gateway) Start() {
	log.Println("Waiting for configuration via POST /config endpoint...")

	// Start configuration server first
	g.startConfigServer()

	// Wait for configuration to be received
	<-g.configWaitChan
	log.Println("Configuration received! Initializing main server...")

	// Start the main server loop with restart capability
	for {
		// Start main server
		g.startMainServer()

		// Wait for shutdown signal
		<-g.shutdownChan

		// Gracefully shutdown the current main server
		g.shutdownMainServer()

		// Check if we should restart or exit
		g.configMutex.RLock()
		shouldRestart := g.configReceived
		g.configMutex.RUnlock()

		if shouldRestart {
			log.Println("Restarting main server with new configuration...")
			// Reset for next iteration
			g.shutdownChan = make(chan struct{})
		} else {
			log.Println("Exiting application...")
			break
		}
	}
}

// startConfigServer initializes and starts the configuration server
func (g *Gateway) startConfigServer() {
	g.configServer = NewConfigServer(g)
	g.configServer.Start()
}

// startMainServer initializes and starts the main proxy server
func (g *Gateway) startMainServer() {
	redisClient := GetRedisClient()
	if redisClient == nil {
		log.Fatal("Failed to get Redis client after configuration")
	}

	cfg, err := redisClient.GetConfig()
	if err != nil {
		log.Fatalf("Failed to get config from Redis: %v", err)
	}

	// Initialize Redis-based rate limiter store
	limiterStore := NewRateLimiterStore(redisClient)

	// Set up main router
	r := SetupRouter(limiterStore)

	// Create optimized HTTP server
	g.mainServer = &http.Server{
		Addr:              cfg.Listen,
		Handler:           r,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Start main HTTP server
	go func() {
		log.Printf("Main proxy server started on %s", cfg.Listen)
		if err := g.mainServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("Main server error: %v", err)
		}
	}()
}

// shutdownMainServer gracefully shuts down the main server
func (g *Gateway) shutdownMainServer() {
	if g.mainServer != nil {
		log.Println("Gracefully shutting down main server...")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := g.mainServer.Shutdown(ctx); err != nil {
			log.Printf("Error during main server shutdown: %v", err)
		}
	}
}

// OnConfigReceived is called when configuration is received
func (g *Gateway) OnConfigReceived(isReconfiguration bool) {
	g.configMutex.Lock()
	g.configReceived = true
	g.configMutex.Unlock()

	if isReconfiguration {
		// Trigger graceful restart
		go func() {
			time.Sleep(100 * time.Millisecond) // Give time for response to be sent
			g.shutdownChan <- struct{}{}
		}()
	} else {
		// Signal that configuration is ready for first start
		close(g.configWaitChan)
	}
}

// IsConfigured returns whether the gateway has received configuration
func (g *Gateway) IsConfigured() bool {
	g.configMutex.RLock()
	defer g.configMutex.RUnlock()
	return g.configReceived
}

// IsMainServerRunning returns whether the main server is running
func (g *Gateway) IsMainServerRunning() bool {
	return g.mainServer != nil
}
