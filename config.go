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
	Budget int      `json:"budget"`
	Models []string `json:"models"`
}

type ModelConfig struct {
	Providers []ProviderConfig `json:"providers"`
}

type ProviderConfig struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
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

	configCache = &cfg
	return &cfg, nil
}
