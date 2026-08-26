// Package config defines the gateway configuration model. The configuration
// lives in etcd, is loaded with the etcd package (see internal/etcdconfig),
// mirrored into Redis by the storage package, and hot-reloaded via etcd watch.
package config

import "fmt"

// EtcdSettings describes how to reach the etcd cluster.
type EtcdSettings struct {
	Endpoints          []string `json:"endpoints"`
	DialTimeoutSeconds int      `json:"dial_timeout_seconds"`
}

// RedisSettings describes the Redis instance used as runtime data store.
type RedisSettings struct {
	Address  string `json:"address"`
	Password string `json:"password"`
	Database int    `json:"database"`
}

// Config is the root configuration document loaded from etcd under a prefix
// (by default /llm-gateway). Each field maps onto a subtree of that prefix.
type Config struct {
	Listen string                 `json:"listen"`
	Redis  RedisSettings          `etcd:"config/redis"`
	Teams  map[string]TeamConfig  `etcd:"teams"`
	Models map[string]ModelConfig `etcd:"models"`
	Etcd   EtcdSettings
}

// RateLimitConfig holds per-minute rate limit values.
type RateLimitConfig struct {
	RequestsPerMinute int `etcd:"requests_per_minute" json:"requests_per_minute"`
	TokensPerMinute   int `etcd:"tokens_per_minute" json:"tokens_per_minute"`
}

// TeamConfig groups API keys under shared team-wide rate limits.
type TeamConfig struct {
	RateLimit RateLimitConfig      `etcd:"rate_limit" json:"rate_limit"`
	Keys      map[string]KeyConfig `etcd:"keys" json:"keys,omitempty"`
}

// KeyConfig is a single API key: its own limits plus the models it may use.
type KeyConfig struct {
	TeamID    string          `json:"team_id"`
	RateLimit RateLimitConfig `etcd:"rate_limit"`
	Models    []string        `etcd:"models"`
}

// ModelConfig maps a public model name onto one or more backend providers.
type ModelConfig struct {
	Providers []ProviderConfig `etcd:"providers"`
}

// ProviderConfig is one OpenAI-compatible backend serving the model.
type ProviderConfig struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

// Validate checks the configuration for structural and semantic errors before
// it is applied. It is also run on every etcd change; an invalid update is
// rejected and the previous state keeps serving traffic.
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

	for teamName, team := range cfg.Teams {
		if teamName == "" {
			return fmt.Errorf("team name cannot be empty")
		}
		if team.RateLimit.RequestsPerMinute <= 0 {
			return fmt.Errorf("team requests per minute (RPM) must be positive for team %s", teamName)
		}
		if team.RateLimit.TokensPerMinute < 0 {
			return fmt.Errorf("team tokens per minute (TPM) must be non-negative for team %s", teamName)
		}
		if len(team.Keys) == 0 {
			return fmt.Errorf("team must have at least one key for team %s", teamName)
		}

		for key, keyCfg := range team.Keys {
			if key == "" {
				return fmt.Errorf("key cannot be empty for team %s", teamName)
			}
			if keyCfg.RateLimit.RequestsPerMinute <= 0 {
				return fmt.Errorf("key requests per minute (RPM) must be positive for key %s", key)
			}
			if keyCfg.RateLimit.TokensPerMinute < 0 {
				return fmt.Errorf("key tokens per minute (TPM) must be non-negative for key %s", key)
			}
			if len(keyCfg.Models) == 0 {
				return fmt.Errorf("key must have at least one model for key %s", key)
			}
		}
	}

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
