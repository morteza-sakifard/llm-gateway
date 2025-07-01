package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func SetupRouter(cfg *Config, limiter *RateLimiterStore) http.Handler {
	r := chi.NewRouter()

	if cfg.Debug {
		r.Use(middleware.RealIP)
		r.Use(middleware.Recoverer)
		r.Use(middleware.Logger)
	}

	proxy := NewBackendProxy(cfg.Models)

	r.Use(func(next http.Handler) http.Handler {
		return AuthMiddleware(limiter, next)
	})

	// Updated proxy handler to accept config and limiter
	r.Route("/v1", func(r chi.Router) {
		r.MethodFunc("POST", "/*", proxy.ProxyHandler(cfg, limiter))
		r.MethodFunc("GET", "/*", proxy.ProxyHandler(cfg, limiter))
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	})

	return r
}
