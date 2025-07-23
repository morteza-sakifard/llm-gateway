package main

import (
	"net/http"
	"os"
	"strings"
)

// AuthMiddleware performs full validation: token, rate limiting, and budget checks.
func AuthMiddleware(limiter *RateLimiterStore, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		token := strings.TrimPrefix(auth, "Bearer ")

		allowed, reason := limiter.AllowRequest(token)
		if !allowed {
			http.Error(w, http.StatusText(reason), reason)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// AdminMiddleware protects administrative endpoints.
func AdminMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			token := strings.TrimPrefix(auth, "Bearer ")
			adminToken := os.Getenv("ADMIN_TOKEN")
			if adminToken == "" {
				adminToken = "admin-token"
			}

			if token != adminToken {
				http.Error(w, "Forbidden: Admin access required", http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
