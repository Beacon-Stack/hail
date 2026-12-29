package users

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/beacon-stack/hail/internal/core/plexid"
)

// How a sign-in ended, as the metrics name it.
const (
	signInSuccess = "success"
	// signInRefused: a Plex account that may not come in.
	signInRefused = "refused"
	// signInBlocked: someone an admin has blocked.
	signInBlocked = "blocked"
	// signInRateLimited: not started, because there were too many.
	signInRateLimited = "rate_limited"
	signInExpired     = "expired"
	// signInFailed: plex.tv or the database let it down.
	signInFailed = "failed"
)

// signInMetrics counts sign-ins. A nil one does nothing. No label says
// who was signing in.
type signInMetrics struct {
	signIns *prometheus.CounterVec
	plex    *plexid.Metrics
}

// Instrument counts sign-ins, and the calls to plex.tv behind them, as
// metrics. Call it once, before the service is used.
func (s *Service) Instrument(reg prometheus.Registerer) {
	m := &signInMetrics{
		signIns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hail_sign_ins_total",
			Help: "Sign-ins by how they ended: success, refused (no access to the Plex server, or first setup not allowed), blocked (turned off by an admin), rate_limited (too many from one address, or in progress at once), expired (not approved in time), failed (plex.tv or the database). One nobody comes back to is not counted.",
		}, []string{"outcome"}),
		plex: plexid.NewMetrics(reg),
	}
	for _, outcome := range []string{signInSuccess, signInRefused, signInBlocked, signInRateLimited, signInExpired, signInFailed} {
		m.signIns.WithLabelValues(outcome)
	}
	reg.MustRegister(m.signIns)
	s.metrics = m
}

func (m *signInMetrics) ended(outcome string) {
	if m != nil {
		m.signIns.WithLabelValues(outcome).Inc()
	}
}

func (m *signInMetrics) plexTV() *plexid.Metrics {
	if m == nil {
		return nil
	}
	return m.plex
}

func signInOutcome(res Result, err error) string {
	switch {
	case err != nil:
		return signInFailed
	case res.Status == StatusSignedIn:
		return signInSuccess
	case res.blocked:
		return signInBlocked
	}
	return signInRefused
}

// SignInRateLimited records a sign-in the router turned away before it
// reached this service.
func (s *Service) SignInRateLimited() { s.metrics.ended(signInRateLimited) }

// SignInsInProgress is how many sign-ins are waiting for approval at
// plex.tv.
func (s *Service) SignInsInProgress() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, n := s.now(), 0
	for _, f := range s.flows {
		if now.Sub(f.started) <= flowTTL {
			n++
		}
	}
	return n
}
