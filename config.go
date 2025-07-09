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
	Users  map[string]UserConfig  `json:"users"`
	Models map[string]ModelConfig `json:"models"`
}

type UserConfig struct {
	Limit  int      `json:"limit"`
	Budget int      `json:"budget"` // Budget in cents
	Models []string `json:"models"`
}

type ModelConfig struct {
	Providers []ProviderConfig `json:"providers"`
	Pricing   *PricingConfig   `json:"pricing,omitempty"` // Optional per-model pricing
}

type ProviderConfig struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

type PricingConfig struct {
	InputTokenPrice  float64 `json:"input_token_price"`  // Price per 1000 input tokens in USD
	OutputTokenPrice float64 `json:"output_token_price"` // Price per 1000 output tokens in USD
}

var defaultPricing = PricingConfig{
	InputTokenPrice:  0.0015, // $0.0015 per 1000 input tokens
	OutputTokenPrice: 0.002,  // $0.002 per 1000 output tokens
}

var (
	configCache      *Config
	configCacheMutex sync.RWMutex
)

// LoadConfig reads and parses the config.json file with caching
func LoadConfig(path string) (*Config, error) {
	configCacheMutex.Lock()
	defer configCacheMutex.Unlock()

	// Double-check after acquiring write lock
	if configCache != nil {
		return configCache, nil
	}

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

	// Set default pricing for models that don't have it configured
	for modelName, modelConfig := range cfg.Models {
		if modelConfig.Pricing == nil {
			modelConfig.Pricing = &defaultPricing
			cfg.Models[modelName] = modelConfig
		}
	}

	configCache = &cfg
	return &cfg, nil
}
