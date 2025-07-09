package main

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func SetupRouter(cfg *Config, limiter *RateLimiterStore) http.Handler {
	r := chi.NewRouter()

	if cfg.Debug {
		r.Use(middleware.RealIP)
		r.Use(middleware.Recoverer)
		r.Use(middleware.RequestID)
		r.Use(middleware.Logger)
	}

	r.Use(middleware.Timeout(300 * time.Second))

	proxy := NewBackendProxy(cfg.Models)

	r.Use(func(next http.Handler) http.Handler {
		return AuthMiddleware(limiter, next)
	})

	r.Route("/v1", func(r chi.Router) {
		r.Post("/*", proxy.ProxyHandler(cfg, limiter))
		r.Get("/*", proxy.ProxyHandler(cfg, limiter))
	})

	return r
}
