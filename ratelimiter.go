package main

import (
	"sync"
	"time"
)

type UserUsage struct {
	RequestCount  int
	TokenUsage    int
	LastResetTime time.Time
}

type RateLimiterStore struct {
	sync.Mutex
	Store  map[string]*UserUsage
	Config *Config
}

func NewRateLimiterStore(cfg *Config) *RateLimiterStore {
	return &RateLimiterStore{
		Store:  make(map[string]*UserUsage),
		Config: cfg,
	}
}

func (rl *RateLimiterStore) AllowRequest(apiKey string, tokensUsed int) (bool, string) {
	rl.Lock()
	defer rl.Unlock()

	userConfig, exists := rl.Config.UserTokens[apiKey]
	if !exists {
		return false, "Invalid API Key"
	}

	usage, exists := rl.Store[apiKey]
	now := time.Now()

	if !exists || now.Sub(usage.LastResetTime) > time.Hour {
		rl.Store[apiKey] = &UserUsage{
			RequestCount:  0,
			TokenUsage:    0,
			LastResetTime: now,
		}
		usage = rl.Store[apiKey]
	}

	if usage.RequestCount >= userConfig.RateLimitPerMinute {
		return false, "Rate limit exceeded"
	}

	if usage.TokenUsage+tokensUsed > userConfig.HourlyBudgetTokens {
		return false, "Hourly token budget exceeded"
	}

	usage.RequestCount++
	usage.TokenUsage += tokensUsed
	return true, ""
}
