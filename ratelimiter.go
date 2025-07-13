package main

import (
	"encoding/json"
	"net/http"
	"time"
)

type UserUsage struct {
	RequestCount        int64     `json:"request_count"`
	MinuteRequestCount  int64     `json:"minute_request_count"`
	TokenUsage          int64     `json:"token_usage"`
	LastResetTime       time.Time `json:"last_reset_time"`
	LastMinuteResetTime time.Time `json:"last_minute_reset_time"`
}

type RateLimiterStore struct {
	Redis *RedisConfig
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

func NewRateLimiterStore(redis *RedisConfig) *RateLimiterStore {
	return &RateLimiterStore{
		Redis: redis,
	}
}

func (rl *RateLimiterStore) AllowRequest(apiKey string) (bool, int) {
	// Get user config from Redis
	userConfig, err := rl.Redis.GetUser(apiKey)
	if err != nil {
		return false, http.StatusUnauthorized
	}

	// Get user usage from Redis
	usage, err := rl.Redis.GetUserUsage(apiKey)
	if err != nil {
		return false, http.StatusInternalServerError
	}

	now := time.Now()
	needsHourlyReset := false
	needsMinuteReset := false

	// Check if we need to reset hourly counters
	if now.Sub(usage.LastResetTime) > time.Hour {
		needsHourlyReset = true
	}

	// Check if we need to reset minute counters
	if now.Sub(usage.LastMinuteResetTime) > time.Minute {
		needsMinuteReset = true
	}

	// Reset counters if needed
	if needsHourlyReset || needsMinuteReset {
		if err := rl.Redis.ResetUserUsageCounters(apiKey, needsHourlyReset, needsMinuteReset); err != nil {
			return false, http.StatusInternalServerError
		}

		// Update local usage object
		if needsHourlyReset {
			usage.RequestCount = 0
			usage.LastResetTime = now
		}
		if needsMinuteReset {
			usage.MinuteRequestCount = 0
			usage.LastMinuteResetTime = now
		}
	}

	// Check hourly limit
	if usage.RequestCount >= int64(userConfig.RateLimit.Hours) {
		return false, http.StatusTooManyRequests
	}

	// Check minute limit
	if usage.MinuteRequestCount >= int64(userConfig.RateLimit.Minutes) {
		return false, http.StatusTooManyRequests
	}

	// Check budget limit
	if usage.TokenUsage > int64(userConfig.Budget) {
		return false, http.StatusTooManyRequests
	}

	// Increment both counters
	if err := rl.Redis.IncrementRequestCounters(apiKey); err != nil {
		return false, http.StatusInternalServerError
	}

	return true, http.StatusOK
}

func (rl *RateLimiterStore) calculateCost(promptTokens, completionTokens int, modelName string) int64 {
	model, err := rl.Redis.GetModel(modelName)
	tokenUnit := 1000000.0

	if err != nil {
		inputCost := float64(promptTokens) / tokenUnit * defaultPricing.InputTokenPrice
		outputCost := float64(completionTokens) / tokenUnit * defaultPricing.OutputTokenPrice
		return int64((inputCost + outputCost) * 100)
	}

	pricing := model.Pricing
	if pricing == nil {
		pricing = &defaultPricing
	}

	inputCost := float64(promptTokens) / tokenUnit * pricing.InputTokenPrice
	outputCost := float64(completionTokens) / tokenUnit * pricing.OutputTokenPrice
	totalCost := inputCost + outputCost

	return int64(totalCost * 100)
}

func (rl *RateLimiterStore) UpdateTokenUsage(apiKey string, promptTokens, completionTokens int, modelName string) error {
	cost := rl.calculateCost(promptTokens, completionTokens, modelName)
	return rl.Redis.IncrementTokenUsage(apiKey, cost)
}

func (rl *RateLimiterStore) parseUsageFromResponse(responseBody []byte) (int, int, error) {
	var usageResp ChatUsage
	if err := json.Unmarshal(responseBody, &usageResp); err != nil {
		return 0, 0, err
	}

	return usageResp.Usage.PromptTokens, usageResp.Usage.CompletionTokens, nil
}

func (rl *RateLimiterStore) parseUsageFromStreamChunk(line string) (int, int, bool, error) {
	if len(line) > 6 && line[:6] == "data: " {
		line = line[6:]
	}

	if line == "[DONE]" {
		return 0, 0, false, nil
	}

	var chunk StreamingUsage
	if err := json.Unmarshal([]byte(line), &chunk); err != nil {
		return 0, 0, false, err
	}

	if chunk.Usage.TotalTokens > 0 {
		return chunk.Usage.PromptTokens, chunk.Usage.CompletionTokens, true, nil
	}

	return 0, 0, false, nil
}

func (rl *RateLimiterStore) GetUserUsage(apiKey string) (int64, int64, error) {
	usage, err := rl.Redis.GetUserUsage(apiKey)
	if err != nil {
		return 0, 0, err
	}

	return usage.RequestCount, usage.TokenUsage, nil
}
