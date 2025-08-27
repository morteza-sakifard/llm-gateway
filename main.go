package main

import (
	"context"
	"flag"
	"fmt"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/pkg/etcdconfig"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	clientv3 "go.etcd.io/etcd/client/v3"
)

const etcdConfigPrefix = "/llm-gateway"

func main() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Error loading .env file, using environment variables if set: %v", err)
	}

	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")

	port := flag.String("port", "", "Port for the gateway to listen on (e.g., 8080)")
	etcdEndpoints := flag.String("etcd", "", "Comma-separated list of etcd endpoint(s) (e.g., localhost:2379)")
	flag.Parse()

	if *port == "" || *etcdEndpoints == "" {
		fmt.Println("Error: --port and --etcd flags are required.")
		flag.Usage()
		os.Exit(1)
	}

	etcdSettings := EtcdSettings{
		Endpoints:          strings.Split(*etcdEndpoints, ","),
		DialTimeoutSeconds: 5,
	}

	loader, err := etcdconfig.New(clientv3.Config{
		Endpoints:   etcdSettings.Endpoints,
		DialTimeout: time.Duration(etcdSettings.DialTimeoutSeconds) * time.Second,
	})
	if err != nil {
		log.Fatalf("FATAL: Failed to create etcd config loader: %v", err)
	}
	defer loader.Close()

	var cfg Config
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	log.Println("Loading initial configuration from etcd...")
	if err := loader.Load(ctx, etcdConfigPrefix, &cfg); err != nil {
		log.Fatalf("FATAL: Failed to load config from etcd: %v", err)
	}

	cfg.Listen = ":" + *port
	cfg.Etcd = etcdSettings

	if err := cfg.Validate(); err != nil {
		log.Fatalf("FATAL: Configuration validation failed: %v", err)
	}

	if err := processConfiguration(&cfg); err != nil {
		log.Fatalf("FATAL: Failed to process and store initial configuration in Redis: %v", err)
	}
	log.Println("Configuration successfully loaded from etcd and stored in Redis!")

	onChange := func() {
		log.Println("Configuration changed in etcd, re-processing and syncing to Redis...")
		if err := cfg.Validate(); err != nil {
			log.Printf("ERROR: Updated configuration is invalid, skipping update: %v", err)
			return
		}
		if err := processConfiguration(&cfg); err != nil {
			log.Printf("ERROR: Failed to sync updated configuration to Redis: %v", err)
		} else {
			log.Println("Successfully synced configuration changes to Redis.")
		}
	}

	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()

	errChan, err := loader.Watch(watchCtx, etcdConfigPrefix, &cfg, onChange)
	if err != nil {
		log.Fatalf("FATAL: Could not start etcd watcher: %v", err)
	}
	go func() {
		for watchErr := range errChan {
			log.Printf("ERROR: etcd watcher failed: %v. Attempting to reconnect...", watchErr)
		}
		log.Println("WARN: etcd watcher has stopped.")
	}()

	limiterStore := NewRateLimiterStore(GetRedisClient())
	router := SetupRouter(limiterStore)

	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           router,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Main proxy server started on %s", cfg.Listen)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Main server error: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exiting")
}

// processConfiguration populates Redis with the config from the in-memory struct.
func processConfiguration(cfg *Config) error {
	log.Println("Initializing/Updating Redis client...")
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		return fmt.Errorf("failed to initialize Redis client: %w", err)
	}

	redisClient := GetRedisClient()

	log.Println("Storing teams and keys in Redis...")
	for teamID, teamConfig := range cfg.Teams {
		for key, keyConfig := range teamConfig.Keys {
			keyConfig.TeamID = teamID
			if err := redisClient.SetKey(key, keyConfig); err != nil {
				return fmt.Errorf("failed to store key %s for team %s: %w", key, teamID, err)
			}
		}

		if err := redisClient.SetTeam(teamID, teamConfig); err != nil {
			return fmt.Errorf("failed to store team %s: %w", teamID, err)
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
