// Command hail runs Hail, where the people who watch a Beacon
// library ask for movies and shows.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	beaconlog "github.com/beacon-stack/pulse/pkg/log"
	"github.com/beacon-stack/pulse/pkg/log/plugins/file"
	"github.com/beacon-stack/pulse/pkg/log/plugins/loki"
	"github.com/beacon-stack/pulse/pkg/metrics"

	"github.com/beacon-stack/hail/internal/api"
	"github.com/beacon-stack/hail/internal/api/middleware"
	"github.com/beacon-stack/hail/internal/api/ws"
	"github.com/beacon-stack/hail/internal/appmetrics"
	"github.com/beacon-stack/hail/internal/config"
	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/requests"
	"github.com/beacon-stack/hail/internal/core/users"
	"github.com/beacon-stack/hail/internal/db"
	"github.com/beacon-stack/hail/internal/events"
	"github.com/beacon-stack/hail/internal/pulse"
	"github.com/beacon-stack/hail/internal/version"
	"github.com/beacon-stack/hail/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfgFile := flag.String("config", "", "path to config file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("%s %s (built %s, %s)\n", version.AppName, version.Version, version.BuildTime, version.GoVersion())
		return nil
	}

	startTime := time.Now()

	// ── Config ────────────────────────────────────────────────────────────
	cfg, err := config.Load(*cfgFile)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// ── Logger ────────────────────────────────────────────────────────────
	// Shared module from pulse/pkg/log: stdout JSON, a ring buffer behind
	// /api/v1/system/logs, and opt-in sinks (Loki, file) via env vars.
	logger, logSystem := beaconlog.New(beaconlog.Config{
		Service: version.AppName,
		Level:   cfg.Log.Level,
		Format:  cfg.Log.Format,
	})
	// What /metrics serves. The logger is wrapped first, so every line
	// written from here on is counted by level.
	appMetrics := metrics.New(metrics.Options{App: version.AppName, Version: version.Version, BuildTime: version.BuildTime})
	logger = appMetrics.WrapLogger(logger)
	slog.SetDefault(logger)
	defer logSystem.Close(context.Background())
	addLogSinks(logger, logSystem)

	// ── API key ───────────────────────────────────────────────────────────
	generated, err := config.EnsureAPIKey(cfg)
	if err != nil {
		return fmt.Errorf("ensuring API key: %w", err)
	}
	if generated {
		if path, persistErr := config.WriteConfigKey(cfg.ConfigFile, "auth.api_key", cfg.Auth.APIKey.Value()); persistErr != nil {
			// Printed to stderr, not the structured log, so the key
			// does not end up in the log ring buffer or a log sink.
			fmt.Fprintf(os.Stderr, "\n  !! API key generated but could not be saved to disk.\n"+
				"  !! It will change on the next restart.\n"+
				"  !!\n"+
				"  !!   API key: %s\n"+
				"  !!\n"+
				"  !! Mount a writable volume at /config (Docker) or make\n"+
				"  !! ~/.config/%s/ writable.\n\n",
				cfg.Auth.APIKey.Value(), version.AppName)
			logger.Warn("API key generated but could not be saved; it will change on the next restart", "error", persistErr)
		} else {
			cfg.ConfigFile = path
			logger.Info("API key generated and saved to the config file", "path", path)
		}
	}

	// ── Network trust ─────────────────────────────────────────────────────
	// Used for one thing: first setup may only be done from the app's own
	// network. Nobody is let in for being local.
	authNetwork, err := middleware.ParseNetworkTrust(cfg.Server.TrustedProxies, cfg.Server.AllowedHosts)
	if err != nil {
		return fmt.Errorf("invalid server setting (config.yaml or HAIL_SERVER_*): %w", err)
	}

	logger.Info(version.DisplayName+" starting",
		"version", version.Version,
		"build_time", version.BuildTime,
		"go", version.GoVersion(),
		"port", cfg.Server.Port,
		"db_path", cfg.Database.Path,
		"config_file", cfg.ConfigFile,
	)

	// ── Database ──────────────────────────────────────────────────────────
	if err := os.MkdirAll(filepath.Dir(cfg.Database.Path), 0o700); err != nil {
		return fmt.Errorf("creating database directory: %w", err)
	}
	database, err := db.Open(cfg.Database)
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	defer database.Close()
	if err := db.Migrate(database.SQL); err != nil {
		return fmt.Errorf("running migrations: %w", err)
	}
	logger.Info("database ready", "path", cfg.Database.Path)

	// ── Event bus + WebSocket hub ─────────────────────────────────────────
	bus := events.New(logger)
	wsHub := ws.NewHub(logger)
	bus.Subscribe(wsHub.HandleEvent)

	// ── People ────────────────────────────────────────────────────────────
	userSvc := users.New(database.SQL, users.Options{
		Product:    "Beacon " + version.DisplayName,
		ServerName: cfg.Plex.Server,
	}, logger)
	if setup, err := userSvc.Setup(context.Background()); err != nil {
		return fmt.Errorf("loading settings: %w", err)
	} else if setup.Claimed {
		logger.Info("sign-in is open to people with access to the Plex server", "plex_server", setup.ServerName)
	} else {
		logger.Info("not set up yet: the owner of the Plex server must sign in first, from this network")
	}

	// ── Pulse ─────────────────────────────────────────────────────────────
	// Registration runs in the background (it retries for about two
	// minutes when Pulse is down) so the HTTP server below is already
	// answering /health when Pulse probes it.
	pulseMgr := pulse.Start(cfg.Pulse, cfg.Server.Host, cfg.Server.Port, cfg.Auth.APIKey.Value(), logger)
	defer pulseMgr.Close()
	pulseMgr.Instrument(appMetrics.Registerer())

	// ── Catalog ───────────────────────────────────────────────────────────
	// Prism (movies) and Pilot (shows) are found through Pulse each time,
	// so one that starts later or moves is picked up without a restart.
	catalogSvc := catalog.New(func(ctx context.Context, kind catalog.Kind) (catalog.App, error) {
		capability := "content:movies"
		if kind == catalog.Show {
			capability = "content:tv"
		}
		peer, err := pulseMgr.FindMediaManager(ctx, capability)
		if err != nil {
			return catalog.App{}, err
		}
		return catalog.App{URL: peer.URL, APIKey: peer.APIKey}, nil
	}, nil, logger)

	// ── Requests ──────────────────────────────────────────────────────────
	requestSvc := requests.New(database.SQL, catalogSvc, logger)

	// ── Metrics ───────────────────────────────────────────────────────────
	// Before anything below uses the services: this is what makes them
	// count.
	appmetrics.Register(appMetrics, appmetrics.Deps{
		DB:          database.SQL,
		Users:       userSvc,
		Catalog:     catalogSvc,
		Requests:    requestSvc,
		WSClients:   wsHub.Clients,
		PulseStatus: pulseMgr.Status,
	})

	// Once a minute, requests being fetched are checked against Prism
	// and Pilot.
	trackCtx, stopTracking := context.WithCancel(context.Background())
	trackDone := make(chan struct{})
	go func() {
		defer close(trackDone)
		requestSvc.Run(trackCtx, time.Minute)
	}()
	// Stop before the database closes (defers run in reverse).
	defer func() {
		stopTracking()
		<-trackDone
	}()

	// ── HTTP server ───────────────────────────────────────────────────────
	router := api.NewRouter(api.RouterConfig{
		APIKey:      cfg.Auth.APIKey,
		Users:       userSvc,
		Catalog:     catalogSvc,
		Requests:    requestSvc,
		AuthNetwork: authNetwork,
		Logger:      logger,
		StartTime:   startTime,
		DBPath:      cfg.Database.Path,
		ConfigFile:  cfg.ConfigFile,
		WSHub:       wsHub,
		Metrics:     appMetrics,
		PulseStatus: pulseMgr.Status,
		LogSystem:   logSystem,
		DockerLogs:  beaconlog.NewDockerLogsReader(),
		Static:      web.ServeStatic(),
	})

	addr := net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port))
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	// ── Wait for shutdown ─────────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serveErr:
		return fmt.Errorf("HTTP server: %w", err)
	case sig := <-quit:
		logger.Info("shutting down", "signal", sig.String())
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		logger.Error("server shutdown error", "error", err)
	}

	logger.Info(version.DisplayName + " stopped")
	return nil
}

// addLogSinks attaches the optional Loki and file log sinks shared by all
// Beacon apps (BEACON_LOG_* environment variables).
func addLogSinks(logger *slog.Logger, logSystem *beaconlog.System) {
	if url := os.Getenv("BEACON_LOG_LOKI_URL"); url != "" {
		p, err := loki.New(loki.Config{
			Service:   version.AppName,
			URL:       url,
			TenantID:  os.Getenv("BEACON_LOG_LOKI_TENANT"),
			BasicUser: os.Getenv("BEACON_LOG_LOKI_USER"),
			BasicPass: os.Getenv("BEACON_LOG_LOKI_PASS"),
		})
		if err != nil {
			logger.Warn("loki log sink disabled", "error", err)
		} else {
			logSystem.Add(p)
			logger.Info("log sink: loki", "url", url)
		}
	}
	if path := os.Getenv("BEACON_LOG_FILE_PATH"); path != "" {
		p, err := file.New(file.Config{Path: path})
		if err != nil {
			logger.Warn("file log sink disabled", "error", err)
		} else {
			logSystem.Add(p)
			logger.Info("log sink: file", "path", path)
		}
	}
}
