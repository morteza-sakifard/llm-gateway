package main

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

type VLLMProxy struct {
	backends []VLLMBackend
	counter  map[string]int
	mutex    sync.Mutex
}

func NewVLLMProxy(backends []VLLMBackend) *VLLMProxy {
	return &VLLMProxy{
		backends: backends,
		counter:  make(map[string]int),
	}
}

func (p *VLLMProxy) getNextBackend(llmID string) *VLLMBackend {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	// Filter backends for this LLM
	var candidates []VLLMBackend
	for _, b := range p.backends {
		if b.LLMID == llmID {
			candidates = append(candidates, b)
		}
	}

	if len(candidates) == 0 {
		return nil
	}

	idx := p.counter[llmID] % len(candidates)
	p.counter[llmID]++
	return &candidates[idx]
}

func (p *VLLMProxy) ProxyHandler(cfg *Config, limiter *RateLimiterStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		apiKey := r.Header.Get("Authorization")
		userCfg, exists := cfg.UserTokens[apiKey]
		if !exists {
			http.Error(w, "Invalid API Key", http.StatusUnauthorized)
			return
		}

		// Expect path like: /v1/{llmID}/rest/of/path
		pathParts := strings.SplitN(r.URL.Path, "/", 4)
		if len(pathParts) < 3 {
			http.Error(w, "Invalid LLM path", http.StatusBadRequest)
			return
		}

		llmID := pathParts[2]
		allowed := false
		for _, llm := range userCfg.EnabledLLMs {
			if llm == llmID {
				allowed = true
				break
			}
		}

		if !allowed {
			http.Error(w, "LLM not allowed for this user", http.StatusForbidden)
			return
		}

		backend := p.getNextBackend(llmID)
		if backend == nil {
			http.Error(w, "No backend available for LLM", http.StatusServiceUnavailable)
			return
		}

		// Rewrite path: remove /v1/{llmID} prefix before forwarding
		targetPath := "/v1"
		if len(pathParts) == 4 {
			targetPath += "/" + pathParts[3]
		}

		targetURL, _ := url.Parse(backend.URL + targetPath)
		req, err := http.NewRequest(r.Method, targetURL.String(), r.Body)
		if err != nil {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}

		// Copy headers and replace with backend token
		for name, values := range r.Header {
			for _, value := range values {
				req.Header.Add(name, value)
			}
		}
		req.Header.Set("Authorization", backend.Token)

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, "Backend Error", http.StatusBadGateway)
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
