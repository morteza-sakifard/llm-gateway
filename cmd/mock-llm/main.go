// Command mock-llm runs the OpenAI-compatible mock LLM backend that ships
// with the gateway. Point a gateway model provider at it to test the full
// request path without real model credentials.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/mockllm"
)

type serverConfig struct {
	port     int
	minToken int
	maxToken int
}

func parseConfig() serverConfig {
	var cfg serverConfig
	flag.IntVar(&cfg.port, "port", 8080, "Port to run the server on")
	flag.IntVar(&cfg.port, "p", 8080, "Port to run the server on (shorthand)")
	flag.IntVar(&cfg.minToken, "min-token", 50, "Minimum number of tokens in response")
	flag.IntVar(&cfg.maxToken, "max-token", 150, "Maximum number of tokens in response")
	flag.Parse()
	return cfg
}

func main() {
	cfg := parseConfig()

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.port),
		Handler:           mockllm.NewServer(mockllm.NewService(cfg.minToken, cfg.maxToken)).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Starting Mock LLM Server on port %d", cfg.port)
		log.Printf("Token range: %d - %d", cfg.minToken, cfg.maxToken)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	log.Println("Shutting down mock LLM server...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}
}
