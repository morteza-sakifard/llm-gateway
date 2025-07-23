package main

import (
	"github.com/joho/godotenv"
	"log"
	"runtime"
)

func main() {
	err := godotenv.Load()
	if err != nil {
		log.Printf("Error loading .env file, using environment variables if set: %v", err)
	}

	// Optimize Go runtime for better performance
	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")

	// Initialize and start the gateway
	gateway := NewGateway()
	gateway.Start()
}
