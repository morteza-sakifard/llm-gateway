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

// Team Handlers
func (a *AdminHandler) CreateTeam(w http.ResponseWriter, r *http.Request) {
	var teamConfig TeamConfig
	if err := json.NewDecoder(r.Body).Decode(&teamConfig); err != nil {
		http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	teamID := chi.URLParam(r, "id")
	if teamID == "" {
		http.Error(w, "Team ID is required", http.StatusBadRequest)
		return
	}
	if err := a.Redis.SetTeam(teamID, teamConfig); err != nil {
		http.Error(w, "Failed to create team", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "Team created successfully"})
}

func (a *AdminHandler) GetTeam(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	if teamID == "" {
		http.Error(w, "Team ID is required", http.StatusBadRequest)
		return
	}

	teamConfig, err := a.Redis.GetTeam(teamID)
	if err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}

	allKeys, err := a.Redis.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to retrieve keys", http.StatusInternalServerError)
		return
	}

	associatedKeys := make(map[string]KeyConfig)
	for keyName, keyConfig := range allKeys {
		if keyConfig.TeamID == teamID {
			associatedKeys[keyName] = keyConfig
		}
	}

	teamConfig.Keys = associatedKeys

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(teamConfig)
}

func (a *AdminHandler) ListTeams(w http.ResponseWriter, r *http.Request) {
	teams, err := a.Redis.GetAllTeams()
	if err != nil {
		http.Error(w, "Failed to get teams", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(teams)
}
func (a *AdminHandler) DeleteTeam(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	if teamID == "" {
		http.Error(w, "Team ID is required", http.StatusBadRequest)
		return
	}

	allKeys, err := a.Redis.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to retrieve keys to perform deletion", http.StatusInternalServerError)
		return
	}

	// Find associated keys and prepare for deletion
	keysToDelete := []string{}
	for keyName, keyConfig := range allKeys {
		if keyConfig.TeamID == teamID {
			keysToDelete = append(keysToDelete, keyName)
		}
	}

	if len(keysToDelete) > 0 {
		pipe := a.Redis.client.Pipeline()
		for _, keyName := range keysToDelete {
			pipe.HDel(a.Redis.ctx, "keys", keyName)
			pipe.Del(a.Redis.ctx, fmt.Sprintf("usage:%s", keyName))
		}
		if _, err := pipe.Exec(a.Redis.ctx); err != nil {
			http.Error(w, "Failed to delete one or more associated keys", http.StatusInternalServerError)
			return
		}
	}

	// Delete the team itself and its usage data
	if err := a.Redis.DeleteTeam(teamID); err != nil {
		http.Error(w, "Failed to delete team", http.StatusInternalServerError)
		return
	}
	_ = a.Redis.client.Del(a.Redis.ctx, fmt.Sprintf("usage:team:%s", teamID)).Err()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"message": fmt.Sprintf("Team '%s' and its %d associated keys deleted successfully", teamID, len(keysToDelete)),
	})
}

func (a *AdminHandler) UpdateTeamRPM(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	limitStr := r.URL.Query().Get("limit")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		http.Error(w, "Invalid or missing 'limit' query parameter", http.StatusBadRequest)
		return
	}
	teamConfig, err := a.Redis.GetTeam(teamID)
	if err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}
	teamConfig.RateLimit.RequestsPerMinute = limit
	if err := a.Redis.SetTeam(teamID, *teamConfig); err != nil {
		http.Error(w, "Failed to update team RPM", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Team RPM updated successfully"})
}

func (a *AdminHandler) UpdateTeamTPM(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	limitStr := r.URL.Query().Get("limit")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 0 {
		http.Error(w, "Invalid or missing 'limit' query parameter", http.StatusBadRequest)
		return
	}
	teamConfig, err := a.Redis.GetTeam(teamID)
	if err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}
	teamConfig.RateLimit.TokensPerMinute = limit
	if err := a.Redis.SetTeam(teamID, *teamConfig); err != nil {
		http.Error(w, "Failed to update team TPM", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Team TPM updated successfully"})
}

func (a *AdminHandler) UpdateTeamBudget(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	budgetStr := r.URL.Query().Get("budget")
	budget, err := strconv.Atoi(budgetStr)
	if err != nil || budgetStr == "" {
		http.Error(w, "Invalid or missing 'budget' query parameter", http.StatusBadRequest)
		return
	}
	teamConfig, err := a.Redis.GetTeam(teamID)
	if err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}
	teamConfig.Budget = budget
	if err := a.Redis.SetTeam(teamID, *teamConfig); err != nil {
		http.Error(w, "Failed to update team budget", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Team budget updated successfully"})
}

// Key Handlers
func (a *AdminHandler) CreateKey(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "teamID")
	key := chi.URLParam(r, "key")
	if teamID == "" || key == "" {
		http.Error(w, "Team ID and Key are required in the URL path", http.StatusBadRequest)
		return
	}
	if _, err := a.Redis.GetTeam(teamID); err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}
	var keyConfig KeyConfig
	if err := json.NewDecoder(r.Body).Decode(&keyConfig); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	keyConfig.TeamID = teamID
	if err := a.Redis.SetKey(key, keyConfig); err != nil {
		http.Error(w, "Failed to create key", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "Key created successfully"})
}

func (a *AdminHandler) GetKey(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(keyConfig)
}

func (a *AdminHandler) UpdateKey(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "teamID")
	key := chi.URLParam(r, "key")

	existingKey, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	if existingKey.TeamID != teamID {
		http.Error(w, "Key does not belong to the specified team", http.StatusBadRequest)
		return
	}

	var newKeyConfig KeyConfig
	if err := json.NewDecoder(r.Body).Decode(&newKeyConfig); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	newKeyConfig.TeamID = teamID
	if err := a.Redis.SetKey(key, newKeyConfig); err != nil {
		http.Error(w, "Failed to update key", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key updated successfully"})
}

func (a *AdminHandler) DeleteKey(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "teamID")
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}
	existingKey, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	if existingKey.TeamID != teamID {
		http.Error(w, "Key does not belong to the specified team", http.StatusBadRequest)
		return
	}

	if err := a.Redis.client.HDel(a.Redis.ctx, "keys", key).Err(); err != nil {
		http.Error(w, "Failed to delete key", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key deleted successfully"})
}

func (a *AdminHandler) ListAllKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := a.Redis.GetAllKeys()
	if err != nil {
		http.Error(w, "Failed to get keys", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(keys)
}

func (a *AdminHandler) UpdateKeyRPM(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	limitStr := r.URL.Query().Get("limit")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit <= 0 {
		http.Error(w, "Invalid or missing 'limit' query parameter", http.StatusBadRequest)
		return
	}
	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	keyConfig.RateLimit.RequestsPerMinute = limit
	if err := a.Redis.SetKey(key, *keyConfig); err != nil {
		http.Error(w, "Failed to update key RPM", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key RPM updated successfully"})
}

func (a *AdminHandler) UpdateKeyTPM(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	limitStr := r.URL.Query().Get("limit")
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 0 {
		http.Error(w, "Invalid or missing 'limit' query parameter", http.StatusBadRequest)
		return
	}
	keyConfig, err := a.Redis.GetKey(key)
	if err != nil {
		http.Error(w, "Key not found", http.StatusNotFound)
		return
	}
	keyConfig.RateLimit.TokensPerMinute = limit
	if err := a.Redis.SetKey(key, *keyConfig); err != nil {
		http.Error(w, "Failed to update key TPM", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key TPM updated successfully"})
}

// Model Handlers (Unchanged)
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

// Usage Handlers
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
func (a *AdminHandler) ResetKeyLimit(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		http.Error(w, "Key is required", http.StatusBadRequest)
		return
	}
	if err := a.Redis.ResetKeyMinuteCounter(key); err != nil {
		http.Error(w, "Failed to reset key limit", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Key limit reset successfully"})
}

func (a *AdminHandler) ResetTeamLimit(w http.ResponseWriter, r *http.Request) {
	teamID := chi.URLParam(r, "id")
	if teamID == "" {
		http.Error(w, "Team ID is required", http.StatusBadRequest)
		return
	}
	if _, err := a.Redis.GetTeam(teamID); err != nil {
		http.Error(w, "Team not found", http.StatusNotFound)
		return
	}
	if err := a.Redis.ResetTeamMinuteCounter(teamID); err != nil {
		http.Error(w, "Failed to reset team limit", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Team limit reset successfully"})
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

// Health Check Handlers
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
		Timestamp:   time.Now(),
		TotalModels: len(models),
		Models:      make([]ModelHealthStatus, 0, len(models)),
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
		"model":      provider.Name,
		"messages":   []map[string]string{{"role": "user", "content": "Hello"}},
		"max_tokens": 1,
	}
	payloadBytes, _ := json.Marshal(testPayload)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", provider.URL+"/v1/chat/completions", bytes.NewBuffer(payloadBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+provider.Token)
	client := &http.Client{Timeout: 10 * time.Second}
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
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		status.Status = "healthy"
	} else {
		status.Status = "unhealthy"
		status.Error = fmt.Sprintf("Non-2xx status code: %d", resp.StatusCode)
	}
	return status
}
