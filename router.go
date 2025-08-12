package main

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func SetupRouter(limiter *RateLimiterStore) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)

	r.Use(middleware.Timeout(300 * time.Second))

	proxy := NewBackendProxy(GetRedisClient())
	admin := NewAdminHandler(GetRedisClient())

	r.Route("/admin", func(r chi.Router) {
		r.Use(AdminMiddleware())

		r.Get("/health", admin.HealthCheck)
		r.Get("/health/models", admin.CheckAllModelsHealth)

		r.Get("/teams/{id}", admin.GetTeam)
		r.Get("/teams", admin.ListTeams)
		r.Get("/teams/{teamID}/keys/{key}", admin.GetKey)

		r.Get("/models/{name}", admin.GetModel)
		r.Get("/models", admin.ListModels)

		r.Get("/keys", admin.ListAllKeys)
		r.Get("/usage", admin.GetAllUsage)
		r.Get("/usage/{key}", admin.GetKeyUsage)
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
