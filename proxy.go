package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

type BackendProxy struct {
	Models  map[string]ModelConfig
	Counter map[string]int
	Mutex   sync.Mutex
}

func NewBackendProxy(models map[string]ModelConfig) *BackendProxy {
	return &BackendProxy{
		Models:  models,
		Counter: make(map[string]int),
	}
}

func (p *BackendProxy) getNextProvider(id string) *ProviderConfig {
	p.Mutex.Lock()
	defer p.Mutex.Unlock()

	providerID := p.Counter[id] % len(p.Models[id].Providers)
	p.Counter[id]++
	return &p.Models[id].Providers[providerID]
}

func (p *BackendProxy) ProxyHandler(cfg *Config, limiter *RateLimiterStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		user, exists := cfg.Users[token]
		if !exists {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
			return
		}

		// Read the original request body
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}
		r.Body.Close()

		// Parse JSON to extract the "model" field
		var bodyData map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &bodyData); err != nil {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}

		modelNameRaw, ok := bodyData["model"]
		if !ok {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
			return
		}

		modelName, ok := modelNameRaw.(string)
		if !ok {
			http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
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
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}

		backend := p.getNextProvider(modelName)
		if backend == nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}

		// Change public model name with internal
		bodyData["model"] = backend.Name
		body, err := json.Marshal(bodyData)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}

		targetURL := backend.URL + r.URL.Path
		req, err := http.NewRequest(r.Method, targetURL, bytes.NewReader(body))

		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return
		}

		// Copy headers and replace with backend token
		for name, values := range r.Header {
			for _, value := range values {
				req.Header.Add(name, value)
			}
		}
		req.Header.Set("Authorization", "Bearer "+backend.Token)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for name, values := range resp.Header {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}
}
