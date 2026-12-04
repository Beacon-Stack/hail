// Package v1 holds the handlers for Requests's /api/v1 HTTP API.
package v1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/beacon-stack/requests/internal/pulse"
	"github.com/beacon-stack/requests/internal/version"
)

// SystemInfo is the static and live state the system endpoints report.
type SystemInfo struct {
	StartTime  time.Time
	DBPath     string
	ConfigFile string
	APIKey     string
	// PulseStatus reports the Pulse connection. Nil means standalone.
	PulseStatus func() pulse.Status
}

type systemStatusBody struct {
	AppName       string       `json:"app_name"`
	Version       string       `json:"version"`
	BuildTime     string       `json:"build_time"`
	GoVersion     string       `json:"go_version"`
	StartTime     string       `json:"start_time" doc:"RFC3339 UTC"`
	UptimeSeconds int64        `json:"uptime_seconds"`
	DBPath        string       `json:"db_path"`
	ConfigFile    string       `json:"config_file" doc:"Loaded config file; empty when running on defaults and environment variables"`
	Pulse         pulse.Status `json:"pulse"`
}

type systemStatusOutput struct {
	Body *systemStatusBody
}

type apiKeyOutput struct {
	Body struct {
		APIKey string `json:"api_key" doc:"Key other services and scripts send as X-Api-Key"`
	}
}

// RegisterSystemRoutes registers the system status and API key endpoints.
func RegisterSystemRoutes(api huma.API, info SystemInfo) {
	huma.Register(api, huma.Operation{
		OperationID: "get-system-status",
		Method:      http.MethodGet,
		Path:        "/api/v1/system/status",
		Summary:     "Get system status",
		Tags:        []string{"System"},
	}, func(_ context.Context, _ *struct{}) (*systemStatusOutput, error) {
		status := pulse.Status{State: pulse.StateDisabled}
		if info.PulseStatus != nil {
			status = info.PulseStatus()
		}
		return &systemStatusOutput{Body: &systemStatusBody{
			AppName:       version.DisplayName,
			Version:       version.Version,
			BuildTime:     version.BuildTime,
			GoVersion:     version.GoVersion(),
			StartTime:     info.StartTime.UTC().Format(time.RFC3339),
			UptimeSeconds: int64(time.Since(info.StartTime).Seconds()),
			DBPath:        info.DBPath,
			ConfigFile:    info.ConfigFile,
			Pulse:         status,
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-api-key",
		Method:      http.MethodGet,
		Path:        "/api/v1/system/apikey",
		Summary:     "Get the API key",
		Tags:        []string{"System"},
	}, func(_ context.Context, _ *struct{}) (*apiKeyOutput, error) {
		out := &apiKeyOutput{}
		out.Body.APIKey = info.APIKey
		return out, nil
	})
}
