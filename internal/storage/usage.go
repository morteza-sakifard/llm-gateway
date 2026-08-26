package storage

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/go-redis/redis/v8"
)

// Usage holds the per-minute and cumulative counters tracked for a key or a
// team. All values live in a single Redis hash per entity.
type Usage struct {
	MinuteRequestCount  int64     `json:"minute_request_count"`
	MinuteTokenCount    int64     `json:"minute_token_count"`
	TotalInputTokens    int64     `json:"total_input_tokens"`
	TotalOutputTokens   int64     `json:"total_output_tokens"`
	LastMinuteResetTime time.Time `json:"last_minute_reset_time"`
}

func keyUsageRedisKey(key string) string     { return fmt.Sprintf("usage:%s", key) }
func teamUsageRedisKey(teamID string) string { return fmt.Sprintf("usage:team:%s", teamID) }

// GetKeyUsage returns the usage counters of an API key; zeroed when unknown.
func (s *Store) GetKeyUsage(key string) (*Usage, error) {
	return s.getUsage(keyUsageRedisKey(key))
}

// GetTeamUsage returns the usage counters of a team; zeroed when unknown.
func (s *Store) GetTeamUsage(teamID string) (*Usage, error) {
	return s.getUsage(teamUsageRedisKey(teamID))
}

// IncrementMinuteRequestCounter bumps the per-minute request counter of a key.
func (s *Store) IncrementMinuteRequestCounter(key string) error {
	return s.client.HIncrBy(s.ctx, keyUsageRedisKey(key), "minute_request_count", 1).Err()
}

// RollbackMinuteRequestCounter undoes an increment for a key (best-effort
// compensation when a later step fails).
func (s *Store) RollbackMinuteRequestCounter(key string) error {
	return s.client.HIncrBy(s.ctx, keyUsageRedisKey(key), "minute_request_count", -1).Err()
}

// ResetKeyMinuteCounter zeroes the per-minute window of a key.
func (s *Store) ResetKeyMinuteCounter(key string) error {
	return resetMinuteWindow(s.client, s.ctx, keyUsageRedisKey(key))
}

// IncrementTeamMinuteRequestCounter bumps the per-minute request counter of a team.
func (s *Store) IncrementTeamMinuteRequestCounter(teamID string) error {
	return s.client.HIncrBy(s.ctx, teamUsageRedisKey(teamID), "minute_request_count", 1).Err()
}

// RollbackTeamMinuteRequestCounter undoes an increment for a team.
func (s *Store) RollbackTeamMinuteRequestCounter(teamID string) error {
	return s.client.HIncrBy(s.ctx, teamUsageRedisKey(teamID), "minute_request_count", -1).Err()
}

// ResetTeamMinuteCounter zeroes the per-minute window of a team.
func (s *Store) ResetTeamMinuteCounter(teamID string) error {
	return resetMinuteWindow(s.client, s.ctx, teamUsageRedisKey(teamID))
}

// UpdateTokenUsage adds prompt/completion token counts to both the per-key
// and per-team usage hashes in one pipeline: cumulative totals plus the
// per-minute counters used for rate limiting.
func (s *Store) UpdateTokenUsage(key, teamID string, promptTokens, completionTokens int64) error {
	keyHash := keyUsageRedisKey(key)
	teamHash := teamUsageRedisKey(teamID)
	total := promptTokens + completionTokens

	pipe := s.client.Pipeline()
	for _, hash := range []string{keyHash, teamHash} {
		pipe.HIncrBy(s.ctx, hash, "total_input_tokens", promptTokens)
		pipe.HIncrBy(s.ctx, hash, "total_output_tokens", completionTokens)
		pipe.HIncrBy(s.ctx, hash, "minute_token_count", total)
	}
	_, err := pipe.Exec(s.ctx)
	if err != nil {
		return fmt.Errorf("failed to update token usage for key '%s' and team '%s': %w", key, teamID, err)
	}
	return nil
}

func (s *Store) getUsage(redisKey string) (*Usage, error) {
	data, err := s.client.HGetAll(s.ctx, redisKey).Result()
	if err != nil {
		return nil, err
	}

	usage := &Usage{}
	if len(data) == 0 {
		usage.LastMinuteResetTime = time.Now()
		return usage, nil
	}

	usage.MinuteRequestCount = parseInt64(data["minute_request_count"])
	usage.MinuteTokenCount = parseInt64(data["minute_token_count"])
	usage.TotalInputTokens = parseInt64(data["total_input_tokens"])
	usage.TotalOutputTokens = parseInt64(data["total_output_tokens"])
	if raw, ok := data["last_minute_reset_time"]; ok {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			usage.LastMinuteResetTime = t
		}
	}
	return usage, nil
}

func resetMinuteWindow(client *redis.Client, ctx context.Context, redisKey string) error {
	data := map[string]interface{}{
		"minute_request_count":   0,
		"minute_token_count":     0,
		"last_minute_reset_time": time.Now().Format(time.RFC3339),
	}
	return client.HMSet(ctx, redisKey, data).Err()
}

func parseInt64(s string) int64 {
	val, _ := strconv.ParseInt(s, 10, 64)
	return val
}
