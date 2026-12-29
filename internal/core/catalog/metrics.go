package catalog

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// How a call to Prism or Pilot ended, as the metrics name it.
const (
	callOK = "ok"
	// callNotFound: the app answered that it has no such thing, which for
	// a title nobody knows is an ordinary answer.
	callNotFound = "not_found"
	// callRefused: any other 4xx answer.
	callRefused = "refused"
	// callError: a 5xx, a redirect gone wrong, or an answer that could
	// not be read.
	callError       = "error"
	callTimedOut    = "timeout"
	callUnreachable = "unreachable"
	// callNotLocated: Pulse did not say where the app is, so nothing was
	// sent.
	callNotLocated = "not_located"
	// callCanceled: whoever asked went away first. It says nothing about
	// the app.
	callCanceled = "canceled"
)

// target is the app a kind is asked of, as the metrics name it.
func target(kind Kind) string {
	if kind == Show {
		return "pilot"
	}
	return "prism"
}

// callMetrics counts calls to Prism and Pilot. A nil one does nothing.
// Labels are the two app names and the outcomes above, never a path, a
// query or an address.
type callMetrics struct {
	calls     *prometheus.CounterVec
	took      *prometheus.HistogramVec
	located   *prometheus.GaugeVec
	reachable *prometheus.GaugeVec
	last      *prometheus.GaugeVec
}

// Instrument counts and times every call to Prism and Pilot as metrics.
// Call it once, before the service is used.
func (s *Service) Instrument(reg prometheus.Registerer) {
	labels := []string{"target"}
	m := &callMetrics{
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "hail_catalog_calls_total",
			Help: "Calls to Prism and Pilot by outcome: ok, not_found (no such title), refused (another 4xx), error (5xx or an unreadable answer), timeout, unreachable, not_located (Pulse did not say where the app is), canceled (whoever asked went away).",
		}, []string{"target", "outcome"}),
		took: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "hail_catalog_call_duration_seconds",
			Help: "How long calls to Prism and Pilot took, whatever the outcome. A search for a newly approved movie asks every indexer and can take minutes.",
			// Ordinary calls stop at 20 seconds, a search at 180.
			Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 60, 180},
		}, labels),
		located: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "hail_catalog_located",
			Help: "1 when Pulse said where the app is at the last attempt to call it, 0 when it did not. Absent until the first attempt.",
		}, labels),
		reachable: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "hail_catalog_reachable",
			Help: "1 when the app answered the last attempt to call it, whatever the answer; 0 when it was not located, not reached or too slow. Absent until the first attempt.",
		}, labels),
		last: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "hail_catalog_last_attempt_timestamp_seconds",
			Help: "When the app was last called, in Unix time: how old hail_catalog_located and hail_catalog_reachable are. Absent until the first attempt.",
		}, labels),
	}
	// Every outcome is present from the start, so "never failed" reads as
	// 0 rather than as a missing series.
	for _, kind := range []Kind{Movie, Show} {
		for _, outcome := range []string{callOK, callNotFound, callRefused, callError, callTimedOut, callUnreachable, callNotLocated, callCanceled} {
			m.calls.WithLabelValues(target(kind), outcome)
		}
		m.took.WithLabelValues(target(kind))
	}
	reg.MustRegister(m.calls, m.took, m.located, m.reachable, m.last)
	s.metrics = m
}

// notLocated records that Pulse did not say where the app is.
func (m *callMetrics) notLocated(kind Kind, err error) {
	if m == nil {
		return
	}
	app := target(kind)
	if errors.Is(err, context.Canceled) {
		m.calls.WithLabelValues(app, callCanceled).Inc()
		return
	}
	m.calls.WithLabelValues(app, callNotLocated).Inc()
	m.located.WithLabelValues(app).Set(0)
	m.reachable.WithLabelValues(app).Set(0)
	m.last.WithLabelValues(app).SetToCurrentTime()
}

// called records how a call to a located app went.
func (m *callMetrics) called(kind Kind, took time.Duration, err error) {
	if m == nil {
		return
	}
	app, outcome := target(kind), callOutcome(err)
	m.calls.WithLabelValues(app, outcome).Inc()
	m.took.WithLabelValues(app).Observe(took.Seconds())
	m.located.WithLabelValues(app).Set(1)
	if outcome == callCanceled {
		return
	}
	answered := 1.0
	if outcome == callUnreachable || outcome == callTimedOut {
		answered = 0
	}
	m.reachable.WithLabelValues(app).Set(answered)
	m.last.WithLabelValues(app).SetToCurrentTime()
}

func callOutcome(err error) string {
	var (
		appErr *AppError
		netErr net.Error
		urlErr *url.Error
	)
	switch {
	case err == nil:
		return callOK
	case errors.Is(err, ErrNotFound):
		return callNotFound
	case errors.As(err, &appErr):
		if appErr.Status >= http.StatusBadRequest && appErr.Status < http.StatusInternalServerError {
			return callRefused
		}
		return callError
	case errors.Is(err, context.Canceled):
		return callCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return callTimedOut
	case errors.As(err, &urlErr):
		return callUnreachable
	}
	return callError
}

// LibraryState is what is remembered of one app's library.
type LibraryState struct {
	Kind Kind
	// Age is how long ago it was read.
	Age time.Duration
	// Titles counts what it holds, by how much of each is there.
	Titles map[Availability]int
}

// Library returns what is remembered of each library, without calling
// anyone. A kind that has not been read, or was forgotten after a change,
// is left out.
func (s *Service) Library() []LibraryState {
	s.mu.Lock()
	snaps := make(map[Kind]*librarySnapshot, len(s.library))
	for kind, snap := range s.library {
		snaps[kind] = snap
	}
	s.mu.Unlock()

	var out []LibraryState
	for _, kind := range []Kind{Movie, Show} {
		snap := snaps[kind]
		if snap == nil {
			continue
		}
		// A snapshot is never changed once stored, so it is read here
		// without the lock.
		state := LibraryState{Kind: kind, Age: s.now().Sub(snap.at), Titles: map[Availability]int{}}
		for _, o := range snap.titles {
			state.Titles[o.availability]++
		}
		out = append(out, state)
	}
	return out
}
