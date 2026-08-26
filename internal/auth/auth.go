// Package auth provides the HTTP middlewares protecting gateway routes:
// bearer-token authentication for the proxy endpoints and admin-token
// authentication for the management API.
package auth

import (
	"net/http"
	"os"
	"strings"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/ratelimit"
)

// DefaultAdminToken is used when ADMIN_TOKEN is not configured. Change it in
// production by setting the environment variable.
const DefaultAdminToken = "admin-token"

// BearerToken extracts the API key from an Authorization: Bearer header.
func BearerToken(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// AdminToken returns the configured admin token.
func AdminToken() string {
	if token := os.Getenv("ADMIN_TOKEN"); token != "" {
		return token
	}
	return DefaultAdminToken
}

// Middleware enforces a valid, rate-limited API key before proxying.
func Middleware(limiter *ratelimit.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			apiKey := BearerToken(r)
			allowed, status := limiter.AllowRequest(apiKey)
			if !allowed {
				http.Error(w, http.StatusText(status), status)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// AdminMiddleware protects administrative endpoints with the admin token.
func AdminMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			if BearerToken(r) != AdminToken() {
				http.Error(w, "Forbidden: Admin access required", http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
