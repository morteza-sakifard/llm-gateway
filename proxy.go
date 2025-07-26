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
	"time"
)

type BackendProxy struct {
	Redis      *RedisConfig
	Client     *http.Client
	bufferPool sync.Pool
}

func NewBackendProxy(redis *RedisConfig) *BackendProxy {
	return &BackendProxy{
		Redis: redis,
		Client: &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:           1000,
				MaxIdleConnsPerHost:    500,
				IdleConnTimeout:        300 * time.Second,
				DisableKeepAlives:      false,
				DisableCompression:     false,
				WriteBufferSize:        32 * 1024,
				ReadBufferSize:         32 * 1024,
				MaxResponseHeaderBytes: 64 * 1024,
			},
			Timeout: 120 * time.Second,
		},
		bufferPool: sync.Pool{
			New: func() interface{} {
				return make([]byte, 0, 4096)
			},
		},
	}
}

func (p *BackendProxy) getNextProvider(modelName string) *ProviderConfig {
	model, err := p.Redis.GetModel(modelName)
	if err != nil {
		log.Printf("Error getting model %s: %v", modelName, err)
		return nil
	}

	counter, err := p.Redis.IncrementProviderCounter(modelName)
	if err != nil {
		log.Printf("Error incrementing provider counter for %s: %v", modelName, err)
		return &model.Providers[0] // Fallback to first provider
	}

	providers := model.Providers
	providerID := (counter - 1) % uint64(len(providers))
	return &providers[providerID]
}

func (p *BackendProxy) ProxyHandler(limiter *RateLimiterStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Fast path: check authorization first
		apiKey := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		keyConfig, err := p.Redis.GetKey(apiKey)
		if err != nil {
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

		// Check if key is allowed to use this model
		allowed := false
		for _, allowedModel := range keyConfig.Models {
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

		// Check if streaming is enabled and if the user originally requested usage data
		isStreaming := false
		if stream, ok := bodyData["stream"].(bool); ok && stream {
			isStreaming = true
		}

		userWantsUsage := false
		if isStreaming {
			// Check user's original request for the include_usage flag
			if streamOptions, ok := bodyData["stream_options"].(map[string]interface{}); ok {
				if includeUsage, ok := streamOptions["include_usage"].(bool); ok && includeUsage {
					userWantsUsage = true
				}
			}

			// Always force include_usage for the backend request to get metrics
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
			p.handleStreamingResponse(w, resp, apiKey, originalModelName, limiter, userWantsUsage)
		} else {
			p.handleChatResponse(w, resp, apiKey, originalModelName, limiter)
		}
	}
}

func (p *BackendProxy) handleStreamingResponse(w http.ResponseWriter, resp *http.Response, apiKey, modelName string, limiter *RateLimiterStore, userWantsUsage bool) {
	// Copy response headers
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)

	// Create a scanner to read the response line by line
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		isUsageChunk := false

		// Check for usage information in streaming response to update internal stats
		if strings.HasPrefix(line, "data: ") && !strings.HasPrefix(line, "data: [DONE]") {
			if promptTokens, completionTokens, hasUsage, err := limiter.parseUsageFromStreamChunk(line); err == nil && hasUsage {
				isUsageChunk = true
				if err := limiter.UpdateUsageCost(apiKey, promptTokens, completionTokens, modelName); err != nil {
					log.Printf("Error updating token usage: %v", err)
				}
			}
		}

		if isUsageChunk && !userWantsUsage {
			continue
		}

		// Write the line to the response writer
		if _, err := w.Write([]byte(line + "\n")); err != nil {
			log.Printf("Error writing streaming response: %v", err)
			return
		}

		// Flush the response to ensure immediate delivery
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}

	// Check for scanner errors
	if err := scanner.Err(); err != nil {
		log.Printf("Error reading streaming response: %v", err)
	}
}

func (p *BackendProxy) handleChatResponse(w http.ResponseWriter, resp *http.Response, apiKey, modelName string, limiter *RateLimiterStore) {
	// Read response body first to extract usage information
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("Error reading response body: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	// Extract usage information and update token usage
	if promptTokens, completionTokens, err := limiter.parseUsageFromResponse(responseBody); err == nil {
		if err := limiter.UpdateUsageCost(apiKey, promptTokens, completionTokens, modelName); err != nil {
			log.Printf("Error updating token usage: %v", err)
		}
	} else {
		log.Printf("Error parsing usage from response: %v", err)
	}

	var jsonResponse map[string]interface{}
	if err := json.Unmarshal(responseBody, &jsonResponse); err == nil {
		jsonResponse["model"] = modelName

		modifiedBody, err := json.Marshal(jsonResponse)
		if err != nil {
			log.Printf("Error marshalling modified response body: %v", err)
		} else {
			responseBody = modifiedBody
		}
	} else {
		log.Printf("Response is not valid JSON, passing it through without modification: %v", err)
	}

	// Copy response headers
	for name, values := range resp.Header {
		w.Header()[name] = values
	}

	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)

	// Write modified response body
	if _, err := w.Write(responseBody); err != nil {
		log.Printf("Error writing response body: %v", err)
	}
}

// ListAvailableModelsHandler handles requests to list models available for a key.
func (p *BackendProxy) ListAvailableModelsHandler(w http.ResponseWriter, r *http.Request) {
	apiKey := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")

	keyConfig, err := p.Redis.GetKey(apiKey)
	if err != nil {
		http.Error(w, "Unauthorized: Invalid API key", http.StatusUnauthorized)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(keyConfig.Models); err != nil {
		log.Printf("Error encoding model list response: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}
