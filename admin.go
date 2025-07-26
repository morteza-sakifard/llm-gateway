package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type ProviderHealthStatus struct {
	Name         string        `json:"name"`
	URL          string        `json:"url"`
	Status       string        `json:"status"`
	ResponseTime time.Duration `json:"response_time_ms"`
	Error        string        `json:"error,omitempty"`
	StatusCode   int           `json:"status_code,omitempty"`
}

type ModelHealthStatus struct {
	Name      string                 `json:"name"`
	Status    string                 `json:"status"`
	Providers []ProviderHealthStatus `json:"providers"`
}

type HealthCheckReport struct {
	Timestamp      time.Time           `json:"timestamp"`
	TotalModels    int                 `json:"total_models"`
	HealthyCount   int                 `json:"healthy_models"`
	UnhealthyCount int                 `json:"unhealthy_models"`
	Models         []ModelHealthStatus `json:"models"`
}

type AdminHandler struct {
	Redis *RedisConfig
}

func NewAdminHandler(redis *RedisConfig) *AdminHandler {
	return &AdminHandler{Redis: redis}
}

func (a *AdminHandler) CreateKey(w http.ResponseWriter, r *http.Request) {
	var keyConfig KeyConfig
	if err := json.NewDecoder(r.Body).Decode(&keyConfig); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.SetKey(key, keyConfig); err != nil {
		http.Error(w, "Failed to create key", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "Key created successfully"})
}

func (a *AdminHandler) GetKey(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(keyConfig)
}

func (a *AdminHandler) UpdateKey(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	var keyConfig KeyConfig
	if err := json.NewDecoder(r.Body).Decode(&keyConfig); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if err := a.Redis.SetKey(key, keyConfig); err != nil {
		http.Error(w, "Failed to update key", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key updated successfully"})
}

func (a *AdminHandler) DeleteKey(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.client.HDel(a.Redis.ctx, "keys", key).Err(); err != nil {
		http.Error(w, "Failed to delete key", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key deleted successfully"})
}

func (a *AdminHandler) ListKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := a.Redis.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to get keys", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(keys)
}

func (a *AdminHandler) CreateModel(w http.ResponseWriter, r *http.Request) {
	var model ModelConfig
	if err := json.NewDecoder(r.Body).Decode(&model); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	modelName := chi.URLParam(r, "name")
	if modelName == "" {
		http.Error(w, "Model name is required", http.StatusBadRequest)
		return
	}

	// Set default pricing if not provided
	if model.Pricing == nil {
		model.Pricing = &defaultPricing
	}

	if err := a.Redis.SetModel(modelName, model); err != nil {
		http.Error(w, "Failed to create model", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "Model created successfully"})
}

func (a *AdminHandler) GetModel(w http.ResponseWriter, r *http.Request) {
	modelName := chi.URLParam(r, "name")
	if modelName == "" {
		http.Error(w, "Model name is required", http.StatusBadRequest)
		return
	}

	model, err := a.Redis.GetModel(modelName)
	if err != nil {
		http.Error(w, "Model not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(model)
}

func (a *AdminHandler) UpdateModel(w http.ResponseWriter, r *http.Request) {
	modelName := chi.URLParam(r, "name")
	if modelName == "" {
		http.Error(w, "Model name is required", http.StatusBadRequest)
		return
	}

	var model ModelConfig
	if err := json.NewDecoder(r.Body).Decode(&model); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if err := a.Redis.SetModel(modelName, model); err != nil {
		http.Error(w, "Failed to update model", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Model updated successfully"})
}

func (a *AdminHandler) DeleteModel(w http.ResponseWriter, r *http.Request) {
	modelName := chi.URLParam(r, "name")
	if modelName == "" {
		http.Error(w, "Model name is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.client.HDel(a.Redis.ctx, "models", modelName).Err(); err != nil {
		http.Error(w, "Failed to delete model", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Model deleted successfully"})
}

func (a *AdminHandler) ListModels(w http.ResponseWriter, r *http.Request) {
	models, err := a.Redis.GetAllModels()
	if err != nil {
		http.Error(w, "Failed to get models", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(models)
}

// Usage and statistics endpoints
func (a *AdminHandler) GetKeyUsage(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	usage, err := a.Redis.GetKeyUsage(key)
	if err != nil {
		http.Error(w, "Failed to get key usage", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(usage)
}

func (a *AdminHandler) ResetKeyUsage(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.ResetKeyUsage(key); err != nil {
		http.Error(w, "Failed to reset key usage", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key usage reset successfully"})
}

func (a *AdminHandler) GetAllUsage(w http.ResponseWriter, r *http.Request) {
	keys, err := a.Redis.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to get keys", http.StatusInternalServerError)
		return
	}

	allUsage := make(map[string]*KeyUsage)
	for key := range keys {
		usage, err := a.Redis.GetKeyUsage(key)
		if err != nil {
			continue // Skip if error getting usage
		}
		allUsage[key] = usage
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(allUsage)
}

func (a *AdminHandler) UpdateKeyBudget(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	budgetStr := r.URL.Query().Get("budget")
	if budgetStr == "" {
		http.Error(w, "Budget parameter is required", http.StatusBadRequest)
		return
	}

	budget, err := strconv.Atoi(budgetStr)
	if err != nil {
		http.Error(w, "Invalid budget value", http.StatusBadRequest)
		return
	}

	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}

	keyConfig.Budget = budget
	if err := a.Redis.SetKey(key, *keyConfig); err != nil {
		http.Error(w, "Failed to update key budget", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key budget updated successfully"})
}

func (a *AdminHandler) HealthCheck(w http.ResponseWriter, r *http.Request) {
	if err := a.Redis.Ping(); err != nil {
		http.Error(w, "Redis connection failed", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "healthy", "redis": "connected"})
}

func (a *AdminHandler) CheckAllModelsHealth(w http.ResponseWriter, r *http.Request) {
	models, err := a.Redis.GetAllModels()
	if err != nil {
		http.Error(w, "Failed to get models", http.StatusInternalServerError)
		return
	}

	report := HealthCheckReport{
		Timestamp:      time.Now(),
		TotalModels:    len(models),
		HealthyCount:   0,
		UnhealthyCount: 0,
		Models:         make([]ModelHealthStatus, 0, len(models)),
	}

	resultChan := make(chan ModelHealthStatus, len(models))
	var wg sync.WaitGroup

	for modelName, modelConfig := range models {
		wg.Add(1)
		go func(name string, config ModelConfig) {
			defer wg.Done()
			status := a.testModelHealth(name, config)
			resultChan <- status
		}(modelName, modelConfig)
	}

	// Wait for all tests to complete
	go func() {
		wg.Wait()
		close(resultChan)
	}()

	for status := range resultChan {
		report.Models = append(report.Models, status)
		if status.Status == "healthy" {
			report.HealthyCount++
		} else {
			report.UnhealthyCount++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}

func (a *AdminHandler) testModelHealth(modelName string, config ModelConfig) ModelHealthStatus {
	status := ModelHealthStatus{
		Name:      modelName,
		Providers: make([]ProviderHealthStatus, 0, len(config.Providers)),
	}

	healthyProviders := 0

	for _, provider := range config.Providers {
		providerStatus := a.testProviderHealth(provider)
		status.Providers = append(status.Providers, providerStatus)

		if providerStatus.Status == "healthy" {
			healthyProviders++
		}
	}

	// Model is healthy if at least one provider is healthy
	if healthyProviders > 0 {
		status.Status = "healthy"
	} else {
		status.Status = "unhealthy"
	}

	return status
}

func (a *AdminHandler) testProviderHealth(provider ProviderConfig) ProviderHealthStatus {
	status := ProviderHealthStatus{
		Name: provider.Name,
		URL:  provider.URL,
	}

	start := time.Now()

	testPayload := map[string]interface{}{
		"model": provider.Name,
		"messages": []map[string]string{
			{"role": "user", "content": "Hello"},
		},
		"max_tokens": 1,
	}

	payloadBytes, err := json.Marshal(testPayload)
	if err != nil {
		status.Status = "error"
		status.Error = fmt.Sprintf("Failed to marshal test payload: %v", err)
		return status
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", provider.URL+"/v1/chat/completions", bytes.NewBuffer(payloadBytes))
	if err != nil {
		status.Status = "error"
		status.Error = fmt.Sprintf("Failed to create request: %v", err)
		return status
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+provider.Token)

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		status.Status = "error"
		status.Error = fmt.Sprintf("Request failed: %v", err)
		status.ResponseTime = time.Since(start)
		return status
	}
	defer resp.Body.Close()

	status.ResponseTime = time.Since(start)
	status.StatusCode = resp.StatusCode

	// Check response status
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		status.Status = "healthy"
	} else if resp.StatusCode == 401 {
		status.Status = "auth_error"
		status.Error = "Authentication failed - check API token"
	} else if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		status.Status = "client_error"
		status.Error = fmt.Sprintf("Client error: %d", resp.StatusCode)
	} else {
		status.Status = "server_error"
		status.Error = fmt.Sprintf("Server error: %d", resp.StatusCode)
	}

	return status
}

func (a *AdminHandler) UpdateKeyRateLimit(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}

	limitStr := r.URL.Query().Get("limit")
	if limitStr == "" {
		http.Error(w, "The 'limit' query parameter is required", http.StatusBadRequest)
		return
	}

	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}

	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		http.Error(w, "Invalid limit value", http.StatusBadRequest)
		return
	}
	if limit <= 0 {
		http.Error(w, "Rate limit must be positive", http.StatusBadRequest)
		return
	}
	keyConfig.RateLimit = limit

	if err := a.Redis.SetKey(key, *keyConfig); err != nil {
		http.Error(w, "Failed to update key rate limit", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key rate limit updated successfully"})
}
