package main

import (
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// ConfigServer handles configuration management
type ConfigServer struct {
	server  *http.Server
	gateway *Gateway
}

// NewConfigServer creates a new configuration server
func NewConfigServer(gateway *Gateway) *ConfigServer {
	return &ConfigServer{
		gateway: gateway,
	}
}

// Start initializes and starts the configuration server
func (cs *ConfigServer) Start() {
	cs.server = &http.Server{
		Addr:              ":8081", // Different port for config endpoint
		Handler:           cs.setupRouter(),
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Start config server in a goroutine
	go func() {
		log.Printf("Configuration server started on :8081")
		log.Printf("Send POST request to http://localhost:8081/config with JSON configuration")
		if err := cs.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Config server error: %v", err)
		}
	}()
}

// setupRouter configures the chi router for the config server
func (cs *ConfigServer) setupRouter() http.Handler {
	r := chi.NewRouter()

	// Add standard middleware
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Timeout(30 * time.Second))

	// Health check endpoint (no auth required for basic health check)
	r.Get("/health", cs.handleHealthCheck)

	// Configuration endpoint with admin auth
	r.Route("/config", func(r chi.Router) {
		r.Use(AdminMiddleware())
		r.Post("/", cs.handleConfigEndpoint)
	})

	// Optional: Add a root endpoint for basic server info
	r.Get("/", cs.handleRootEndpoint)

	return r
}

// handleRootEndpoint provides basic server information
func (cs *ConfigServer) handleRootEndpoint(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"service":"LLM Gateway Configuration Server","version":"1.0","endpoints":["/config","/health"]}`))
}

// handleHealthCheck returns the current status of the gateway
func (cs *ConfigServer) handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	configured := cs.gateway.IsConfigured()
	mainServerRunning := cs.gateway.IsMainServerRunning()

	w.Header().Set("Content-Type", "application/json")

	if configured {
		if mainServerRunning {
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

// handleConfigEndpoint processes configuration requests
func (cs *ConfigServer) handleConfigEndpoint(w http.ResponseWriter, r *http.Request) {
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

	// Check if this is a reconfiguration
	isReconfiguration := cs.gateway.IsConfigured()

	// Process the configuration
	if err := cs.processConfiguration(cfg); err != nil {
		log.Printf("Error processing configuration: %v", err)
		http.Error(w, "Failed to process configuration: "+err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Configuration successfully stored!")

	// Send response
	w.Header().Set("Content-Type", "application/json")
	cs.sendConfigResponse(w, isReconfiguration)

	// Notify gateway about configuration
	cs.gateway.OnConfigReceived(isReconfiguration)
}

// processConfiguration handles the storage of configuration data
func (cs *ConfigServer) processConfiguration(cfg *Config) error {
	// Initialize Redis client with the received configuration
	log.Println("Initializing Redis client...")
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		return err
	}

	// Store configuration and data in Redis
	log.Println("Storing configuration in Redis...")
	redisClient := GetRedisClient()

	// Store config in Redis
	if err := redisClient.SetConfig(cfg); err != nil {
		return err
	}

	// Store users in Redis
	log.Println("Storing users in Redis...")
	for token, user := range cfg.Users {
		if err := redisClient.SetUser(token, user); err != nil {
			return err
		}
	}

	// Store models in Redis
	log.Println("Storing models in Redis...")
	for modelName, modelConfig := range cfg.Models {
		if modelConfig.Pricing == nil {
			modelConfig.Pricing = &defaultPricing
		}
		if err := redisClient.SetModel(modelName, modelConfig); err != nil {
			return err
		}
	}

	return nil
}

// sendConfigResponse sends appropriate response based on configuration state
func (cs *ConfigServer) sendConfigResponse(w http.ResponseWriter, isReconfiguration bool) {
	if isReconfiguration {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration updated successfully, restarting server"}`))
	} else {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration received and stored successfully"}`))
	}
}
