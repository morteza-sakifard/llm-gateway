package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/go-redis/redis/v8"
	"time"
)

type RedisConfig struct {
	client *redis.Client
	ctx    context.Context
}

type TeamUsage struct {
	MinuteRequestCount  int64     `json:"minute_request_count"`
	MinuteTokenCount    int64     `json:"minute_token_count"`
	TotalInputTokens    int64     `json:"total_input_tokens"`
	TotalOutputTokens   int64     `json:"total_output_tokens"`
	LastMinuteResetTime time.Time `json:"last_minute_reset_time"`
}

func NewRedisConfig(addr, password string, db int) *RedisConfig {
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     100,
		MinIdleConns: 10,
	})

	return &RedisConfig{
		client: rdb,
		ctx:    context.Background(),
	}
}

func (r *RedisConfig) SetTeam(teamID string, teamConfig TeamConfig) error {
	data, err := json.Marshal(teamConfig)
	if err != nil {
		return err
	}
	return r.client.HSet(r.ctx, "teams", teamID, data).Err()
}

func (r *RedisConfig) GetTeam(teamID string) (*TeamConfig, error) {
	data, err := r.client.HGet(r.ctx, "teams", teamID).Result()
	if err != nil {
		return nil, err
	}

	var teamConfig TeamConfig
	if err := json.Unmarshal([]byte(data), &teamConfig); err != nil {
		return nil, err
	}
	return &teamConfig, nil
}

func (r *RedisConfig) GetAllTeams() (map[string]TeamConfig, error) {
	data, err := r.client.HGetAll(r.ctx, "teams").Result()
	if err != nil {
		return nil, err
	}

	teams := make(map[string]TeamConfig)
	for id, teamData := range data {
		var teamConfig TeamConfig
		if err := json.Unmarshal([]byte(teamData), &teamConfig); err != nil {
			return nil, err
		}
		teams[id] = teamConfig
	}
	return teams, nil
}

func (r *RedisConfig) DeleteTeam(teamID string) error {
	return r.client.HDel(r.ctx, "teams", teamID).Err()
}

func (r *RedisConfig) GetTeamUsage(teamID string) (*TeamUsage, error) {
	redisKey := fmt.Sprintf("usage:team:%s", teamID)
	data, err := r.client.HGetAll(r.ctx, redisKey).Result()
	if err != nil {
		return nil, err
	}

	if len(data) == 0 {
		return &TeamUsage{
			MinuteRequestCount:  0,
			MinuteTokenCount:    0,
			TotalInputTokens:    0,
			TotalOutputTokens:   0,
			LastMinuteResetTime: time.Now(),
		}, nil
	}

	var usage TeamUsage
	if val, ok := data["minute_request_count"]; ok {
		usage.MinuteRequestCount = parseInt64(val)
	}
	if val, ok := data["minute_token_count"]; ok {
		usage.MinuteTokenCount = parseInt64(val)
	}
	if val, ok := data["total_input_tokens"]; ok {
		usage.TotalInputTokens = parseInt64(val)
	}
	if val, ok := data["total_output_tokens"]; ok {
		usage.TotalOutputTokens = parseInt64(val)
	}
	if val, ok := data["last_minute_reset_time"]; ok {
		if t, err := time.Parse(time.RFC3339, val); err == nil {
			usage.LastMinuteResetTime = t
		}
	}
	return &usage, nil
}

func (r *RedisConfig) IncrementTeamMinuteRequestCounter(teamID string) error {
	redisKey := fmt.Sprintf("usage:team:%s", teamID)
	return r.client.HIncrBy(r.ctx, redisKey, "minute_request_count", 1).Err()
}

func (r *RedisConfig) ResetTeamMinuteCounter(teamID string) error {
	redisKey := fmt.Sprintf("usage:team:%s", teamID)
	data := map[string]interface{}{
		"minute_request_count":   0,
		"minute_token_count":     0,
		"last_minute_reset_time": time.Now().Format(time.RFC3339),
	}
	return r.client.HMSet(r.ctx, redisKey, data).Err()
}

func (r *RedisConfig) SetKey(key string, keyConfig KeyConfig) error {
	data, err := json.Marshal(keyConfig)
	if err != nil {
		return err
	}
	return r.client.HSet(r.ctx, "keys", key, data).Err()
}

func (r *RedisConfig) GetKey(key string) (*KeyConfig, error) {
	data, err := r.client.HGet(r.ctx, "keys", key).Result()
	if err != nil {
		return nil, err
	}

	var keyConfig KeyConfig
	if err := json.Unmarshal([]byte(data), &keyConfig); err != nil {
		return nil, err
	}

	return &keyConfig, nil
}

func (r *RedisConfig) GetAllKeys() (map[string]KeyConfig, error) {
	data, err := r.client.HGetAll(r.ctx, "keys").Result()
	if err != nil {
		return nil, err
	}

	keys := make(map[string]KeyConfig)
	for key, keyData := range data {
		var keyConfig KeyConfig
		if err := json.Unmarshal([]byte(keyData), &keyConfig); err != nil {
			return nil, err
		}
		keys[key] = keyConfig
	}

	return keys, nil
}

func (r *RedisConfig) SetModel(name string, model ModelConfig) error {
	data, err := json.Marshal(model)
	if err != nil {
		return err
	}
	return r.client.HSet(r.ctx, "models", name, data).Err()
}

func (r *RedisConfig) GetModel(name string) (*ModelConfig, error) {
	data, err := r.client.HGet(r.ctx, "models", name).Result()
	if err != nil {
		return nil, err
	}

	var model ModelConfig
	if err := json.Unmarshal([]byte(data), &model); err != nil {
		return nil, err
	}

	return &model, nil
}

func (r *RedisConfig) GetAllModels() (map[string]ModelConfig, error) {
	data, err := r.client.HGetAll(r.ctx, "models").Result()
	if err != nil {
		return nil, err
	}

	models := make(map[string]ModelConfig)
	for name, modelData := range data {
		var model ModelConfig
		if err := json.Unmarshal([]byte(modelData), &model); err != nil {
			return nil, err
		}
		models[name] = model
	}

	return models, nil
}

func (r *RedisConfig) GetKeyUsage(key string) (*KeyUsage, error) {
	redisKey := fmt.Sprintf("usage:%s", key)
	data, err := r.client.HGetAll(r.ctx, redisKey).Result()
	if err != nil {
		return nil, err
	}

	if len(data) == 0 {
		now := time.Now()
		return &KeyUsage{
			MinuteRequestCount:  0,
			MinuteTokenCount:    0,
			TotalInputTokens:    0,
			TotalOutputTokens:   0,
			LastMinuteResetTime: now,
		}, nil
	}

	var usage KeyUsage
	if val, ok := data["minute_request_count"]; ok {
		usage.MinuteRequestCount = parseInt64(val)
	}
	if val, ok := data["minute_token_count"]; ok {
		usage.MinuteTokenCount = parseInt64(val)
	}
	if val, ok := data["total_input_tokens"]; ok {
		usage.TotalInputTokens = parseInt64(val)
	}
	if val, ok := data["total_output_tokens"]; ok {
		usage.TotalOutputTokens = parseInt64(val)
	}
	if val, ok := data["last_minute_reset_time"]; ok {
		if t, err := time.Parse(time.RFC3339, val); err == nil {
			usage.LastMinuteResetTime = t
		}
	}

	return &usage, nil
}

func (r *RedisConfig) IncrementMinuteRequestCounter(key string) error {
	redisKey := fmt.Sprintf("usage:%s", key)
	return r.client.HIncrBy(r.ctx, redisKey, "minute_request_count", 1).Err()
}

func (r *RedisConfig) ResetKeyMinuteCounter(key string) error {
	redisKey := fmt.Sprintf("usage:%s", key)

	data := map[string]interface{}{
		"minute_request_count":   0,
		"minute_token_count":     0,
		"last_minute_reset_time": time.Now().Format(time.RFC3339),
	}

	return r.client.HMSet(r.ctx, redisKey, data).Err()
}

func (r *RedisConfig) IncrementProviderCounter(modelName string) (uint64, error) {
	key := fmt.Sprintf("counter:%s", modelName)
	return r.client.Incr(r.ctx, key).Uint64()
}

func (r *RedisConfig) Ping() error {
	return r.client.Ping(r.ctx).Err()
}

func (r *RedisConfig) Close() error {
	return r.client.Close()
}

func parseInt64(s string) int64 {
	if s == "" {
		return 0
	}
	var val int64
	fmt.Sscanf(s, "%d", &val)
	return val
}
