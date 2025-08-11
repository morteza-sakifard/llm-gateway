package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

const configPrefix = "/llm-gateway/"

func LoadRedisConfigFromEtcd(settings EtcdSettings) (*RedisSettings, error) {
	dialTimeout := time.Duration(settings.DialTimeoutSeconds) * time.Second
	if dialTimeout == 0 {
		dialTimeout = 5 * time.Second
	}

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   settings.Endpoints,
		DialTimeout: dialTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to etcd for redis config: %w", err)
	}
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	redisConfig := &RedisSettings{}

	addrResp, err := cli.Get(ctx, "/llm-gateway/config/redis/address")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch redis address from etcd: %w", err)
	}
	if len(addrResp.Kvs) == 0 {
		return nil, fmt.Errorf("redis address not found in etcd at /llm-gateway/config/redis/address")
	}
	redisConfig.Address = string(addrResp.Kvs[0].Value)

	passResp, err := cli.Get(ctx, "/llm-gateway/config/redis/password")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch redis password from etcd: %w", err)
	}
	if len(passResp.Kvs) > 0 {
		redisConfig.Password = string(passResp.Kvs[0].Value)
	} else {
		redisConfig.Password = ""
	}

	dbResp, err := cli.Get(ctx, "/llm-gateway/config/redis/database")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch redis database from etcd: %w", err)
	}
	if len(dbResp.Kvs) > 0 {
		db, err := strconv.Atoi(string(dbResp.Kvs[0].Value))
		if err != nil {
			return nil, fmt.Errorf("invalid redis database value in etcd: %w", err)
		}
		redisConfig.Database = db
	} else {
		redisConfig.Database = 0
	}

	return redisConfig, nil
}

func LoadConfigFromEtcd(settings EtcdSettings) (*Config, error) {
	dialTimeout := time.Duration(settings.DialTimeoutSeconds) * time.Second
	if dialTimeout == 0 {
		dialTimeout = 5 * time.Second
	}

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   settings.Endpoints,
		DialTimeout: dialTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to etcd: %w", err)
	}
	defer cli.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := cli.Get(ctx, configPrefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("failed to fetch config from etcd with prefix '%s': %w", configPrefix, err)
	}

	log.Printf("Found %d config keys in etcd.", len(resp.Kvs))

	etcdData := make(map[string]string)
	for _, kv := range resp.Kvs {
		etcdData[string(kv.Key)] = string(kv.Value)
	}

	cfg := &Config{
		Teams:  make(map[string]TeamConfig),
		Models: make(map[string]ModelConfig),
	}

	for key, value := range etcdData {
		parts := strings.Split(strings.TrimPrefix(key, "/"), "/")
		if len(parts) < 3 {
			continue
		}

		resourceType := parts[1] // "teams" or "models" or "config"

		switch resourceType {
		case "teams":
			if err := parseTeamConfig(cfg, parts[2:], value); err != nil {
				return nil, fmt.Errorf("error parsing team config for key '%s': %w", key, err)
			}
		case "models":
			if err := parseModelConfig(cfg, parts[2:], value); err != nil {
				return nil, fmt.Errorf("error parsing model config for key '%s': %w", key, err)
			}
		}
	}

	return cfg, nil
}

func parseTeamConfig(cfg *Config, parts []string, value string) error {
	if len(parts) < 2 {
		return fmt.Errorf("invalid team key structure")
	}
	teamName := parts[0]

	// Initialize team if it doesn't exist
	team, ok := cfg.Teams[teamName]
	if !ok {
		team = TeamConfig{Keys: make(map[string]KeyConfig)}
	}

	field := parts[1]
	switch field {
	case "budget":
		budget, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		team.Budget = budget
	case "rate_limit":
		if len(parts) != 3 {
			return fmt.Errorf("invalid rate_limit key structure for team")
		}
		limitType := parts[2]
		limit, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if limitType == "requests_per_minute" {
			team.RateLimit.RequestsPerMinute = limit
		} else if limitType == "tokens_per_minute" {
			team.RateLimit.TokensPerMinute = limit
		}
	case "keys":
		if len(parts) < 4 {
			return fmt.Errorf("invalid key structure for team")
		}
		keyToken := parts[2]
		keyField := parts[3]

		keyConf, keyOk := team.Keys[keyToken]
		if !keyOk {
			keyConf = KeyConfig{}
		}

		if keyField == "rate_limit" {
			if len(parts) != 5 {
				return fmt.Errorf("invalid rate_limit key structure for key")
			}
			limitType := parts[4]
			limit, err := strconv.Atoi(value)
			if err != nil {
				return err
			}
			if limitType == "requests_per_minute" {
				keyConf.RateLimit.RequestsPerMinute = limit
			} else if limitType == "tokens_per_minute" {
				keyConf.RateLimit.TokensPerMinute = limit
			}
		} else if keyField == "models" {
			var models []string
			if err := json.Unmarshal([]byte(value), &models); err != nil {
				return fmt.Errorf("failed to parse models JSON: %w", err)
			}
			keyConf.Models = models
		}
		team.Keys[keyToken] = keyConf
	}
	cfg.Teams[teamName] = team
	return nil
}

func parseModelConfig(cfg *Config, parts []string, value string) error {
	if len(parts) < 2 {
		return fmt.Errorf("invalid model key structure")
	}
	modelName := parts[0]

	// Initialize model if it doesn't exist
	model, ok := cfg.Models[modelName]
	if !ok {
		model = ModelConfig{Pricing: &PricingConfig{}}
	}

	field := parts[1]
	switch field {
	case "pricing":
		if len(parts) != 3 {
			return fmt.Errorf("invalid pricing key structure")
		}
		priceType := parts[2]
		price, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return err
		}
		if model.Pricing == nil {
			model.Pricing = &PricingConfig{}
		}
		if priceType == "input_token_price" {
			model.Pricing.InputTokenPrice = price
		} else if priceType == "output_token_price" {
			model.Pricing.OutputTokenPrice = price
		}
	case "providers":
		var providers []ProviderConfig
		if err := json.Unmarshal([]byte(value), &providers); err != nil {
			return fmt.Errorf("failed to parse providers JSON: %w", err)
		}
		model.Providers = providers
	}
	cfg.Models[modelName] = model
	return nil
}
