package requests

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/beacon-stack/hail/internal/core/catalog"
)

// What happens to requests, as the metrics name it.
const (
	eventCreated = "created"
	// eventJoined: someone else asked for the same title.
	eventJoined = "joined"
	// eventWidened: seasons were added to a waiting request.
	eventWidened = "widened"
	// eventApproved: Prism or Pilot took it, at first or on a retry.
	eventApproved = "approved"
	eventDeclined = "declined"
	// eventFailed: approved, and Prism or Pilot did not take it.
	eventFailed = "failed"
	// eventFulfilled: ready to watch.
	eventFulfilled = "fulfilled"
)

// eventMetrics counts what happens to requests. A nil one does nothing.
// No label says who asked or for what title.
type eventMetrics struct {
	events *prometheus.CounterVec
	checks *prometheus.CounterVec
}

// Instrument counts what happens to requests as metrics. Call it once,
// before the service is used.
func (s *Service) Instrument(reg prometheus.Registerer) {
	m := &eventMetrics{
		events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hail_request_events_total",
			Help: "What happened to requests, by kind: created, joined (someone else asked for the same title), widened (seasons added while it waited), approved (taken by Prism or Pilot, on a retry too), declined, failed (approved, but Prism or Pilot did not take it), fulfilled (ready to watch). An admin's own request is created and approved at once.",
		}, []string{"kind", "event"}),
		checks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hail_request_checks_total",
			Help: "Rounds of checking whether requested titles have arrived, once a minute, by outcome (ok, failed). failed means at least one could not be checked.",
		}, []string{"outcome"}),
	}
	for _, kind := range []catalog.Kind{catalog.Movie, catalog.Show} {
		for _, event := range []string{eventCreated, eventJoined, eventWidened, eventApproved, eventDeclined, eventFailed, eventFulfilled} {
			if event == eventWidened && kind == catalog.Movie {
				continue // a movie has no seasons
			}
			m.events.WithLabelValues(string(kind), event)
		}
	}
	m.checks.WithLabelValues("ok")
	m.checks.WithLabelValues("failed")
	reg.MustRegister(m.events, m.checks)
	s.metrics = m
}

func (m *eventMetrics) count(kind catalog.Kind, event string) {
	if m != nil {
		m.events.WithLabelValues(string(kind), event).Inc()
	}
}

func (m *eventMetrics) checked(err error) {
	if m == nil {
		return
	}
	outcome := "ok"
	if err != nil {
		outcome = "failed"
	}
	m.checks.WithLabelValues(outcome).Inc()
}
