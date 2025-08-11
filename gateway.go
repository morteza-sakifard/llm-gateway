package main

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

type Gateway struct {
	config         *Config
	etcdSettings   EtcdSettings
	configReceived bool
	configMutex    sync.RWMutex
	mainServer     *http.Server
	configServer   *ConfigServer
	configWaitChan chan struct{}
	shutdownChan   chan struct{}
}

func NewGateway() *Gateway {
	return &Gateway{
		configWaitChan: make(chan struct{}),
		shutdownChan:   make(chan struct{}),
	}
}

// Start begins the gateway operation
func (g *Gateway) Start() {
	log.Println("Waiting for configuration via POST /config endpoint...")

	g.startConfigServer()

	<-g.configWaitChan
	log.Println("Configuration received! Initializing main server...")

	for {
		g.startMainServer()

		<-g.shutdownChan

		g.shutdownMainServer()

		g.configMutex.RLock()
		shouldRestart := g.configReceived
		g.configMutex.RUnlock()

		if shouldRestart {
			log.Println("Restarting main server with new configuration...")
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

	limiterStore := NewRateLimiterStore(redisClient)

	r := SetupRouter(limiterStore)

	g.mainServer = &http.Server{
		Addr:              g.config.Listen,
		Handler:           r,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       120 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Main proxy server started on %s", g.config.Listen)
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
func (g *Gateway) OnConfigReceived(cfg *Config, isReconfiguration bool) {
	g.configMutex.Lock()
	g.configReceived = true
	g.config = cfg
	g.etcdSettings = cfg.Etcd
	g.configMutex.Unlock()

	if !isReconfiguration {
		go func() {
			watcher, err := NewConfigWatcher(g.etcdSettings, GetRedisClient())
			if err != nil {
				log.Fatalf("FATAL: Could not start etcd watcher: %v", err)
				return
			}
			watcher.Start()
			log.Println("WARN: etcd watcher has stopped unexpectedly.")
		}()

		close(g.configWaitChan)

	} else {
		go func() {
			time.Sleep(100 * time.Millisecond)
			g.shutdownChan <- struct{}{}
		}()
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
