// main.go - Updated version with graceful restart functionality
package main

import (
	"context"
	"log"
	"net/http"
	"runtime"
	"sync"
	"time"
)

var (
	configReceived bool
	configMutex    sync.RWMutex
	mainServer     *http.Server
	configServer   *http.Server
	configWaitChan = make(chan struct{})
	shutdownChan   = make(chan struct{})
)

func main() {
	// Optimize Go runtime for better performance
	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")
	log.Println("Waiting for configuration via POST /config endpoint...")

	// Start configuration server first
	startConfigServer()

	// Wait for configuration to be received
	<-configWaitChan
	log.Println("Configuration received! Initializing main server...")

	// Start the main server loop with restart capability
	for {
		// Start main server
		startMainServer()

		// Wait for shutdown signal
		<-shutdownChan

		// Gracefully shutdown the current main server
		if mainServer != nil {
			log.Println("Gracefully shutting down main server...")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := mainServer.Shutdown(ctx); err != nil {
				log.Printf("Error during main server shutdown: %v", err)
			}
			cancel()
		}

		// Check if we should restart or exit
		configMutex.RLock()
		shouldRestart := configReceived
		configMutex.RUnlock()

		if shouldRestart {
			log.Println("Restarting main server with new configuration...")
			// Reset for next iteration
			shutdownChan = make(chan struct{})
		} else {
			log.Println("Exiting application...")
			break
		}
	}
}

func startConfigServer() {
	// Start configuration server
	configServer = &http.Server{
		Addr:              ":8081", // Different port for config endpoint
		Handler:           setupConfigRouter(),
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Start config server in a goroutine
	go func() {
		log.Printf("Configuration server started on :8081")
		log.Printf("Send POST request to http://localhost:8081/config with JSON configuration")
		if err := configServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Config server error: %v", err)
		}
	}()
}

func startMainServer() {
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
	mainServer = &http.Server{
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
		if err := mainServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("Main server error: %v", err)
		}
	}()
}

func setupConfigRouter() http.Handler {
	mux := http.NewServeMux()

	// Apply admin middleware to both endpoints
	mux.Handle("/config", AdminMiddleware()(http.HandlerFunc(handleConfigEndpoint)))
	mux.Handle("/health", AdminMiddleware()(http.HandlerFunc(handleHealthCheck)))

	return mux
}

func handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	configMutex.RLock()
	configured := configReceived
	configMutex.RUnlock()

	if configured {
		// Also check if main server is running
		if mainServer != nil {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"ready","message":"Configuration received and server is running"}`))
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"status":"starting","message":"Configuration received, server is starting"}`))
		}
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"status":"waiting","message":"Waiting for configuration"}`))
	}
}

func handleConfigEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Parse and validate configuration
	cfg, err := ParseConfigFromRequest(r)
	if err != nil {
		log.Printf("Error parsing configuration: %v", err)
		http.Error(w, "Invalid configuration: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Check if this is a reconfiguration (main server is already running)
	configMutex.RLock()
	isReconfiguration := configReceived
	configMutex.RUnlock()

	// Initialize Redis client with the received configuration
	log.Println("Initializing Redis client...")
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		log.Printf("Error initializing Redis: %v", err)
		http.Error(w, "Failed to initialize Redis: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Store configuration and data in Redis
	log.Println("Storing configuration in Redis...")
	redisClient := GetRedisClient()

	// Store config in Redis
	if err := redisClient.SetConfig(cfg); err != nil {
		log.Printf("Error storing config in Redis: %v", err)
		http.Error(w, "Failed to store configuration: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Store users in Redis
	log.Println("Storing users in Redis...")
	for token, user := range cfg.Users {
		if err := redisClient.SetUser(token, user); err != nil {
			log.Printf("Error storing user %s in Redis: %v", token, err)
			http.Error(w, "Failed to store user configuration: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}

	// Store models in Redis
	log.Println("Storing models in Redis...")
	for modelName, modelConfig := range cfg.Models {
		if modelConfig.Pricing == nil {
			modelConfig.Pricing = &defaultPricing
		}
		if err := redisClient.SetModel(modelName, modelConfig); err != nil {
			log.Printf("Error storing model %s in Redis: %v", modelName, err)
			http.Error(w, "Failed to store model configuration: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}

	// Mark configuration as received
	configMutex.Lock()
	configReceived = true
	configMutex.Unlock()

	log.Println("Configuration successfully stored!")

	if isReconfiguration {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration updated successfully, restarting server"}`))

		// Trigger graceful restart
		go func() {
			time.Sleep(100 * time.Millisecond) // Give time for response to be sent
			shutdownChan <- struct{}{}
		}()
	} else {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration received and stored successfully"}`))

		// Signal that configuration is ready for first start
		close(configWaitChan)
	}
}
