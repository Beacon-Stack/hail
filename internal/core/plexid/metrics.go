package plexid

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// The calls this package makes, as the metrics name them.
const (
	callCreatePin = "create_pin"
	callCheckPin  = "check_pin"
	callAccount   = "account"
	callServers   = "servers"
)

// How a call to plex.tv ended, as the metrics name it.
const (
	outcomeOK           = "ok"
	outcomeUnauthorized = "unauthorized"
	outcomeNotFound     = "not_found"
	outcomeError        = "error"
	outcomeUnreachable  = "unreachable"
	outcomeCanceled     = "canceled"
)

// Metrics counts calls to plex.tv. A nil one does nothing.
type Metrics struct {
	calls *prometheus.CounterVec
	took  *prometheus.HistogramVec
}

// NewMetrics registers the metrics of calls to plex.tv. Call it once per
// registry and give the result to every client.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hail_plex_calls_total",
			Help: "Calls to plex.tv, by what was asked (create_pin, check_pin, account, servers) and outcome: ok, unauthorized, not_found (for check_pin, the sign-in expired), error (another bad answer), unreachable (or too slow), canceled (the browser went away).",
		}, []string{"call", "outcome"}),
		took: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "hail_plex_call_duration_seconds",
			Help:    "How long calls to plex.tv took, whatever the outcome.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20},
		}, []string{"call"}),
	}
	for _, call := range []string{callCreatePin, callCheckPin, callAccount, callServers} {
		for _, outcome := range []string{outcomeOK, outcomeUnauthorized, outcomeNotFound, outcomeError, outcomeUnreachable, outcomeCanceled} {
			m.calls.WithLabelValues(call, outcome)
		}
		m.took.WithLabelValues(call)
	}
	reg.MustRegister(m.calls, m.took)
	return m
}

// WithMetrics makes the client count its calls in m, and returns it.
func (c *Client) WithMetrics(m *Metrics) *Client {
	c.metrics = m
	return c
}

func (m *Metrics) called(name string, took time.Duration, err error) {
	if m == nil {
		return
	}
	m.calls.WithLabelValues(name, outcomeOf(err)).Inc()
	m.took.WithLabelValues(name).Observe(took.Seconds())
}

func outcomeOf(err error) string {
	var urlErr *url.Error
	switch {
	case err == nil:
		return outcomeOK
	case errors.Is(err, ErrUnauthorized):
		return outcomeUnauthorized
	case errors.Is(err, ErrPinGone):
		return outcomeNotFound
	case errors.Is(err, context.Canceled):
		return outcomeCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &urlErr):
		return outcomeUnreachable
	}
	return outcomeError
}
