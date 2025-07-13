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

func (a *AdminHandler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var user UserConfig
	if err := json.NewDecoder(r.Body).Decode(&user); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.SetUser(token, user); err != nil {
		http.Error(w, "Failed to create user", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "User created successfully"})
}

func (a *AdminHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	user, err := a.Redis.GetUser(token)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(user)
}

func (a *AdminHandler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	var user UserConfig
	if err := json.NewDecoder(r.Body).Decode(&user); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if err := a.Redis.SetUser(token, user); err != nil {
		http.Error(w, "Failed to update user", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User updated successfully"})
}

func (a *AdminHandler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.client.HDel(a.Redis.ctx, "users", token).Err(); err != nil {
		http.Error(w, "Failed to delete user", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User deleted successfully"})
}

func (a *AdminHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := a.Redis.GetAllUsers()
	if err != nil {
		http.Error(w, "Failed to get users", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(users)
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
func (a *AdminHandler) GetUserUsage(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	usage, err := a.Redis.GetUserUsage(token)
	if err != nil {
		http.Error(w, "Failed to get user usage", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(usage)
}

func (a *AdminHandler) ResetUserUsage(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	if err := a.Redis.ResetUserUsage(token); err != nil {
		http.Error(w, "Failed to reset user usage", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User usage reset successfully"})
}

func (a *AdminHandler) GetAllUsage(w http.ResponseWriter, r *http.Request) {
	users, err := a.Redis.GetAllUsers()
	if err != nil {
		http.Error(w, "Failed to get users", http.StatusInternalServerError)
		return
	}

	allUsage := make(map[string]*UserUsage)
	for token := range users {
		usage, err := a.Redis.GetUserUsage(token)
		if err != nil {
			continue // Skip if error getting usage
		}
		allUsage[token] = usage
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(allUsage)
}

func (a *AdminHandler) UpdateUserBudget(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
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

	user, err := a.Redis.GetUser(token)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	user.Budget = budget
	if err := a.Redis.SetUser(token, *user); err != nil {
		http.Error(w, "Failed to update user budget", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User budget updated successfully"})
}

func (a *AdminHandler) UpdateUserLimit(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	limitStr := r.URL.Query().Get("limit")
	if limitStr == "" {
		http.Error(w, "Limit parameter is required", http.StatusBadRequest)
		return
	}

	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		http.Error(w, "Invalid limit value", http.StatusBadRequest)
		return
	}

	user, err := a.Redis.GetUser(token)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	user.Limit = limit
	if err := a.Redis.SetUser(token, *user); err != nil {
		http.Error(w, "Failed to update user limit", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User limit updated successfully"})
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

func (a *AdminHandler) UpdateUserMinuteLimit(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		http.Error(w, "Token is required", http.StatusBadRequest)
		return
	}

	limitStr := r.URL.Query().Get("minute_limit")
	if limitStr == "" {
		http.Error(w, "Minute limit parameter is required", http.StatusBadRequest)
		return
	}

	minuteLimit, err := strconv.Atoi(limitStr)
	if err != nil {
		http.Error(w, "Invalid minute limit value", http.StatusBadRequest)
		return
	}

	if minuteLimit <= 0 {
		http.Error(w, "Minute limit must be positive", http.StatusBadRequest)
		return
	}

	user, err := a.Redis.GetUser(token)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	user.MinuteLimit = minuteLimit
	if err := a.Redis.SetUser(token, *user); err != nil {
		http.Error(w, "Failed to update user minute limit", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "User minute limit updated successfully"})
}
