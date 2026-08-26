// Package admin exposes the management API: inspection of teams, keys,
// models and usage counters stored in Redis, plus live health probing of
// every configured backend provider.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/config"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/storage"
)

// Provider health status values.
const (
	StatusHealthy   = "healthy"
	StatusUnhealthy = "unhealthy"
	StatusError     = "error"
)

// healthCheckTimeout bounds a single provider probe.
const healthCheckTimeout = 10 * time.Second

// ProviderHealthStatus is the outcome of probing one backend provider.
type ProviderHealthStatus struct {
	Name         string        `json:"name"`
	URL          string        `json:"url"`
	Status       string        `json:"status"`
	ResponseTime time.Duration `json:"response_time_ms"`
	Error        string        `json:"error,omitempty"`
	StatusCode   int           `json:"status_code,omitempty"`
}

// ModelHealthStatus aggregates provider probes of one model.
type ModelHealthStatus struct {
	Name      string                 `json:"name"`
	Status    string                 `json:"status"`
	Providers []ProviderHealthStatus `json:"providers"`
}

// HealthCheckReport is the full result of a model fleet probe.
type HealthCheckReport struct {
	Timestamp      time.Time           `json:"timestamp"`
	TotalModels    int                 `json:"total_models"`
	HealthyCount   int                 `json:"healthy_models"`
	UnhealthyCount int                 `json:"unhealthy_models"`
	Models         []ModelHealthStatus `json:"models"`
}

// AdminHandler implements the /admin HTTP API.
type AdminHandler struct {
	store      *storage.Store
	httpClient *http.Client
}

// New creates an admin handler over a store.
func New(store *storage.Store) *AdminHandler {
	return &AdminHandler{
		store:      store,
		httpClient: &http.Client{Timeout: healthCheckTimeout},
	}
}

func respondJSON(w http.ResponseWriter, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(payload)
}

// GetTeam returns one team together with its keys.
func (a *AdminHandler) GetTeam(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	if teamID == "" {
		http.Error(w, "Team ID is required", http.StatusBadRequest)
		return
	}

	team, err := a.store.GetTeam(teamID)
	if err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}

	allKeys, err := a.store.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to retrieve keys", http.StatusInternalServerError)
		return
	}

	associatedKeys := make(map[string]config.KeyConfig)
	for keyName, keyCfg := range allKeys {
		if keyCfg.TeamID == teamID {
			associatedKeys[keyName] = keyCfg
		}
	}
	team.Keys = associatedKeys

	respondJSON(w, team)
}

// ListTeams returns all teams.
func (a *AdminHandler) ListTeams(w http.ResponseWriter, r *http.Request) {
	teams, err := a.store.GetAllTeams()
	if err != nil {
		http.Error(w, "Failed to get teams", http.StatusInternalServerError)
		return
	}
	respondJSON(w, teams)
}

// GetKey returns a single API key configuration.
func (a *AdminHandler) GetKey(w http.ResponseWriter, r *http.Request) {
	keyCfg, err := a.store.GetKey(chi.URLParam(r, "key"))
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	respondJSON(w, keyCfg)
}

// ListAllKeys returns all API keys.
func (a *AdminHandler) ListAllKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := a.store.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to get keys", http.StatusInternalServerError)
		return
	}
	respondJSON(w, keys)
}

// GetModel returns a single model configuration.
func (a *AdminHandler) GetModel(w http.ResponseWriter, r *http.Request) {
	modelName := chi.URLParam(r, "name")
	if modelName == "" {
		http.Error(w, "Model name is required", http.StatusBadRequest)
		return
	}
	model, err := a.store.GetModel(modelName)
	if err != nil {
		http.Error(w, "Model not found", http.StatusNotFound)
		return
	}
	respondJSON(w, model)
}

// ListModels returns all models.
func (a *AdminHandler) ListModels(w http.ResponseWriter, r *http.Request) {
	models, err := a.store.GetAllModels()
	if err != nil {
		http.Error(w, "Failed to get models", http.StatusInternalServerError)
		return
	}
	respondJSON(w, models)
}

// GetKeyUsage returns the usage counters of one key.
func (a *AdminHandler) GetKeyUsage(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}
	usage, err := a.store.GetKeyUsage(key)
	if err != nil {
		http.Error(w, "Failed to get key usage", http.StatusInternalServerError)
		return
	}
	respondJSON(w, usage)
}

// GetAllUsage returns usage counters of every known key.
func (a *AdminHandler) GetAllUsage(w http.ResponseWriter, r *http.Request) {
	keys, err := a.store.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to get keys", http.StatusInternalServerError)
		return
	}

	allUsage := make(map[string]*storage.Usage)
	for key := range keys {
		usage, err := a.store.GetKeyUsage(key)
		if err != nil {
			continue
		}
		allUsage[key] = usage
	}
	respondJSON(w, allUsage)
}

// HealthCheck verifies gateway <-> Redis connectivity.
func (a *AdminHandler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	if err := a.store.Ping(); err != nil {
		http.Error(w, "Redis connection failed", http.StatusServiceUnavailable)
		return
	}
	respondJSON(w, map[string]string{"status": StatusHealthy, "redis": "connected"})
}

// CheckAllModelsHealth probes every provider of every model concurrently and
// reports per-model/per-provider reachability.
func (a *AdminHandler) CheckAllModelsHealth(w http.ResponseWriter, r *http.Request) {
	models, err := a.store.GetAllModels()
	if err != nil {
		http.Error(w, "Failed to get models", http.StatusInternalServerError)
		return
	}

	report := HealthCheckReport{
		Timestamp:   time.Now(),
		TotalModels: len(models),
		Models:      make([]ModelHealthStatus, 0, len(models)),
	}

	resultChan := make(chan ModelHealthStatus, len(models))
	var wg sync.WaitGroup
	for modelName, modelConfig := range models {
		wg.Add(1)
		go func(name string, cfg config.ModelConfig) {
			defer wg.Done()
			resultChan <- a.testModelHealth(name, cfg)
		}(modelName, modelConfig)
	}
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	for status := range resultChan {
		report.Models = append(report.Models, status)
		if status.Status == StatusHealthy {
			report.HealthyCount++
		} else {
			report.UnhealthyCount++
		}
	}
	respondJSON(w, report)
}

func (a *AdminHandler) testModelHealth(modelName string, model config.ModelConfig) ModelHealthStatus {
	status := ModelHealthStatus{
		Name:      modelName,
		Providers: make([]ProviderHealthStatus, 0, len(model.Providers)),
	}

	healthyProviders := 0
	for _, provider := range model.Providers {
		providerStatus := a.testProviderHealth(provider)
		status.Providers = append(status.Providers, providerStatus)
		if providerStatus.Status == StatusHealthy {
			healthyProviders++
		}
	}
	if healthyProviders > 0 {
		status.Status = StatusHealthy
	} else {
		status.Status = StatusUnhealthy
	}
	return status
}

func (a *AdminHandler) testProviderHealth(provider config.ProviderConfig) ProviderHealthStatus {
	status := ProviderHealthStatus{
		Name: provider.Name,
		URL:  provider.URL,
	}

	testPayload, _ := json.Marshal(map[string]interface{}{
		"model":      provider.Name,
		"messages":   []map[string]string{{"role": "user", "content": "Hello"}},
		"max_tokens": 1,
	})

	ctx, cancel := context.WithTimeout(context.Background(), healthCheckTimeout)
	defer cancel()

	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, provider.URL+"/v1/chat/completions", bytes.NewBuffer(testPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+provider.Token)

	resp, err := a.httpClient.Do(req)
	status.ResponseTime = time.Since(start)
	if err != nil {
		status.Status = StatusError
		status.Error = fmt.Sprintf("Request failed: %v", err)
		return status
	}
	defer resp.Body.Close()

	status.StatusCode = resp.StatusCode
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		status.Status = StatusHealthy
	} else {
		status.Status = StatusUnhealthy
		status.Error = fmt.Sprintf("Non-2xx status code: %d", resp.StatusCode)
	}
	return status
}
