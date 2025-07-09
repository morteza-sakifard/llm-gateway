package main

import (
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
	// TODO: implement token usage update after request is responded
	return true, http.StatusOK
}
