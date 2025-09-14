package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

type KeyUsage struct {
	MinuteRequestCount  int64     `json:"minute_request_count"`
	MinuteTokenCount    int64     `json:"minute_token_count"`
	TotalInputTokens    int64     `json:"total_input_tokens"`
	TotalOutputTokens   int64     `json:"total_output_tokens"`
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
	keyConfig, err := rl.Redis.GetKey(apiKey)
	if err != nil {
		return false, http.StatusUnauthorized
	}
	if keyConfig.TeamID == "" {
		log.Printf("Error: Key %s is not associated with any team.", apiKey)
		return false, http.StatusInternalServerError
	}

	teamConfig, err := rl.Redis.GetTeam(keyConfig.TeamID)
	if err != nil {
		log.Printf("Error: Team %s for key %s not found.", keyConfig.TeamID, apiKey)
		return false, http.StatusInternalServerError
	}

	keyUsage, err := rl.Redis.GetKeyUsage(apiKey)
	if err != nil {
		return false, http.StatusInternalServerError
	}
	teamUsage, err := rl.Redis.GetTeamUsage(keyConfig.TeamID)
	if err != nil {
		return false, http.StatusInternalServerError
	}

	now := time.Now()

	if now.Sub(keyUsage.LastMinuteResetTime) > time.Minute {
		if err := rl.Redis.ResetKeyMinuteCounter(apiKey); err != nil {
			return false, http.StatusInternalServerError
		}
		keyUsage.MinuteRequestCount = 0
		keyUsage.MinuteTokenCount = 0
	}
	if now.Sub(teamUsage.LastMinuteResetTime) > time.Minute {
		if err := rl.Redis.ResetTeamMinuteCounter(keyConfig.TeamID); err != nil {
			return false, http.StatusInternalServerError
		}
		teamUsage.MinuteRequestCount = 0
		teamUsage.MinuteTokenCount = 0
	}

	if keyUsage.MinuteRequestCount >= int64(keyConfig.RateLimit.RequestsPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if teamUsage.MinuteRequestCount >= int64(teamConfig.RateLimit.RequestsPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if keyConfig.RateLimit.TokensPerMinute > 0 && keyUsage.MinuteTokenCount >= int64(keyConfig.RateLimit.TokensPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if teamConfig.RateLimit.TokensPerMinute > 0 && teamUsage.MinuteTokenCount >= int64(teamConfig.RateLimit.TokensPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if teamUsage.UsageCost >= int64(teamConfig.Budget) {
		log.Printf("Team '%s' has exceeded its budget.", keyConfig.TeamID)
		return false, http.StatusPaymentRequired
	}

	if err := rl.Redis.IncrementMinuteRequestCounter(apiKey); err != nil {
		return false, http.StatusInternalServerError
	}
	if err := rl.Redis.IncrementTeamMinuteRequestCounter(keyConfig.TeamID); err != nil {
		// Attempt to roll back for consistency
		_ = rl.Redis.client.HIncrBy(rl.Redis.ctx, fmt.Sprintf("usage:%s", apiKey), "minute_request_count", -1).Err()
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

func (rl *RateLimiterStore) UpdateUsageCost(apiKey string, promptTokens, completionTokens int, modelName string) error {
	cost := rl.calculateCost(promptTokens, completionTokens, modelName)
	totalTokens := int64(promptTokens + completionTokens)

	keyConfig, err := rl.Redis.GetKey(apiKey)
	if err != nil {
		log.Printf("Error getting key config for '%s' while updating usage: %v", apiKey, err)
		return err
	}

	pipe := rl.Redis.client.Pipeline()
	keyUsageKey := fmt.Sprintf("usage:%s", apiKey)
	teamUsageKey := fmt.Sprintf("usage:team:%s", keyConfig.TeamID)
	pipe.HIncrBy(rl.Redis.ctx, keyUsageKey, "usage_cost", cost)
	pipe.HIncrBy(rl.Redis.ctx, teamUsageKey, "usage_cost", cost)
	pipe.HIncrBy(rl.Redis.ctx, keyUsageKey, "minute_token_count", totalTokens)
	pipe.HIncrBy(rl.Redis.ctx, teamUsageKey, "minute_token_count", totalTokens)
	_, err = pipe.Exec(rl.Redis.ctx)

	if err != nil {
		log.Printf("Failed to update usage cost for key '%s' and team '%s': %v", apiKey, keyConfig.TeamID, err)
	}
	return err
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
