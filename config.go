package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
)

type Config struct {
	Listen string                 `json:"listen"`
	Redis  RedisSettings          `json:"redis"`
	Teams  map[string]TeamConfig  `json:"teams"`
	Models map[string]ModelConfig `json:"models"`
	Etcd   EtcdSettings           `json:"etcd"`
}

type RateLimitConfig struct {
	RequestsPerMinute int `json:"requests_per_minute"`
	TokensPerMinute   int `json:"tokens_per_minute"`
}

type TeamConfig struct {
	RateLimit RateLimitConfig      `json:"rate_limit"`
	Budget    int                  `json:"budget"`
	Keys      map[string]KeyConfig `json:"keys"`
}

type RedisSettings struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Database int    `json:"database"`
}

type KeyConfig struct {
	TeamID    string          `json:"team_id"`
	RateLimit RateLimitConfig `json:"rate_limit"`
	Models    []string        `json:"models"`
}

type ModelConfig struct {
	Providers []ProviderConfig `json:"providers"`
	Pricing   *PricingConfig   `json:"pricing,omitempty"`
}

type ProviderConfig struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type PricingConfig struct {
	InputTokenPrice  float64 `json:"input_token_price"`
	OutputTokenPrice float64 `json:"output_token_price"`
}

var defaultPricing = PricingConfig{
	InputTokenPrice:  0.0015,
	OutputTokenPrice: 0.002,
}

var (
	redisClient *RedisConfig
	initOnce    sync.Once
)

// ParseConfigFromRequest parses and validates the configuration from an HTTP request
func ParseConfigFromRequest(r *http.Request) (*Config, error) {
	// Read request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read request body: %w", err)
	}
	defer r.Body.Close()

	// Parse JSON
	var cfg Config
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Validate required fields
	if cfg.Listen == "" {
		return nil, fmt.Errorf("listen address is required")
	}
	if cfg.Redis.Address == "" {
		return nil, fmt.Errorf("redis address is required")
	}
	if len(cfg.Teams) == 0 {
		return nil, fmt.Errorf("at least one team is required")
	}
	if len(cfg.Models) == 0 {
		return nil, fmt.Errorf("at least one model is required")
	}

	// Validate team and key configurations
	for teamName, teamConfig := range cfg.Teams {
		if teamName == "" {
			return nil, fmt.Errorf("team name cannot be empty")
		}
		if teamConfig.RateLimit.RequestsPerMinute <= 0 {
			return nil, fmt.Errorf("team requests per minute (RPM) must be positive for team %s", teamName)
		}
		if teamConfig.RateLimit.TokensPerMinute < 0 {
			return nil, fmt.Errorf("team tokens per minute (TPM) must be non-negative for team %s", teamName)
		}
		if teamConfig.Budget <= 0 {
			return nil, fmt.Errorf("team budget must be positive for team %s", teamName)
		}
		if len(teamConfig.Keys) == 0 {
			return nil, fmt.Errorf("team must have at least one key for team %s", teamName)
		}

		for key, keyConfig := range teamConfig.Keys {
			if key == "" {
				return nil, fmt.Errorf("key cannot be empty for team %s", teamName)
			}
			if keyConfig.RateLimit.RequestsPerMinute <= 0 {
				return nil, fmt.Errorf("key requests per minute (RPM) must be positive for key %s", key)
			}
			if keyConfig.RateLimit.TokensPerMinute < 0 {
				return nil, fmt.Errorf("key tokens per minute (TPM) must be non-negative for key %s", key)
			}
			if len(keyConfig.Models) == 0 {
				return nil, fmt.Errorf("key must have at least one model for key %s", key)
			}
		}
	}

	// Validate model configurations
	for modelName, model := range cfg.Models {
		if modelName == "" {
			return nil, fmt.Errorf("model name cannot be empty")
		}
		if len(model.Providers) == 0 {
			return nil, fmt.Errorf("model must have at least one provider for model %s", modelName)
		}
		for i, provider := range model.Providers {
			if provider.Name == "" {
				return nil, fmt.Errorf("provider name cannot be empty for model %s, provider %d", modelName, i)
			}
			if provider.URL == "" {
				return nil, fmt.Errorf("provider URL cannot be empty for model %s, provider %s", modelName, provider.Name)
			}
			if provider.Token == "" {
				return nil, fmt.Errorf("provider token cannot be empty for model %s, provider %s", modelName, provider.Name)
			}
		}
	}

	return &cfg, nil
}

// InitializeRedisClient initializes the Redis client with given settings
func InitializeRedisClient(redisSettings RedisSettings) error {
	var initError error

	initOnce.Do(func() {
		redisClient = NewRedisConfig(redisSettings.Address, redisSettings.Password, redisSettings.Database)

		// Test Redis connection
		if err := redisClient.Ping(); err != nil {
			initError = fmt.Errorf("failed to connect to Redis: %w", err)
		}
	})

	return initError
}

// GetRedisClient returns the Redis client instance
func GetRedisClient() *RedisConfig {
	return redisClient
}
