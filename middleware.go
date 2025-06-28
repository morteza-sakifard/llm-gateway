package main

import (
	"net/http"
)

func AuthMiddleware(limiter *RateLimiterStore, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey := r.Header.Get("Authorization")
		if apiKey == "" {
			http.Error(w, "Missing API Key", http.StatusUnauthorized)
			return
		}

		// For demo: assume every request "uses" 500 tokens
		requestedTokens := 500

		allowed, reason := limiter.AllowRequest(apiKey, requestedTokens)
		if !allowed {
			http.Error(w, reason, http.StatusTooManyRequests)
			return
		}

		next.ServeHTTP(w, r)
	})
}
