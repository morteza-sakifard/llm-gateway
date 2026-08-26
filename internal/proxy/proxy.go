// Package proxy forwards OpenAI-compatible chat requests to backend LLM
// providers. It selects a provider per model with round-robin balancing,
// rewrites the public model name to the provider's name, and records token
// usage for both streaming and non-streaming responses.
package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/auth"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/config"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/llmapi"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/ratelimit"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/storage"
)

// requestTimeout bounds a single upstream call.
const requestTimeout = 120 * time.Second

// BackendProxy is an OpenAI-compatible reverse proxy over Redis-configured
// providers.
type BackendProxy struct {
	store  *storage.Store
	client *http.Client
}

// NewBackendProxy creates a proxy with a keep-alive transport tuned for many
// concurrent long-lived streaming calls.
func NewBackendProxy(store *storage.Store) *BackendProxy {
	return &BackendProxy{
		store: store,
		client: &http.Client{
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
			Timeout: requestTimeout,
		},
	}
}

// getNextProvider picks the next provider of a model in round-robin order;
// falls back to the first provider if the shared counter cannot be read.
func (p *BackendProxy) getNextProvider(modelName string) *config.ProviderConfig {
	model, err := p.store.GetModel(modelName)
	if err != nil {
		log.Printf("Error getting model %s: %v", modelName, err)
		return nil
	}

	counter, err := p.store.IncrementProviderCounter(modelName)
	if err != nil {
		log.Printf("Error incrementing provider counter for %s: %v", modelName, err)
		return &model.Providers[0]
	}
	return &model.Providers[(counter-1)%uint64(len(model.Providers))]
}

// ProxyHandler is the main entry point: it authorizes the key, validates the
// requested model, rewrites and forwards the request, and relays the answer
// back while accounting usage.
func (p *BackendProxy) ProxyHandler(limiter *ratelimit.Limiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		apiKey := auth.BearerToken(r)

		keyCfg, err := p.store.GetKey(apiKey)
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		r.Body.Close()

		var bodyData map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &bodyData); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		modelName, ok := bodyData["model"].(string)
		if !ok || modelName == "" {
			http.Error(w, "Bad Request: model field is required", http.StatusBadRequest)
			return
		}
		if !ratelimit.ModelAllowed(keyCfg, modelName) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		backend := p.getNextProvider(modelName)
		if backend == nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}

		isStreaming := false
		if stream, ok := bodyData["stream"].(bool); ok && stream {
			isStreaming = true
		}

		userWantsUsage := false
		if isStreaming {
			if streamOptions, ok := bodyData["stream_options"].(map[string]interface{}); ok {
				if includeUsage, ok := streamOptions["include_usage"].(bool); ok && includeUsage {
					userWantsUsage = true
				}
			}

			// Always ask the backend for usage so the gateway can account it;
			// the usage chunk is stripped below unless the user asked for it.
			bodyData["stream"] = true
			bodyData["stream_options"] = map[string]interface{}{"include_usage": true}
		}

		bodyData["model"] = backend.Name
		body, err := json.Marshal(bodyData)
		if err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}

		targetURL := backend.URL + r.URL.Path
		req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(body))
		if err != nil {
			log.Println("Request creation error:", err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}

		req.Header = r.Header.Clone()
		req.Header.Set("Authorization", "Bearer "+backend.Token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := p.client.Do(req)
		if err != nil {
			log.Println("Backend request error:", err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		if isStreaming {
			p.handleStreamingResponse(w, resp, apiKey, modelName, limiter, userWantsUsage)
		} else {
			p.handleChatResponse(w, resp, apiKey, modelName, limiter)
		}
	}
}

// handleStreamingResponse relays SSE chunks one by one, updating usage from
// the final usage chunk (forced on the backend) and hiding that chunk from
// clients which did not ask for it.
func (p *BackendProxy) handleStreamingResponse(
	w http.ResponseWriter,
	resp *http.Response,
	apiKey, modelName string,
	limiter *ratelimit.Limiter,
	userWantsUsage bool,
) {
	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.WriteHeader(resp.StatusCode)

	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()

		isUsageChunk := false
		if strings.HasPrefix(line, "data: ") && line != "data: [DONE]" {
			if promptTokens, completionTokens, hasUsage, err := llmapi.ParseStreamUsage(line); err == nil && hasUsage {
				isUsageChunk = true
				if err := limiter.UpdateTokenUsage(apiKey, promptTokens, completionTokens); err != nil {
					log.Printf("Error updating token usage: %v", err)
				}
			}
		}

		if isUsageChunk && !userWantsUsage {
			continue
		}

		if _, err := w.Write([]byte(line + "\n")); err != nil {
			log.Printf("Error writing streaming response: %v", err)
			return
		}
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}
	if err := scanner.Err(); err != nil {
		log.Printf("Error reading streaming response: %v", err)
	}
}

// handleChatResponse buffers a non-streaming response, accounts its usage and
// rewrites the model field back to the public name before replying.
func (p *BackendProxy) handleChatResponse(
	w http.ResponseWriter,
	resp *http.Response,
	apiKey, modelName string,
	limiter *ratelimit.Limiter,
) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Printf("Error reading response body: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	promptTokens, completionTokens, parseErr := llmapi.ParseUsage(responseBody)
	if parseErr != nil {
		log.Printf("Error parsing usage from response: %v", parseErr)
	} else if err := limiter.UpdateTokenUsage(apiKey, promptTokens, completionTokens); err != nil {
		log.Printf("Error updating token usage: %v", err)
	}

	var jsonResponse map[string]interface{}
	if err := json.Unmarshal(responseBody, &jsonResponse); err == nil {
		jsonResponse["model"] = modelName
		if modifiedBody, err := json.Marshal(jsonResponse); err == nil {
			responseBody = modifiedBody
		} else {
			log.Printf("Error marshalling modified response body: %v", err)
		}
	} else {
		log.Printf("Response is not valid JSON, passing it through without modification: %v", err)
	}

	for name, values := range resp.Header {
		w.Header()[name] = values
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)

	if _, err := w.Write(responseBody); err != nil {
		log.Printf("Error writing response body: %v", err)
	}
}

// ListAvailableModelsHandler answers GET /v1/models with the model list the
// calling key is allowed to use.
func (p *BackendProxy) ListAvailableModelsHandler(w http.ResponseWriter, r *http.Request) {
	keyCfg, err := p.store.GetKey(auth.BearerToken(r))
	if err != nil {
		http.Error(w, "Unauthorized: Invalid API key", http.StatusUnauthorized)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(keyCfg.Models); err != nil {
		log.Printf("Error encoding model list response: %v", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}
