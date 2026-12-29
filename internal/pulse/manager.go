package pulse

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/beacon-stack/pulse/pkg/sdk"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/beacon-stack/hail/internal/config"
)

// Connection states reported by Manager.Status.
const (
	StateDisabled   = "disabled"   // no Pulse URL or API key configured
	StateConnecting = "connecting" // registration in progress (retries for about two minutes)
	StateConnected  = "connected"  // registered and sending heartbeats
	StateFailed     = "failed"     // Pulse was unreachable; running standalone
)

// Status describes the Pulse connection for the system status endpoint.
type Status struct {
	State        string `json:"state" enum:"disabled,connecting,connected,failed" doc:"Connection state"`
	URL          string `json:"url" doc:"Configured Pulse address; empty when not configured"`
	ServiceID    string `json:"service_id,omitempty" doc:"ID Pulse assigned to this Hail instance"`
	AdvertiseURL string `json:"advertise_url,omitempty" doc:"Address Hail told Pulse it can be reached at"`
	Error        string `json:"error,omitempty" doc:"Why registration failed"`
}

// Manager registers with Pulse in the background so a slow or absent
// Pulse never delays Hail's own HTTP server. Registration retries for
// about two minutes; Pulse probes Hail's /health during that time, so
// the server has to be up already.
type Manager struct {
	mu     sync.Mutex
	status Status
	integ  *Integration
	closed bool
	done   chan struct{}
}

// registerFunc is New's signature, replaceable in tests.
type registerFunc func(cfg config.PulseConfig, serverHost string, serverPort int, serviceAPIKey string, logger *slog.Logger) (*Integration, error)

// Start begins registration and returns immediately.
func Start(cfg config.PulseConfig, serverHost string, serverPort int, serviceAPIKey string, logger *slog.Logger) *Manager {
	return start(New, cfg, serverHost, serverPort, serviceAPIKey, logger)
}

func start(register registerFunc, cfg config.PulseConfig, serverHost string, serverPort int, serviceAPIKey string, logger *slog.Logger) *Manager {
	m := &Manager{done: make(chan struct{})}
	m.status = Status{State: StateDisabled, URL: cfg.URL}
	if cfg.URL == "" {
		logger.Info("pulse integration disabled (no URL configured)")
		close(m.done)
		return m
	}
	m.status.State = StateConnecting
	m.status.AdvertiseURL = AdvertiseURL(serverHost, serverPort)

	go func() {
		defer close(m.done)
		integ, err := register(cfg, serverHost, serverPort, serviceAPIKey, logger)

		m.mu.Lock()
		defer m.mu.Unlock()
		switch {
		case err != nil:
			m.status.State = StateFailed
			m.status.Error = err.Error()
			logger.Warn("pulse unavailable, running standalone", "error", err)
		case integ == nil:
			// Configured URL but no usable API key.
			m.status.State = StateDisabled
		case m.closed:
			// Shutdown began while registration was still retrying.
			integ.Close()
		default:
			m.integ = integ
			m.status.State = StateConnected
			m.status.ServiceID = integ.Client.ServiceID()
		}
	}()
	return m
}

// Instrument exposes the connection to Pulse as metrics (beacon_pulse_*)
// from the moment registration succeeds; before that there is no
// connection to describe. Call it once.
func (m *Manager) Instrument(reg prometheus.Registerer) {
	go func() {
		<-m.done
		if integ := m.Integration(); integ != nil && integ.Client != nil {
			integ.Client.Instrument(reg)
		}
	}()
}

// Status returns the current connection state.
func (m *Manager) Status() Status {
	if m == nil {
		return Status{State: StateDisabled}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Integration returns the registered integration, or nil while Hail is
// not connected to Pulse.
func (m *Manager) Integration() *Integration {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.integ
}

// Done is closed once the registration attempt has finished, whatever the
// outcome.
func (m *Manager) Done() <-chan struct{} { return m.done }

// Close stops heartbeats. It does not wait for a registration that is
// still retrying; that attempt closes its own client when it finishes.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	integ := m.integ
	m.integ = nil
	m.mu.Unlock()
	integ.Close()
}

// Peer is another Beacon app, as Pulse describes it.
type Peer struct {
	URL    string
	APIKey string
}

// ErrNoPeer is returned when Pulse is not connected or knows no app with
// the capability asked for.
var ErrNoPeer = errors.New("no such app is registered with Pulse")

// MediaManagerType is the Pulse service type of Prism and Pilot. Other
// apps declare content:movies and content:tv too (they work with that
// content), so the type is what tells a library manager apart.
const MediaManagerType = "media-manager"

// FindMediaManager returns the library manager for a capability:
// "content:movies" finds Prism, "content:tv" finds Pilot.
func (m *Manager) FindMediaManager(ctx context.Context, capability string) (Peer, error) {
	integ := m.Integration()
	if integ == nil || integ.Client == nil {
		return Peer{}, ErrNoPeer
	}
	services, err := integ.Client.DiscoverByType(ctx, MediaManagerType)
	if err != nil {
		return Peer{}, fmt.Errorf("asking Pulse for its apps: %w", err)
	}
	return pickPeer(services, capability)
}

// pickPeer chooses the service with the capability, preferring one that
// Pulse says is online.
func pickPeer(services []sdk.Service, capability string) (Peer, error) {
	var found *sdk.Service
	for i := range services {
		svc := &services[i]
		if svc.APIURL == "" || svc.APIKey == "" || !slices.Contains(svc.Capabilities, capability) {
			continue
		}
		if found == nil || (found.Status != "online" && svc.Status == "online") {
			found = svc
		}
	}
	if found == nil {
		return Peer{}, ErrNoPeer
	}
	return Peer{URL: found.APIURL, APIKey: found.APIKey}, nil
}
