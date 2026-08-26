// Package router assembles the gateway HTTP surface: the admin API and the
// OpenAI-compatible proxy endpoints.
package router

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/admin"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/auth"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/proxy"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/ratelimit"
	"git.ai-platform.ir/sharifaiplatform/core/llmgateway/internal/storage"
)

// requestTimeout matches the streaming write budget of chat completions.
const requestTimeout = 300 * time.Second

// Deps carries everything the router needs; constructed once at startup.
type Deps struct {
	Store   *storage.Store
	Limiter *ratelimit.Limiter
}

// New builds the full gateway HTTP handler.
func New(deps Deps) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Timeout(requestTimeout))

	proxyHandler := proxy.NewBackendProxy(deps.Store)
	adminHandler := admin.New(deps.Store)

	r.Route("/admin", func(r chi.Router) {
		r.Use(auth.AdminMiddleware())

		r.Get("/health", adminHandler.HealthCheck)
		r.Get("/health/models", adminHandler.CheckAllModelsHealth)

		r.Get("/teams/{id}", adminHandler.GetTeam)
		r.Get("/teams", adminHandler.ListTeams)
		r.Get("/teams/{teamID}/keys/{key}", adminHandler.GetKey)

		r.Get("/models/{name}", adminHandler.GetModel)
		r.Get("/models", adminHandler.ListModels)

		r.Get("/keys", adminHandler.ListAllKeys)
		r.Get("/usage", adminHandler.GetAllUsage)
		r.Get("/usage/{key}", adminHandler.GetKeyUsage)
	})

	r.Route("/v1", func(r chi.Router) {
		r.Get("/models", proxyHandler.ListAvailableModelsHandler)

		r.Group(func(r chi.Router) {
			r.Use(auth.Middleware(deps.Limiter))
			r.Post("/*", proxyHandler.ProxyHandler(deps.Limiter))
			r.Get("/*", proxyHandler.ProxyHandler(deps.Limiter))
		})
	})

	return r
}
