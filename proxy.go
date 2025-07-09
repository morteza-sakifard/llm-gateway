package main

import (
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

		// Fast JSON parsing - only extract model field
		var bodyData struct {
			Model string `json:"model"`
		}

		if err := json.Unmarshal(bodyBytes, &bodyData); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		if bodyData.Model == "" {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		// Check if user is allowed to use this model
		allowed := false
		for _, allowedModel := range user.Models {
			if allowedModel == bodyData.Model {
				allowed = true
				break
			}
		}
		if !allowed {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		backend := p.getNextProvider(bodyData.Model)
		if backend == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}

		// Modify request body efficiently
		var fullBodyData map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &fullBodyData); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}

		fullBodyData["model"] = backend.Name
		body, err := json.Marshal(fullBodyData)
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

		// Make request
		resp, err := p.Client.Do(req)
		if err != nil {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			log.Println("Backend request error:", err)
			return
		}
		defer resp.Body.Close()

		// Copy response headers
		for name, values := range resp.Header {
			w.Header()[name] = values
		}
		w.WriteHeader(resp.StatusCode)

		// Stream response body efficiently
		io.Copy(w, resp.Body)
	}
}
