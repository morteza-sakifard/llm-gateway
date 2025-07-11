package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
)

type Config struct {
	Listen string                 `json:"listen"`
	Debug  bool                   `json:"debug"`
	Redis  RedisSettings          `json:"redis"`
	Users  map[string]UserConfig  `json:"users"`
	Models map[string]ModelConfig `json:"models"`
}

type RedisSettings struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Database int    `json:"database"`
}

type UserConfig struct {
	Limit  int      `json:"limit"`
	Budget int      `json:"budget"` // Budget in cents
	Models []string `json:"models"`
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

// ParseConfigFromRequest parses configuration from HTTP request body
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
	if len(cfg.Users) == 0 {
		return nil, fmt.Errorf("at least one user is required")
	}
	if len(cfg.Models) == 0 {
		return nil, fmt.Errorf("at least one model is required")
	}

	// Validate user configurations
	for token, user := range cfg.Users {
		if token == "" {
			return nil, fmt.Errorf("user token cannot be empty")
		}
		if user.Limit <= 0 {
			return nil, fmt.Errorf("user limit must be positive for user %s", token)
		}
		if user.Budget <= 0 {
			return nil, fmt.Errorf("user budget must be positive for user %s", token)
		}
		if len(user.Models) == 0 {
			return nil, fmt.Errorf("user must have at least one model for user %s", token)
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

// LoadConfig reads and parses the config.json file and initializes Redis
// This function is kept for backward compatibility but should not be used in the new flow
func LoadConfig(path string) (*Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("failed to decode config JSON: %w", err)
	}

	// Initialize Redis client
	if err := InitializeRedisClient(cfg.Redis); err != nil {
		return nil, err
	}

	// Store config in Redis
	if err := redisClient.SetConfig(&cfg); err != nil {
		return nil, fmt.Errorf("failed to store config in Redis: %w", err)
	}

	// Store users in Redis
	for token, user := range cfg.Users {
		if err := redisClient.SetUser(token, user); err != nil {
			return nil, fmt.Errorf("failed to store user %s in Redis: %w", token, err)
		}
	}

	// Store models in Redis
	for modelName, modelConfig := range cfg.Models {
		if modelConfig.Pricing == nil {
			modelConfig.Pricing = &defaultPricing
		}
		if err := redisClient.SetModel(modelName, modelConfig); err != nil {
			return nil, fmt.Errorf("failed to store model %s in Redis: %w", modelName, err)
		}
	}

	return &cfg, nil
}

// GetRedisClient returns the Redis client instance
func GetRedisClient() *RedisConfig {
	return redisClient
}
