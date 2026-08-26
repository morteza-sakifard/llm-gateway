// Package storage is the Redis-backed runtime store of the gateway. The etcd
// configuration is mirrored here at startup and on every hot reload; the
// proxy, rate limiter and admin API all read through this package.
//
// Redis layout:
//
//	teams                      hash: teamID  -> JSON TeamConfig
//	keys                       hash: apiKey  -> JSON KeyConfig
//	models                     hash: model   -> JSON ModelConfig
//	usage:<apiKey>             hash: per-key usage counters
//	usage:team:<teamID>        hash: per-team usage counters
//	counter:<model>            round-robin provider selection counter
package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/config"
)

// Redis hashes holding the configuration entities.
const (
	teamsHash  = "teams"
	keysHash   = "keys"
	modelsHash = "models"
)

// Store wraps the Redis client used by all gateway components.
type Store struct {
	client *redis.Client
	ctx    context.Context
}

// NewStore creates a Redis client from the given settings and verifies the
// connection with a ping.
func NewStore(settings config.RedisSettings) (*Store, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         settings.Address,
		Password:     settings.Password,
		DB:           settings.Database,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     100,
		MinIdleConns: 10,
	})

	s := &Store{client: rdb, ctx: context.Background()}
	if err := s.Ping(); err != nil {
		return nil, fmt.Errorf("failed to connect to Redis at %s: %w", settings.Address, err)
	}
	return s, nil
}

// Ping checks connectivity to Redis.
func (s *Store) Ping() error {
	return s.client.Ping(s.ctx).Err()
}

// Close closes the underlying Redis client.
func (s *Store) Close() error {
	return s.client.Close()
}

// ApplyConfig mirrors an etcd-loaded configuration into Redis, storing every
// team (with its keys stamped with their owning team) and model.
func (s *Store) ApplyConfig(cfg *config.Config) error {
	for teamID, team := range cfg.Teams {
		for key, keyCfg := range team.Keys {
			keyCfg.TeamID = teamID
			if err := s.SetKey(key, keyCfg); err != nil {
				return fmt.Errorf("failed to store key %s for team %s: %w", key, teamID, err)
			}
		}
		if err := s.SetTeam(teamID, team); err != nil {
			return fmt.Errorf("failed to store team %s: %w", teamID, err)
		}
	}

	for modelName, model := range cfg.Models {
		if err := s.SetModel(modelName, model); err != nil {
			return fmt.Errorf("failed to store model %s: %w", modelName, err)
		}
	}
	return nil
}

// SetTeam stores a team configuration.
func (s *Store) SetTeam(teamID string, team config.TeamConfig) error {
	data, err := json.Marshal(team)
	if err != nil {
		return err
	}
	return s.client.HSet(s.ctx, teamsHash, teamID, data).Err()
}

// GetTeam returns a single team configuration.
func (s *Store) GetTeam(teamID string) (*config.TeamConfig, error) {
	data, err := s.client.HGet(s.ctx, teamsHash, teamID).Result()
	if err != nil {
		return nil, err
	}

	var team config.TeamConfig
	if err := json.Unmarshal([]byte(data), &team); err != nil {
		return nil, err
	}
	return &team, nil
}

// GetAllTeams returns every stored team.
func (s *Store) GetAllTeams() (map[string]config.TeamConfig, error) {
	return decodeAll[config.TeamConfig](s.client.HGetAll(s.ctx, teamsHash).Val())
}

// SetKey stores a single API key configuration.
func (s *Store) SetKey(key string, keyCfg config.KeyConfig) error {
	data, err := json.Marshal(keyCfg)
	if err != nil {
		return err
	}
	return s.client.HSet(s.ctx, keysHash, key, data).Err()
}

// GetKey returns a single API key configuration.
func (s *Store) GetKey(key string) (*config.KeyConfig, error) {
	data, err := s.client.HGet(s.ctx, keysHash, key).Result()
	if err != nil {
		return nil, err
	}

	var keyCfg config.KeyConfig
	if err := json.Unmarshal([]byte(data), &keyCfg); err != nil {
		return nil, err
	}
	return &keyCfg, nil
}

// GetAllKeys returns every stored API key.
func (s *Store) GetAllKeys() (map[string]config.KeyConfig, error) {
	return decodeAll[config.KeyConfig](s.client.HGetAll(s.ctx, keysHash).Val())
}

// SetModel stores a model configuration.
func (s *Store) SetModel(name string, model config.ModelConfig) error {
	data, err := json.Marshal(model)
	if err != nil {
		return err
	}
	return s.client.HSet(s.ctx, modelsHash, name, data).Err()
}

// GetModel returns a single model configuration.
func (s *Store) GetModel(name string) (*config.ModelConfig, error) {
	data, err := s.client.HGet(s.ctx, modelsHash, name).Result()
	if err != nil {
		return nil, err
	}

	var model config.ModelConfig
	if err := json.Unmarshal([]byte(data), &model); err != nil {
		return nil, err
	}
	return &model, nil
}

// GetAllModels returns every stored model.
func (s *Store) GetAllModels() (map[string]config.ModelConfig, error) {
	return decodeAll[config.ModelConfig](s.client.HGetAll(s.ctx, modelsHash).Val())
}

// IncrementProviderCounter advances the round-robin counter of a model and
// returns the new value.
func (s *Store) IncrementProviderCounter(modelName string) (uint64, error) {
	key := fmt.Sprintf("counter:%s", modelName)
	return s.client.Incr(s.ctx, key).Uint64()
}

// decodeAll decodes every field of an HGETALL result as JSON of type T.
func decodeAll[T any](data map[string]string) (map[string]T, error) {
	result := make(map[string]T)
	for id, raw := range data {
		var item T
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return nil, err
		}
		result[id] = item
	}
	return result, nil
}
