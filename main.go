package main

import (
	"log"
	"runtime"
)

func main() {
	// Optimize Go runtime for better performance
	runtime.GOMAXPROCS(runtime.NumCPU())

	log.Println("Starting LLM Gateway...")

	// Initialize and start the gateway
	gateway := NewGateway()
	gateway.Start()
}
