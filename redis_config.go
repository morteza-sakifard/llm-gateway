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

// Config operations
func (r *RedisConfig) SetConfig(cfg *Config) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return r.client.Set(r.ctx, "config", data, 0).Err()
}

func (r *RedisConfig) GetConfig() (*Config, error) {
	data, err := r.client.Get(r.ctx, "config").Result()
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal([]byte(data), &cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// User operations
func (r *RedisConfig) SetUser(token string, user UserConfig) error {
	data, err := json.Marshal(user)
	if err != nil {
		return err
	}
	return r.client.HSet(r.ctx, "users", token, data).Err()
}

func (r *RedisConfig) GetUser(token string) (*UserConfig, error) {
	data, err := r.client.HGet(r.ctx, "users", token).Result()
	if err != nil {
		return nil, err
	}

	var user UserConfig
	if err := json.Unmarshal([]byte(data), &user); err != nil {
		return nil, err
	}

	return &user, nil
}

func (r *RedisConfig) GetAllUsers() (map[string]UserConfig, error) {
	data, err := r.client.HGetAll(r.ctx, "users").Result()
	if err != nil {
		return nil, err
	}

	users := make(map[string]UserConfig)
	for token, userData := range data {
		var user UserConfig
		if err := json.Unmarshal([]byte(userData), &user); err != nil {
			return nil, err
		}
		users[token] = user
	}

	return users, nil
}

// Model operations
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

func (r *RedisConfig) GetUserUsage(token string) (*UserUsage, error) {
	key := fmt.Sprintf("usage:%s", token)
	data, err := r.client.HGetAll(r.ctx, key).Result()
	if err != nil {
		return nil, err
	}

	if len(data) == 0 {
		now := time.Now()
		return &UserUsage{
			RequestCount:        0,
			MinuteRequestCount:  0,
			TokenUsage:          0,
			LastResetTime:       now,
			LastMinuteResetTime: now,
		}, nil
	}

	var usage UserUsage
	if val, ok := data["request_count"]; ok {
		usage.RequestCount = parseInt64(val)
	}
	if val, ok := data["minute_request_count"]; ok {
		usage.MinuteRequestCount = parseInt64(val)
	}
	if val, ok := data["token_usage"]; ok {
		usage.TokenUsage = parseInt64(val)
	}
	if val, ok := data["last_reset_time"]; ok {
		if t, err := time.Parse(time.RFC3339, val); err == nil {
			usage.LastResetTime = t
		}
	}
	if val, ok := data["last_minute_reset_time"]; ok {
		if t, err := time.Parse(time.RFC3339, val); err == nil {
			usage.LastMinuteResetTime = t
		}
	}

	return &usage, nil
}

func (r *RedisConfig) SetUserUsage(token string, usage *UserUsage) error {
	key := fmt.Sprintf("usage:%s", token)
	data := map[string]interface{}{
		"request_count":          usage.RequestCount,
		"minute_request_count":   usage.MinuteRequestCount,
		"token_usage":            usage.TokenUsage,
		"last_reset_time":        usage.LastResetTime.Format(time.RFC3339),
		"last_minute_reset_time": usage.LastMinuteResetTime.Format(time.RFC3339),
	}

	return r.client.HMSet(r.ctx, key, data).Err()
}

func (r *RedisConfig) IncrementRequestCounters(token string) error {
	key := fmt.Sprintf("usage:%s", token)
	pipe := r.client.Pipeline()

	// Increment both hourly and minute counters
	pipe.HIncrBy(r.ctx, key, "request_count", 1)
	pipe.HIncrBy(r.ctx, key, "minute_request_count", 1)

	_, err := pipe.Exec(r.ctx)
	return err
}

func (r *RedisConfig) ResetUserUsageCounters(token string, resetHourly, resetMinute bool) error {
	key := fmt.Sprintf("usage:%s", token)

	_, err := r.GetUserUsage(token)
	if err != nil {
		return err
	}

	data := make(map[string]interface{})
	now := time.Now()

	if resetHourly {
		data["request_count"] = 0
		data["last_reset_time"] = now.Format(time.RFC3339)
	}

	if resetMinute {
		data["minute_request_count"] = 0
		data["last_minute_reset_time"] = now.Format(time.RFC3339)
	}

	// Only update if we have changes to make
	if len(data) > 0 {
		return r.client.HMSet(r.ctx, key, data).Err()
	}

	return nil
}

func (r *RedisConfig) ResetUserUsage(token string) error {
	key := fmt.Sprintf("usage:%s", token)
	now := time.Now()
	data := map[string]interface{}{
		"request_count":          0,
		"minute_request_count":   0,
		"token_usage":            0,
		"last_reset_time":        now.Format(time.RFC3339),
		"last_minute_reset_time": now.Format(time.RFC3339),
	}

	return r.client.HMSet(r.ctx, key, data).Err()
}

func (r *RedisConfig) IncrementRequestCount(token string) error {
	key := fmt.Sprintf("usage:%s", token)
	return r.client.HIncrBy(r.ctx, key, "request_count", 1).Err()
}

func (r *RedisConfig) IncrementTokenUsage(token string, cost int64) error {
	key := fmt.Sprintf("usage:%s", token)
	return r.client.HIncrBy(r.ctx, key, "token_usage", cost).Err()
}

func (r *RedisConfig) GetProviderCounter(modelName string) (uint64, error) {
	key := fmt.Sprintf("counter:%s", modelName)
	val, err := r.client.Get(r.ctx, key).Result()
	if err != nil {
		if err == redis.Nil {
			return 0, nil
		}
		return 0, err
	}

	return parseUint64(val), nil
}

func (r *RedisConfig) IncrementProviderCounter(modelName string) (uint64, error) {
	key := fmt.Sprintf("counter:%s", modelName)
	return r.client.Incr(r.ctx, key).Uint64()
}

// Health check
func (r *RedisConfig) Ping() error {
	return r.client.Ping(r.ctx).Err()
}

// Close connection
func (r *RedisConfig) Close() error {
	return r.client.Close()
}

// Helper functions
func parseInt64(s string) int64 {
	if s == "" {
		return 0
	}
	var val int64
	fmt.Sscanf(s, "%d", &val)
	return val
}

func parseUint64(s string) uint64 {
	if s == "" {
		return 0
	}
	var val uint64
	fmt.Sscanf(s, "%d", &val)
	return val
}
