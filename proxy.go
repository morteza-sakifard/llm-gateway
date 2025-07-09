package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type BackendProxy struct {
	Models     map[string]ModelConfig
	Counters   map[string]*uint64
	Client     *http.Client
	bufferPool sync.Pool
}

func NewBackendProxy(models map[string]ModelConfig) *BackendProxy {
	counters := make(map[string]*uint64)
	for modelName := range models {
		counter := uint64(0)
		counters[modelName] = &counter
	}

	return &BackendProxy{
		Models:   models,
		Counters: counters,
		Client: &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:           1000,
				MaxIdleConnsPerHost:    500,
				IdleConnTimeout:        300 * time.Second,
				DisableKeepAlives:      false,
				DisableCompression:     false,
				WriteBufferSize:        32 * 1024, // 32KB write buffer
				ReadBufferSize:         32 * 1024, // 32KB read buffer
				MaxResponseHeaderBytes: 64 * 1024, // 64KB max response headers
			},
			Timeout: 120 * time.Second,
		},
		bufferPool: sync.Pool{
			New: func() interface{} {
				return make([]byte, 0, 4096) // Pre-allocate 4KB buffers
			},
		},
	}
}

func (p *BackendProxy) getNextProvider(modelName string) *ProviderConfig {
	counter := p.Counters[modelName]
	providers := p.Models[modelName].Providers

	providerID := atomic.AddUint64(counter, 1) % uint64(len(providers))
	return &providers[providerID]
}

func (p *BackendProxy) ProxyHandler(cfg *Config, limiter *RateLimiterStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Fast path: check authorization first
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		user, exists := cfg.Users[token]
		if !exists {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// Get buffer from pool
		buf := p.bufferPool.Get().([]byte)
		defer p.bufferPool.Put(buf[:0])

		// Read body efficiently
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		r.Body.Close()

		// Parse the full request body to check for streaming
		var bodyData map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &bodyData); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		// Extract model name
		modelName, ok := bodyData["model"].(string)
		if !ok || modelName == "" {
			http.Error(w, "Bad Request: model field is required", http.StatusBadRequest)
			return
		}

		// Check if user is allowed to use this model
		allowed := false
		for _, allowedModel := range user.Models {
			if allowedModel == modelName {
				allowed = true
				break
			}
		}
		if !allowed {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		backend := p.getNextProvider(modelName)
		if backend == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}

		// Check if streaming is enabled
		isStreaming := false
		if stream, ok := bodyData["stream"].(bool); ok && stream {
			isStreaming = true
		}

		// Set stream in the main request body if streaming is detected
		if isStreaming {
			bodyData["stream"] = true
			bodyData["stream_options"] = map[string]interface{}{
				"include_usage": true,
			}
		}

		// Replace model name with backend model name
		originalModelName := modelName
		bodyData["model"] = backend.Name

		// Marshal the modified request body
		body, err := json.Marshal(bodyData)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}

		// Create request with optimized settings
		targetURL := backend.URL + r.URL.Path
		req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(body))
		if err != nil {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			log.Println("Request creation error:", err)
			return
		}

		// Copy headers efficiently
		req.Header = r.Header.Clone()
		req.Header.Set("Authorization", "Bearer "+backend.Token)
		req.Header.Set("Content-Length", string(rune(len(body))))
		req.Header.Set("Content-Type", "application/json")

		// Make request
		resp, err := p.Client.Do(req)
		if err != nil {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			log.Println("Backend request error:", err)
			return
		}
		defer resp.Body.Close()

		// Handle streaming response
		if isStreaming {
			p.handleStreamingResponse(w, resp, token, originalModelName, limiter)
		} else {
			p.handleChatResponse(w, resp, token, originalModelName, limiter)
		}
	}
}

func (p *BackendProxy) handleStreamingResponse(w http.ResponseWriter, resp *http.Response, token, modelName string, limiter *RateLimiterStore) {
	// Set headers for streaming
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

	// Copy other headers from response
	for name, values := range resp.Header {
		if name != "Content-Type" && name != "Content-Length" && name != "Transfer-Encoding" {
			w.Header()[name] = values
		}
	}

	w.WriteHeader(resp.StatusCode)

	// Create a scanner to read line by line
	scanner := bufio.NewScanner(resp.Body)
	flusher, ok := w.(http.Flusher)
	if !ok {
		log.Println("Streaming not supported")
		return
	}

	for scanner.Scan() {
		line := scanner.Text()

		// Skip empty lines
		if strings.TrimSpace(line) == "" {
			continue
		}

		// Check for usage information in streaming response
		if strings.HasPrefix(line, "data: ") && !strings.HasPrefix(line, "data: [DONE]") {
			if promptTokens, completionTokens, hasUsage, err := limiter.parseUsageFromStreamChunk(line); err == nil && hasUsage {
				// Update token usage
				if err := limiter.UpdateTokenUsage(token, promptTokens, completionTokens, modelName); err != nil {
					log.Printf("Error updating token usage: %v", err)
				}
			}
		}

		// Write the line to the response
		if _, err := w.Write([]byte(line + "\n")); err != nil {
			log.Printf("Error writing streaming response: %v", err)
			return
		}

		// Flush the response to send it immediately
		flusher.Flush()

		// Check if this is the final message
		if strings.HasPrefix(line, "data: [DONE]") {
			break
		}
	}

	if err := scanner.Err(); err != nil {
		log.Printf("Error reading streaming response: %v", err)
	}
}

func (p *BackendProxy) handleChatResponse(w http.ResponseWriter, resp *http.Response, token, modelName string, limiter *RateLimiterStore) {
	// Read response body first to extract usage information
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("Error reading response body: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	// Extract usage information and update token usage
	if promptTokens, completionTokens, err := limiter.parseUsageFromResponse(responseBody); err == nil {
		if err := limiter.UpdateTokenUsage(token, promptTokens, completionTokens, modelName); err != nil {
			log.Printf("Error updating token usage: %v", err)
		}
	} else {
		log.Printf("Error parsing usage from response: %v", err)
	}

	// Copy response headers
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)

	// Write response body
	if _, err := w.Write(responseBody); err != nil {
		log.Printf("Error writing response body: %v", err)
	}
}
