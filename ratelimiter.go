package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type UserUsage struct {
	RequestCount  int64
	TokenUsage    int64
	LastResetTime time.Time
	mu            sync.RWMutex
}

type RateLimiterStore struct {
	Store  sync.Map
	Config *Config
}

type UsageResponse struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatUsage struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int    `json:"index"`
		Message      any    `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage UsageResponse `json:"usage"`
}

type StreamingUsage struct {
	ID      string        `json:"id"`
	Object  string        `json:"object"`
	Created int64         `json:"created"`
	Model   string        `json:"model"`
	Choices []any         `json:"choices"`
	Usage   UsageResponse `json:"usage"`
}

func NewRateLimiterStore(cfg *Config) *RateLimiterStore {
	return &RateLimiterStore{
		Config: cfg,
	}
}

func (rl *RateLimiterStore) AllowRequest(apiKey string) (bool, int) {
	userConfig, exists := rl.Config.Users[apiKey]
	if !exists {
		return false, http.StatusUnauthorized
	}

	now := time.Now()

	// Load or create user usage with sync.Map
	value, _ := rl.Store.LoadOrStore(apiKey, &UserUsage{
		RequestCount:  0,
		TokenUsage:    0,
		LastResetTime: now,
	})

	usage := value.(*UserUsage)

	usage.mu.Lock()
	defer usage.mu.Unlock()

	// Check if we need to reset counters
	if now.Sub(usage.LastResetTime) > time.Hour {
		usage.RequestCount = 0
		usage.TokenUsage = 0
		usage.LastResetTime = now
	}

	if usage.RequestCount >= int64(userConfig.Limit) {
		return false, http.StatusTooManyRequests
	}

	if usage.TokenUsage > int64(userConfig.Budget) {
		return false, http.StatusTooManyRequests
	}

	usage.RequestCount++
	return true, http.StatusOK
}

// Calculate cost in cents based on token usage
func (rl *RateLimiterStore) calculateCost(promptTokens, completionTokens int, modelName string) int64 {
	pricing := rl.Config.Models[modelName].Pricing

	fmt.Println("Calculating cost for ", modelName)
	fmt.Println("pricing", pricing)
	fmt.Println("completion tokens", completionTokens)
	fmt.Println("prompt tokens", promptTokens)

	inputCost := (float64(promptTokens) / 1000.0) * pricing.InputTokenPrice
	outputCost := (float64(completionTokens) / 1000.0) * pricing.OutputTokenPrice

	totalCost := inputCost + outputCost

	// Convert to cents (multiply by 100)
	return int64(totalCost * 100)
}

func (rl *RateLimiterStore) UpdateTokenUsage(apiKey string, promptTokens, completionTokens int, modelName string) error {
	value, exists := rl.Store.Load(apiKey)
	if !exists {
		return nil // User not found, skip update
	}

	usage := value.(*UserUsage)
	cost := rl.calculateCost(promptTokens, completionTokens, modelName)

	fmt.Println("cost", cost)

	usage.mu.Lock()
	defer usage.mu.Unlock()

	usage.TokenUsage += cost
	return nil
}

func (rl *RateLimiterStore) parseUsageFromResponse(responseBody []byte) (int, int, error) {
	var usageResp ChatUsage
	if err := json.Unmarshal(responseBody, &usageResp); err != nil {
		return 0, 0, err
	}

	return usageResp.Usage.PromptTokens, usageResp.Usage.CompletionTokens, nil
}

func (rl *RateLimiterStore) parseUsageFromStreamChunk(line string) (int, int, bool, error) {
	// Remove "data: " prefix if present
	if len(line) > 6 && line[:6] == "data: " {
		line = line[6:]
	}

	// Skip [DONE] messages
	if line == "[DONE]" {
		return 0, 0, false, nil
	}

	var chunk StreamingUsage
	if err := json.Unmarshal([]byte(line), &chunk); err != nil {
		return 0, 0, false, err
	}

	// Check if this chunk contains usage information
	if chunk.Usage.TotalTokens > 0 {
		return chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens, true, nil
	}

	return 0, 0, false, nil
}

func (rl *RateLimiterStore) GetUserUsage(apiKey string) (int64, int64, error) {
	value, exists := rl.Store.Load(apiKey)
	if !exists {
		return 0, 0, nil
	}

	usage := value.(*UserUsage)
	usage.mu.RLock()
	defer usage.mu.RUnlock()

	return usage.RequestCount, usage.TokenUsage, nil
}
