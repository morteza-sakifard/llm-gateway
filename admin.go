package main

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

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

// Model management endpoints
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
