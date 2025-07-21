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
	admin := NewAdminHandler(GetRedisClient())

	// Admin routes (protected by admin token)
	r.Route("/admin", func(r chi.Router) {
		r.Use(AdminMiddleware())

		// Health check
		r.Get("/health", admin.HealthCheck)
		r.Get("/health/models", admin.CheckAllModelsHealth)

		// User management
		r.Post("/users/{token}", admin.CreateUser)
		r.Get("/users/{token}", admin.GetUser)
		r.Put("/users/{token}", admin.UpdateUser)
		r.Delete("/users/{token}", admin.DeleteUser)
		r.Get("/users", admin.ListUsers)
		r.Put("/users/{token}/budget", admin.UpdateUserBudget)
		r.Put("/users/{token}/rate-limit", admin.UpdateUserRateLimit)

		// Model management
		r.Post("/models/{name}", admin.CreateModel)
		r.Get("/models/{name}", admin.GetModel)
		r.Put("/models/{name}", admin.UpdateModel)
		r.Delete("/models/{name}", admin.DeleteModel)
		r.Get("/models", admin.ListModels)

		// Usage management
		r.Get("/usage/{token}", admin.GetUserUsage)
		r.Post("/usage/{token}/reset", admin.ResetUserUsage)
		r.Get("/usage", admin.GetAllUsage)
	})

	r.Route("/v1", func(r chi.Router) {
		r.Get("/models", proxy.ListAvailableModelsHandler)

		r.Group(func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return AuthMiddleware(limiter, next)
			})

			r.Post("/*", proxy.ProxyHandler(limiter))
			r.Get("/*", proxy.ProxyHandler(limiter))
		})
	})

	return r
}
