package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type InitialConfig struct {
	Listen string `json:"listen"`
	Etcd   string `json:"etcd"`
}

type ConfigServer struct {
	server  *http.Server
	gateway *Gateway
}

func NewConfigServer(gateway *Gateway) *ConfigServer {
	return &ConfigServer{
		gateway: gateway,
	}
}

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

	go func() {
		log.Printf("Configuration server started on %s", configPort)
		if err := cs.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Config server error: %v", err)
		}
	}()
}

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

	return r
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

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body: "+err.Error(), http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var initialCfg InitialConfig
	if err := json.Unmarshal(body, &initialCfg); err != nil {
		http.Error(w, "Failed to parse initial JSON config: "+err.Error(), http.StatusBadRequest)
		return
	}

	if initialCfg.Listen == "" || initialCfg.Etcd == "" {
		http.Error(w, "Invalid initial config: 'listen' and 'etcd' are required", http.StatusBadRequest)
		return
	}

	etcdSettings := EtcdSettings{
		Endpoints:          strings.Split(initialCfg.Etcd, ","),
		DialTimeoutSeconds: 5,
	}

	log.Println("Loading Redis configuration from etcd...")
	redisSettings, err := LoadRedisConfigFromEtcd(etcdSettings)
	if err != nil {
		log.Printf("Error loading Redis configuration from etcd: %v", err)
		http.Error(w, "Failed to load Redis config from etcd: "+err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Loading main configuration from etcd...")
	etcdCfg, err := LoadConfigFromEtcd(etcdSettings)
	if err != nil {
		log.Printf("Error loading configuration from etcd: %v", err)
		http.Error(w, "Failed to load config from etcd: "+err.Error(), http.StatusInternalServerError)
		return
	}

	finalCfg := &Config{
		Listen: initialCfg.Listen,
		Redis:  *redisSettings,
		Teams:  etcdCfg.Teams,
		Models: etcdCfg.Models,
		Etcd:   etcdSettings,
	}

	if err := finalCfg.Validate(); err != nil {
		log.Printf("Configuration validation failed: %v", err)
		http.Error(w, "Invalid configuration loaded from etcd: "+err.Error(), http.StatusBadRequest)
		return
	}

	isReconfiguration := cs.gateway.IsConfigured()

	if err := cs.processConfiguration(finalCfg); err != nil {
		log.Printf("Error processing configuration: %v", err)
		http.Error(w, "Failed to process configuration: "+err.Error(), http.StatusInternalServerError)
		return
	}

	log.Println("Configuration successfully loaded from etcd and stored in Redis!")

	w.Header().Set("Content-Type", "application/json")
	cs.sendConfigResponse(w, isReconfiguration)

	cs.gateway.OnConfigReceived(finalCfg, isReconfiguration)
}

func (cs *ConfigServer) processConfiguration(cfg *Config) error {
	log.Println("Initializing Redis client...")
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		return err
	}

	redisClient := GetRedisClient()

	log.Println("Storing teams and keys in Redis...")
	for teamID, teamConfig := range cfg.Teams {
		if err := redisClient.SetTeam(teamID, teamConfig); err != nil {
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
