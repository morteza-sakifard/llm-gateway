package main

import (
	"fmt"
	"sync"
)

type EtcdSettings struct {
	Endpoints          []string `json:"endpoints"`
	DialTimeoutSeconds int      `json:"dial_timeout_seconds"`
}

type Config struct {
	Listen string                 `json:"listen"`
	Redis  RedisSettings          `etcd:"config/redis"`
	Teams  map[string]TeamConfig  `etcd:"teams"`
	Models map[string]ModelConfig `etcd:"models"`
	Etcd   EtcdSettings
}

type RateLimitConfig struct {
	RequestsPerMinute int `etcd:"requests_per_minute" json:"requests_per_minute"`
	TokensPerMinute   int `etcd:"tokens_per_minute" json:"tokens_per_minute"`
}

type TeamConfig struct {
	RateLimit RateLimitConfig      `etcd:"rate_limit" json:"rate_limit"`
	Budget    int                  `etcd:"budget" json:"budget"`
	Keys      map[string]KeyConfig `etcd:"keys" json:"keys,omitempty"`
}

type RedisSettings struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Database int    `json:"database"`
}

type KeyConfig struct {
	TeamID    string          `json:"team_id"`
	RateLimit RateLimitConfig `etcd:"rate_limit"`
	Models    []string        `etcd:"models"`
}

type ModelConfig struct {
	Providers []ProviderConfig `etcd:"providers"`
	Pricing   *PricingConfig   `etcd:"pricing,omitempty"`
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

func (cfg *Config) Validate() error {
	if cfg.Listen == "" {
		return fmt.Errorf("listen address is required")
	}
	if cfg.Redis.Address == "" {
		return fmt.Errorf("redis address is required")
	}
	if len(cfg.Teams) == 0 {
		return fmt.Errorf("at least one team is required in etcd config")
	}
	if len(cfg.Models) == 0 {
		return fmt.Errorf("at least one model is required in etcd config")
	}

	// Validate team and key configurations
	for teamName, teamConfig := range cfg.Teams {
		if teamName == "" {
			return fmt.Errorf("team name cannot be empty")
		}
		if teamConfig.RateLimit.RequestsPerMinute <= 0 {
			return fmt.Errorf("team requests per minute (RPM) must be positive for team %s", teamName)
		}
		if teamConfig.RateLimit.TokensPerMinute < 0 {
			return fmt.Errorf("team tokens per minute (TPM) must be non-negative for team %s", teamName)
		}
		if teamConfig.Budget <= 0 {
			return fmt.Errorf("team budget must be positive for team %s", teamName)
		}
		if len(teamConfig.Keys) == 0 {
			return fmt.Errorf("team must have at least one key for team %s", teamName)
		}

		for key, keyConfig := range teamConfig.Keys {
			if key == "" {
				return fmt.Errorf("key cannot be empty for team %s", teamName)
			}
			if keyConfig.RateLimit.RequestsPerMinute <= 0 {
				return fmt.Errorf("key requests per minute (RPM) must be positive for key %s", key)
			}
			if keyConfig.RateLimit.TokensPerMinute < 0 {
				return fmt.Errorf("key tokens per minute (TPM) must be non-negative for key %s", key)
			}
			if len(keyConfig.Models) == 0 {
				return fmt.Errorf("key must have at least one model for key %s", key)
			}
		}
	}

	// Validate model configurations
	for modelName, model := range cfg.Models {
		if modelName == "" {
			return fmt.Errorf("model name cannot be empty")
		}
		if len(model.Providers) == 0 {
			return fmt.Errorf("model must have at least one provider for model %s", modelName)
		}
		for i, provider := range model.Providers {
			if provider.Name == "" {
				return fmt.Errorf("provider name cannot be empty for model %s, provider %d", modelName, i)
			}
			if provider.URL == "" {
				return fmt.Errorf("provider URL cannot be empty for model %s, provider %s", modelName, provider.Name)
			}
			if provider.Token == "" {
				return fmt.Errorf("provider token cannot be empty for model %s, provider %s", modelName, provider.Name)
			}
		}
	}

	return nil
}

func InitializeRedisClient(redisSettings RedisSettings) error {
	var initError error

	initOnce = sync.Once{}
	initOnce.Do(func() {
		if redisClient == nil {
			redisClient = NewRedisConfig(redisSettings.Address, redisSettings.Password, redisSettings.Database)
		}

		// Test Redis connection
		if err := redisClient.Ping(); err != nil {
			initError = fmt.Errorf("failed to connect to Redis: %w", err)
		}
	})

	return initError
}

func GetRedisClient() *RedisConfig {
	return redisClient
}
