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

		r.Post("/teams/{id}", admin.CreateTeam)
		r.Get("/teams/{id}", admin.GetTeam)
		r.Get("/teams", admin.ListTeams)
		r.Delete("/teams/{id}", admin.DeleteTeam)
		r.Put("/teams/{id}/rpm", admin.UpdateTeamRPM)
		r.Put("/teams/{id}/tpm", admin.UpdateTeamTPM)
		r.Put("/teams/{id}/budget", admin.UpdateTeamBudget)
		r.Post("/teams/{id}/usage/reset", admin.ResetTeamLimit)

		r.Post("/teams/{teamID}/keys/{key}", admin.CreateKey)
		r.Get("/teams/{teamID}/keys/{key}", admin.GetKey)
		r.Put("/teams/{teamID}/keys/{key}", admin.UpdateKey)
		r.Delete("/teams/{teamID}/keys/{key}", admin.DeleteKey)
		r.Put("/teams/{teamID}/keys/{key}/rpm", admin.UpdateKeyRPM)
		r.Put("/teams/{teamID}/keys/{key}/tpm", admin.UpdateKeyTPM)

		r.Post("/models/{name}", admin.CreateModel)
		r.Get("/models/{name}", admin.GetModel)
		r.Put("/models/{name}", admin.UpdateModel)
		r.Delete("/models/{name}", admin.DeleteModel)
		r.Get("/models", admin.ListModels)

		r.Get("/keys", admin.ListAllKeys)
		r.Get("/usage", admin.GetAllUsage)
		r.Get("/usage/{key}", admin.GetKeyUsage)
		r.Post("/usage/{key}/reset", admin.ResetKeyLimit)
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
