package main

import (
	"encoding/json"
	"fmt"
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

// LoadConfig reads and parses the config.json file and initializes Redis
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
	initOnce.Do(func() {
		redisClient = NewRedisConfig(cfg.Redis.Address, cfg.Redis.Password, cfg.Redis.Database)
	})

	// Test Redis connection
	if err := redisClient.Ping(); err != nil {
		return nil, fmt.Errorf("failed to connect to Redis: %w", err)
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
