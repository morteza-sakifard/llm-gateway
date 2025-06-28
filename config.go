package main

import (
	"encoding/json"
	"log"
	"os"
)

type UserConfig struct {
	RateLimitPerMinute int      `json:"rate_limit_per_minute"`
	HourlyBudgetTokens int      `json:"hourly_budget_tokens"`
	EnabledLLMs        []string `json:"enabled_llms"`
}

type VLLMBackend struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	LLMID string `json:"llm_id"`
}

type Config struct {
	UserTokens   map[string]UserConfig `json:"user_tokens"`
	VLLMBackends []VLLMBackend         `json:"vllm_backends"`
}

func LoadConfig() *Config {
	file, err := os.Open("config.json")
	if err != nil {
		log.Fatalf("Error loading config.json: %v", err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		log.Fatalf("Error parsing config.json: %v", err)
	}

	log.Printf("Loaded %d user tokens and %d VLLM backends from config", len(cfg.UserTokens), len(cfg.VLLMBackends))
	return &cfg
}
