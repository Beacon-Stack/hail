// Package api builds Hail's HTTP router.
package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	beaconlog "github.com/beacon-stack/pulse/pkg/log"
	"github.com/beacon-stack/pulse/pkg/metrics"

	"github.com/beacon-stack/hail/internal/api/middleware"
	v1 "github.com/beacon-stack/hail/internal/api/v1"
	"github.com/beacon-stack/hail/internal/api/ws"
	"github.com/beacon-stack/hail/internal/config"
	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/requests"
	"github.com/beacon-stack/hail/internal/core/users"
	"github.com/beacon-stack/hail/internal/pulse"
	"github.com/beacon-stack/hail/internal/version"
)

// RouterConfig holds everything the router needs.
type RouterConfig struct {
	// APIKey is the admin key scripts and other services send.
	APIKey config.Secret
	// Users signs people in and knows their sessions.
	Users *users.Service
	// Catalog looks titles up through Prism and Pilot.
	Catalog *catalog.Service
	// Requests is what people have asked for.
	Requests    *requests.Service
	AuthNetwork middleware.NetworkTrust
	Logger      *slog.Logger
	StartTime   time.Time
	DBPath      string
	ConfigFile  string
	WSHub       *ws.Hub
	// PulseStatus reports the Pulse connection for /system/status. Nil
	// when running standalone.
	PulseStatus func() pulse.Status
	// LogSystem + DockerLogs come from pulse/pkg/log. When LogSystem is
	// non-nil, /api/v1/system/{logs,log-level} are registered.
	LogSystem  *beaconlog.System
	DockerLogs *beaconlog.DockerLogsReader
	// Metrics is what GET /metrics serves. Nil leaves the route out.
	Metrics *metrics.Registry
	// Static serves the embedded web UI for every path no API route
	// matches. Nil serves no UI (tests).
	Static http.Handler
}

// NewRouter builds and returns the application HTTP handler.
//
// Three rules, held by router_auth_test.go:
//
//   - Every /api route except the four auth routes below is registered on
//     `protected` (or on the huma API mounted on it), never on `r`, so
//     nothing answers without a session or the API key. /metrics too.
//   - There is no "local network needs no login" rule here.
//   - A huma operation is for admins only unless it says otherwise with
//     v1.ForEveryone. A new endpoint is closed to requesters until someone
//     decides it should not be.
func NewRouter(cfg RouterConfig) http.Handler {
	r := chi.NewRouter()

	// Global middleware, applied to every request including /health.
	r.Use(chimiddleware.RequestID)
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.MaxRequestBodySize(1 << 20)) // 1 MiB
	r.Use(beaconlog.RequestLogger(cfg.Logger, beaconlog.RequestOptions{}))
	// Outside Recovery, so the 500 a panic becomes is counted.
	r.Use(cfg.Metrics.Middleware)
	r.Use(middleware.Recovery(cfg.Logger))

	// Unauthenticated health check for container probes and Pulse.
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	// Signing in and out, and "who am I": the only /api routes open to
	// someone who has not signed in.
	auth := middleware.NewAuth(cfg.APIKey.Value(), cfg.Users, cfg.AuthNetwork, cfg.Logger)
	r.Get("/api/v1/auth/me", auth.MeHandler())
	r.Post("/api/v1/auth/plex/start", auth.StartHandler())
	r.Post("/api/v1/auth/plex/check", auth.CheckHandler())
	r.Post("/api/v1/auth/logout", auth.LogoutHandler())

	// Everything on `protected` (including the huma API and its docs)
	// needs a session cookie or the X-Api-Key header. Auth is attached
	// per route rather than by path prefix so nothing can route around it.
	protected := r.With(auth.Require)

	// WebSocket endpoint: registered directly on chi so the upgrade
	// bypasses the huma JSON stack. The hub does no auth of its own, and
	// sends every listener every event, so it is for admins until events
	// are sorted by who may see them.
	if cfg.WSHub != nil {
		protected.With(middleware.RequireAdmin).Get("/api/v1/ws", cfg.WSHub.ServeHTTP)
	}

	// Metrics for Prometheus: an admin's session or the API key, on every
	// network. The other Beacon apps let a local scraper in without a key;
	// this one has no local-network rule, and how many people use it and
	// what they ask for is not a requester's business.
	if cfg.Metrics != nil {
		protected.With(middleware.RequireAdmin).Method(http.MethodGet, "/metrics", cfg.Metrics.Handler())
	}

	humaConfig := huma.DefaultConfig(version.DisplayName+" API", version.Version)
	humaConfig.DocsPath = "/api/docs"
	humaConfig.OpenAPIPath = "/api/openapi"
	humaConfig.SchemasPath = "/api/schemas"
	humaConfig.Info.Description = version.DisplayName + " API: asking for movies and shows. " +
		"People sign in with their Plex account in the browser; scripts send X-Api-Key, which acts as an admin."

	humaAPI := humachi.New(protected, humaConfig)
	humaAPI.UseMiddleware(v1.AdminUnlessForEveryone(humaAPI))

	// Register the X-Api-Key security scheme for the docs UI.
	oapi := humaAPI.OpenAPI()
	if oapi.Components == nil {
		oapi.Components = &huma.Components{}
	}
	if oapi.Components.SecuritySchemes == nil {
		oapi.Components.SecuritySchemes = map[string]*huma.SecurityScheme{}
	}
	oapi.Components.SecuritySchemes["ApiKeyAuth"] = &huma.SecurityScheme{
		Type: "apiKey",
		In:   "header",
		Name: "X-Api-Key",
	}
	oapi.Security = []map[string][]string{{"ApiKeyAuth": {}}}

	v1.RegisterUserRoutes(humaAPI, cfg.Users)
	v1.RegisterCatalogRoutes(humaAPI, cfg.Catalog, cfg.Requests)
	v1.RegisterRequestRoutes(humaAPI, cfg.Requests)
	v1.RegisterSystemRoutes(humaAPI, v1.SystemInfo{
		StartTime:   cfg.StartTime,
		DBPath:      cfg.DBPath,
		ConfigFile:  cfg.ConfigFile,
		APIKey:      cfg.APIKey.Value(),
		PulseStatus: cfg.PulseStatus,
	})

	if cfg.LogSystem != nil {
		beaconlog.RegisterRoutesWithDocker(humaAPI, cfg.LogSystem, cfg.DockerLogs)
	}

	// Unknown /api paths are a JSON 404, not the SPA's index.html, so a
	// mistyped endpoint fails loudly for API clients. Registered on
	// `protected` so a client without credentials gets 401 for every /api
	// path and cannot probe which routes exist.
	protected.HandleFunc("/api/*", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"title":"Not Found"}`))
	})

	// The embedded React SPA: must come after all API routes.
	if cfg.Static != nil {
		r.Handle("/*", cfg.Static)
	}

	return r
}
