package main

import (
	"net/http"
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

func (rl *RateLimiterStore) AllowRequest(apiKey string) (bool, int) {
	rl.Lock()
	defer rl.Unlock()

	userConfig, exists := rl.Config.Users[apiKey]
	if !exists {
		return false, http.StatusUnauthorized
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

	if usage.RequestCount >= userConfig.Limit {
		return false, http.StatusTooManyRequests
	}

	if usage.TokenUsage > userConfig.Budget {
		return false, http.StatusTooManyRequests
	}

	usage.RequestCount++
	// TODO: implement token usage update after request is responded
	return true, http.StatusOK
}
