package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

type ConfigWatcher struct {
	settings EtcdSettings
	redis    *RedisConfig
	etcd     *clientv3.Client
}

func NewConfigWatcher(settings EtcdSettings, redis *RedisConfig) (*ConfigWatcher, error) {
	dialTimeout := time.Duration(settings.DialTimeoutSeconds) * time.Second
	if dialTimeout == 0 {
		dialTimeout = 5 * time.Second
	}

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   settings.Endpoints,
		DialTimeout: dialTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("watcher failed to connect to etcd: %w", err)
	}

	return &ConfigWatcher{
		settings: settings,
		redis:    redis,
		etcd:     cli,
	}, nil
}

func (cw *ConfigWatcher) Start() {
	defer cw.etcd.Close()
	log.Println("Starting etcd watcher for live config updates...")

	watchChan := cw.etcd.Watch(context.Background(), configPrefix, clientv3.WithPrefix())

	for watchResp := range watchChan {
		for _, event := range watchResp.Events {
			log.Printf("etcd event detected: Type=%s, Key=%s", event.Type, event.Kv.Key)
			if err := cw.processEvent(event); err != nil {
				log.Printf("Error processing etcd event for key '%s': %v", event.Kv.Key, err)
			}
		}
	}
}

func (cw *ConfigWatcher) processEvent(event *clientv3.Event) error {
	key := string(event.Kv.Key)
	value := string(event.Kv.Value)
	parts := strings.Split(strings.TrimPrefix(key, "/"), "/")

	if len(parts) < 3 {
		return fmt.Errorf("invalid key format")
	}

	resourceType := parts[1]

	switch resourceType {
	case "teams":
		return cw.handleTeamOrKeyChange(event.Type, parts[2:], value)
	case "models":
		return cw.handleModelChange(event.Type, parts[2:], value)
	default:
		return fmt.Errorf("unknown resource type: %s", resourceType)
	}
}

func (cw *ConfigWatcher) handleTeamOrKeyChange(eventType mvccpb.Event_EventType, parts []string, value string) error {
	if len(parts) < 1 {
		return fmt.Errorf("invalid team/key parts")
	}

	if len(parts) >= 3 && parts[1] == "keys" {
		teamName := parts[0]
		keyToken := parts[2]

		if eventType == mvccpb.DELETE {
			log.Printf("Deleting key '%s' from Redis.", keyToken)
			return cw.redis.client.HDel(cw.redis.ctx, "keys", keyToken).Err()
		}

		keyConfig, err := cw.redis.GetKey(keyToken)
		if err != nil {
			keyConfig = &KeyConfig{TeamID: teamName}
		}

		if err := parseKeyField(keyConfig, parts[3:], value); err != nil {
			return err
		}
		log.Printf("Updating key '%s' in Redis.", keyToken)
		return cw.redis.SetKey(keyToken, *keyConfig)

	} else {
		teamName := parts[0]

		if eventType == mvccpb.DELETE {
			log.Printf("Deleting team '%s' from Redis.", teamName)
			return cw.redis.DeleteTeam(teamName)
		}

		teamConfig, err := cw.redis.GetTeam(teamName)
		if err != nil {
			teamConfig = &TeamConfig{}
		}

		if err := parseTeamField(teamConfig, parts[1:], value); err != nil {
			return err
		}
		log.Printf("Updating team '%s' in Redis.", teamName)
		return cw.redis.SetTeam(teamName, *teamConfig)
	}
}

func (cw *ConfigWatcher) handleModelChange(eventType mvccpb.Event_EventType, parts []string, value string) error {
	if len(parts) < 1 {
		return fmt.Errorf("invalid model parts")
	}
	modelName := parts[0]

	if eventType == mvccpb.DELETE {
		log.Printf("Deleting model '%s' from Redis.", modelName)
		return cw.redis.client.HDel(cw.redis.ctx, "models", modelName).Err()
	}

	modelConfig, err := cw.redis.GetModel(modelName)
	if err != nil {
		modelConfig = &ModelConfig{}
	}

	if err := parseModelField(modelConfig, parts[1:], value); err != nil {
		return err
	}
	log.Printf("Updating model '%s' in Redis.", modelName)
	return cw.redis.SetModel(modelName, *modelConfig)
}

func parseTeamField(team *TeamConfig, parts []string, value string) error {
	field := parts[0]
	switch field {
	case "budget":
		budget, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		team.Budget = budget
	case "rate_limit":
		limitType := parts[1]
		limit, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if limitType == "requests_per_minute" {
			team.RateLimit.RequestsPerMinute = limit
		} else if limitType == "tokens_per_minute" {
			team.RateLimit.TokensPerMinute = limit
		}
	}
	return nil
}

func parseKeyField(key *KeyConfig, parts []string, value string) error {
	field := parts[0]
	switch field {
	case "models":
		var models []string
		if err := json.Unmarshal([]byte(value), &models); err != nil {
			return err
		}
		key.Models = models
	case "rate_limit":
		limitType := parts[1]
		limit, err := strconv.Atoi(value)
		if err != nil {
			return err
		}
		if limitType == "requests_per_minute" {
			key.RateLimit.RequestsPerMinute = limit
		} else if limitType == "tokens_per_minute" {
			key.RateLimit.TokensPerMinute = limit
		}
	}
	return nil
}

func parseModelField(model *ModelConfig, parts []string, value string) error {
	field := parts[0]
	switch field {
	case "providers":
		var providers []ProviderConfig
		if err := json.Unmarshal([]byte(value), &providers); err != nil {
			return err
		}
		model.Providers = providers
	case "pricing":
		priceType := parts[1]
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
	}
	return nil
}
