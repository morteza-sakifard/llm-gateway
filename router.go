package main

import (
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func SetupRouter(limiter *RateLimiterStore) http.Handler {
	r := chi.NewRouter()

	// Get config from Redis for debug setting
	cfg, err := GetRedisClient().GetConfig()
	if err != nil {
		log.Println("Warning: Could not get config from Redis, using default settings")
	}

	if cfg != nil && cfg.Debug {
		r.Use(middleware.RealIP)
		r.Use(middleware.Recoverer)
		r.Use(middleware.RequestID)
		r.Use(middleware.Logger)
	}

	r.Use(middleware.Timeout(300 * time.Second))

	proxy := NewBackendProxy(GetRedisClient())

	r.Use(func(next http.Handler) http.Handler {
		return AuthMiddleware(limiter, next)
	})

	r.Route("/v1", func(r chi.Router) {
		r.Post("/*", proxy.ProxyHandler(limiter))
		r.Get("/*", proxy.ProxyHandler(limiter))
	})

	return r
}
