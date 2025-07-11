package main

import (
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
	configWaitChan = make(chan struct{})
)

func main() {
	// Optimize Go runtime for better performance
	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")
	log.Println("Waiting for configuration via POST /config endpoint...")

	// Start configuration server first
	configServer := &http.Server{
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

	// Wait for configuration to be received
	<-configWaitChan
	log.Println("Configuration received! Initializing main server...")

	// Now initialize the main proxy server
	startMainServer()
}

func startMainServer() {
	// Get configuration from Redis (it should be there now)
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
	log.Printf("Main proxy server started on %s", cfg.Listen)
	log.Fatal(mainServer.ListenAndServe())
}

func setupConfigRouter() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/config", handleConfigEndpoint)
	mux.HandleFunc("/health", handleHealthCheck)
	return mux
}

func handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	configMutex.RLock()
	configured := configReceived
	configMutex.RUnlock()

	if configured {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ready","message":"Configuration received and server is running"}`))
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

	// Check if configuration was already received
	configMutex.RLock()
	if configReceived {
		configMutex.RUnlock()
		http.Error(w, "Configuration already received", http.StatusConflict)
		return
	}
	configMutex.RUnlock()

	// Parse and validate configuration
	cfg, err := ParseConfigFromRequest(r)
	if err != nil {
		log.Printf("Error parsing configuration: %v", err)
		http.Error(w, "Invalid configuration: "+err.Error(), http.StatusBadRequest)
		return
	}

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
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"success","message":"Configuration received and stored successfully"}`))

	// Signal that configuration is ready
	close(configWaitChan)
}
