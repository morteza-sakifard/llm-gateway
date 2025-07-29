package main

import (
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"log"
	"net/http"
	"os"
	"time"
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
	configPort := os.Getenv("CONFIG_SERVER_PORT")
	if configPort == "" {
		configPort = ":8081"
	}

	cs.server = &http.Server{
		Addr:              configPort,
		Handler:           cs.setupRouter(),
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Start config server in a goroutine
	go func() {
		log.Printf("Configuration server started on %s", configPort)
		if err := cs.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Config server error: %v", err)
		}
	}()
}

// setupRouter configures the chi router for the config server
func (cs *ConfigServer) setupRouter() http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Timeout(30 * time.Second))

	r.Get("/health", cs.handleHealthCheck)

	r.Route("/config", func(r chi.Router) {
		r.Use(AdminMiddleware())
		r.Post("/", cs.handleConfigEndpoint)
	})

	r.Get("/", cs.handleRootEndpoint)

	return r
}

func (cs *ConfigServer) handleRootEndpoint(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"service":"LLM Gateway Configuration Server","version":"1.0","endpoints":["/config","/health"]}`))
}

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

func (cs *ConfigServer) handleConfigEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cfg, err := ParseConfigFromRequest(r)
	if err != nil {
		log.Printf("Error parsing configuration: %v", err)
		http.Error(w, "Invalid configuration: "+err.Error(), http.StatusBadRequest)
		return
	}

	isReconfiguration := cs.gateway.IsConfigured()

	if err := cs.processConfiguration(cfg); err != nil {
		log.Printf("Error processing configuration: %v", err)
		http.Error(w, "Failed to process configuration: "+err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Configuration successfully stored!")

	w.Header().Set("Content-Type", "application/json")
	cs.sendConfigResponse(w, isReconfiguration)

	cs.gateway.OnConfigReceived(cfg, isReconfiguration)
}

func (cs *ConfigServer) processConfiguration(cfg *Config) error {
	log.Println("Initializing Redis client...")
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		return err
	}

	redisClient := GetRedisClient()

	log.Println("Storing teams and keys in Redis...")
	for teamID, teamConfig := range cfg.Teams {
		teamToStore := TeamConfig{RequestsPerMinute: teamConfig.RequestsPerMinute, TokensPerMinute: teamConfig.TokensPerMinute, Budget: teamConfig.Budget, Keys: nil}
		if err := redisClient.SetTeam(teamID, teamToStore); err != nil {
			return fmt.Errorf("failed to store team %s: %w", teamID, err)
		}

		for key, keyConfig := range teamConfig.Keys {
			keyConfig.TeamID = teamID
			if err := redisClient.SetKey(key, keyConfig); err != nil {
				return fmt.Errorf("failed to store key %s for team %s: %w", key, teamID, err)
			}
		}
	}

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

func (cs *ConfigServer) sendConfigResponse(w http.ResponseWriter, isReconfiguration bool) {
	if isReconfiguration {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration updated successfully, restarting server"}`))
	} else {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"success","message":"Configuration received and stored successfully"}`))
	}
}
