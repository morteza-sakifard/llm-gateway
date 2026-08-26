// Package ratelimit enforces per-key and per-team request/token limits
// against sliding one-minute windows stored in Redis.
package ratelimit

import (
	"log"
	"net/http"
	"time"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/config"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/storage"
)

// window is the rate-limit granularity; counters are reset lazily after it elapses.
const window = time.Minute

// Limiter decides whether an API key may perform another request and keeps
// usage accounting up to date once responses come back from the backend.
type Limiter struct {
	store *storage.Store
}

// New creates a limiter backed by the given store.
func New(store *storage.Store) *Limiter {
	return &Limiter{store: store}
}

// AllowRequest checks the key and team limits for one incoming request. It
// returns the HTTP status to answer with when the request is denied. On
// success it also counts the request in both per-minute windows.
func (l *Limiter) AllowRequest(apiKey string) (bool, int) {
	keyCfg, err := l.store.GetKey(apiKey)
	if err != nil {
		return false, http.StatusUnauthorized
	}
	if keyCfg.TeamID == "" {
		log.Printf("Error: key %s is not associated with any team", apiKey)
		return false, http.StatusInternalServerError
	}

	teamCfg, err := l.store.GetTeam(keyCfg.TeamID)
	if err != nil {
		log.Printf("Error: team %s for key %s not found", keyCfg.TeamID, apiKey)
		return false, http.StatusInternalServerError
	}

	keyUsage, err := l.store.GetKeyUsage(apiKey)
	if err != nil {
		return false, http.StatusInternalServerError
	}
	teamUsage, err := l.store.GetTeamUsage(keyCfg.TeamID)
	if err != nil {
		return false, http.StatusInternalServerError
	}

	now := time.Now()
	if now.Sub(keyUsage.LastMinuteResetTime) > window {
		if err := l.store.ResetKeyMinuteCounter(apiKey); err != nil {
			return false, http.StatusInternalServerError
		}
		keyUsage.MinuteRequestCount = 0
		keyUsage.MinuteTokenCount = 0
	}
	if now.Sub(teamUsage.LastMinuteResetTime) > window {
		if err := l.store.ResetTeamMinuteCounter(keyCfg.TeamID); err != nil {
			return false, http.StatusInternalServerError
		}
		teamUsage.MinuteRequestCount = 0
		teamUsage.MinuteTokenCount = 0
	}

	if keyUsage.MinuteRequestCount >= int64(keyCfg.RateLimit.RequestsPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if teamUsage.MinuteRequestCount >= int64(teamCfg.RateLimit.RequestsPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if keyCfg.RateLimit.TokensPerMinute > 0 && keyUsage.MinuteTokenCount >= int64(keyCfg.RateLimit.TokensPerMinute) {
		return false, http.StatusTooManyRequests
	}
	if teamCfg.RateLimit.TokensPerMinute > 0 && teamUsage.MinuteTokenCount >= int64(teamCfg.RateLimit.TokensPerMinute) {
		return false, http.StatusTooManyRequests
	}

	if err := l.store.IncrementMinuteRequestCounter(apiKey); err != nil {
		return false, http.StatusInternalServerError
	}
	if err := l.store.IncrementTeamMinuteRequestCounter(keyCfg.TeamID); err != nil {
		_ = l.store.RollbackMinuteRequestCounter(apiKey)
		return false, http.StatusInternalServerError
	}

	return true, http.StatusOK
}

// UpdateTokenUsage records token consumption of a completed request against
// both the API key and its owning team.
func (l *Limiter) UpdateTokenUsage(apiKey string, promptTokens, completionTokens int) error {
	keyCfg, err := l.store.GetKey(apiKey)
	if err != nil {
		log.Printf("Error getting key config for '%s' while updating usage: %v", apiKey, err)
		return err
	}
	return l.store.UpdateTokenUsage(
		apiKey,
		keyCfg.TeamID,
		int64(promptTokens),
		int64(completionTokens),
	)
}

// ModelAllowed reports whether a key is authorized for a model.
func ModelAllowed(keyCfg *config.KeyConfig, modelName string) bool {
	for _, allowed := range keyCfg.Models {
		if allowed == modelName {
			return true
		}
	}
	return false
}
