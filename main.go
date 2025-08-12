package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
)

func main() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Error loading .env file, using environment variables if set: %v", err)
	}

	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")

	// Command Line Flag Parsing
	port := flag.String("port", "", "Port for the gateway to listen on (e.g., 8080)")
	etcdEndpoints := flag.String("etcd", "", "Comma-separated list of etcd endpoint(s) (e.g., localhost:2379)")
	flag.Parse()

	if *port == "" || *etcdEndpoints == "" {
		fmt.Println("Error: --port and --etcd flags are required.")
		flag.Usage()
		os.Exit(1)
	}

	listenAddr := ":" + *port

	// Configuration Loading from etcd
	etcdSettings := EtcdSettings{
		Endpoints:          strings.Split(*etcdEndpoints, ","),
		DialTimeoutSeconds: 5,
	}

	log.Println("Loading Redis configuration from etcd...")
	redisSettings, err := LoadRedisConfigFromEtcd(etcdSettings)
	if err != nil {
		log.Fatalf("FATAL: Failed to load Redis config from etcd: %v", err)
	}

	log.Println("Loading main configuration from etcd...")
	etcdCfg, err := LoadConfigFromEtcd(etcdSettings)
	if err != nil {
		log.Fatalf("FATAL: Failed to load main config from etcd: %v", err)
	}

	finalCfg := &Config{
		Listen: listenAddr,
		Redis:  *redisSettings,
		Teams:  etcdCfg.Teams,
		Models: etcdCfg.Models,
		Etcd:   etcdSettings,
	}

	if err := finalCfg.Validate(); err != nil {
		log.Fatalf("FATAL: Configuration validation failed: %v", err)
	}

	// Initializing Redis and Populating with Config
	log.Println("Initializing Redis client...")
	if err := InitializeRedisClient(finalCfg.Redis); err != nil {
		log.Fatalf("FATAL: Failed to initialize Redis client: %v", err)
	}

	if err := processConfiguration(finalCfg); err != nil {
		log.Fatalf("FATAL: Failed to process and store configuration in Redis: %v", err)
	}
	log.Println("Configuration successfully loaded from etcd and stored in Redis!")

	// Starting ETCD Watcher
	go func() {
		watcher, err := NewConfigWatcher(finalCfg.Etcd, GetRedisClient())
		if err != nil {
			log.Fatalf("FATAL: Could not start etcd watcher: %v", err)
			return
		}
		watcher.Start()
		log.Println("WARN: etcd watcher has stopped unexpectedly.")
	}()

	// Starting Main Server
	limiterStore := NewRateLimiterStore(GetRedisClient())
	router := SetupRouter(limiterStore)

	server := &http.Server{
		Addr:              finalCfg.Listen,
		Handler:           router,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Main proxy server started on %s", finalCfg.Listen)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Main server error: %v", err)
		}
	}()

	// Graceful Shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exiting")
}

// processConfiguration populates Redis with the initial config from etcd.
func processConfiguration(cfg *Config) error {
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
