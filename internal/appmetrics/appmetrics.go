// Package appmetrics adds Hail's own figures to what /metrics serves: how
// many people use it, what state their requests are in, and whether
// Prism, Pilot and plex.tv answer. The figures every Beacon app has in
// common (requests, log lines, memory) come from pulse/pkg/metrics.
//
// Two rules, held by internal/api/metrics_test.go:
//
//   - Nothing here is about one person or one title: no names, ids,
//     addresses or keys, as a label or a value. Only counts.
//   - A label takes a fixed handful of values (a kind, a role, a status,
//     an outcome), so the number of series does not grow with use.
package appmetrics

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/beacon-stack/pulse/pkg/metrics"

	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/requests"
	"github.com/beacon-stack/hail/internal/core/users"
	"github.com/beacon-stack/hail/internal/pulse"
)

// Deps is where the figures are read from. Anything nil is left out.
type Deps struct {
	DB *sql.DB
	// Users, Catalog and Requests also count things as they happen.
	Users    *users.Service
	Catalog  *catalog.Service
	Requests *requests.Service
	// WSClients is how many browsers hold a live-update connection.
	WSClients func() int
	// PulseStatus is the state of the registration with Pulse.
	PulseStatus func() pulse.Status
}

// Register adds Hail's figures to m, and has the services count what they
// do from here on. Call it once, before the services are used.
func Register(m *metrics.Registry, d Deps) {
	if d.DB != nil {
		m.DB(d.DB, "main")
		m.Snapshot("people", func(ctx context.Context, s *metrics.Set) error { return people(ctx, d.DB, s) })
		m.Snapshot("requests", func(ctx context.Context, s *metrics.Set) error { return requested(ctx, d.DB, s) })
	}
	if d.Users != nil {
		d.Users.Instrument(m.Registerer())
		m.Gauge("hail_sign_ins_in_progress", "Sign-ins waiting for approval at plex.tv. New ones are turned away at 500.", func() float64 { return float64(d.Users.SignInsInProgress()) })
		m.Snapshot("setup", func(ctx context.Context, s *metrics.Set) error {
			setup, err := d.Users.Setup(ctx)
			if err != nil {
				return err
			}
			s.Gauge("hail_set_up", "1 once a Plex server's owner has claimed the app, 0 while nobody has.", flag(setup.Claimed))
			return nil
		})
	}
	if d.Catalog != nil {
		d.Catalog.Instrument(m.Registerer())
		m.Snapshot("library", func(_ context.Context, s *metrics.Set) error {
			library(d.Catalog, s)
			return nil
		})
	}
	if d.Requests != nil {
		d.Requests.Instrument(m.Registerer())
	}
	if d.WSClients != nil {
		m.Gauge("hail_websocket_clients", "Browsers holding a live-update connection.", func() float64 { return float64(d.WSClients()) })
	}
	if d.PulseStatus != nil {
		m.Snapshot("pulse", func(_ context.Context, s *metrics.Set) error {
			// The status also holds addresses and an error text; only
			// the state goes out.
			now := d.PulseStatus().State
			for _, state := range []string{pulse.StateDisabled, pulse.StateConnecting, pulse.StateConnected, pulse.StateFailed} {
				s.Gauge("hail_pulse_registration", "1 for the state registration with Pulse is in, 0 for the others: disabled (not configured), connecting, connected, failed. Without Pulse, Prism and Pilot cannot be found.", flag(state == now), "state", state)
			}
			return nil
		})
	}
}

func flag(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

// people counts who has signed in and the sessions that still work. Every
// combination is sent, so one that empties reads as 0.
func people(ctx context.Context, db *sql.DB, s *metrics.Set) error {
	rows, err := db.QueryContext(ctx, `SELECT role, blocked, COUNT(*) FROM users GROUP BY role, blocked`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type key struct {
		role    string
		blocked bool
	}
	counts := map[key]int{}
	for rows.Next() {
		var k key
		var n int
		if err := rows.Scan(&k.role, &k.blocked, &n); err != nil {
			return err
		}
		counts[k] = n
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, role := range []string{users.RoleAdmin, users.RoleRequester} {
		for _, blocked := range []bool{false, true} {
			s.Gauge("hail_people", "People who have signed in, by role and whether an admin has blocked them.", float64(counts[key{role, blocked}]), "role", role, "blocked", strconv.FormatBool(blocked))
		}
	}

	var sessions int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.expires_at > ? AND u.blocked = FALSE`,
		time.Now().UTC().Format(time.RFC3339)).Scan(&sessions); err != nil {
		return err
	}
	s.Gauge("hail_sessions_active", "Browser sessions that are still signed in. One person can have several.", float64(sessions))
	return nil
}

// requested counts what people have asked for and how long the oldest
// undecided request has waited.
func requested(ctx context.Context, db *sql.DB, s *metrics.Set) error {
	rows, err := db.QueryContext(ctx, `SELECT kind, status, COUNT(*) FROM requests GROUP BY kind, status`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type key struct{ kind, status string }
	counts := map[key]int{}
	for rows.Next() {
		var k key
		var n int
		if err := rows.Scan(&k.kind, &k.status, &n); err != nil {
			return err
		}
		counts[k] = n
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, kind := range []catalog.Kind{catalog.Movie, catalog.Show} {
		for _, status := range []string{requests.StatusPending, requests.StatusProcessing, requests.StatusAvailable, requests.StatusDeclined, requests.StatusFailed} {
			s.Gauge("hail_requests", "Requests, by kind and status: pending (waiting for an admin), processing (handed to Prism or Pilot), available (ready to watch), declined, failed (can be retried).", float64(counts[key{string(kind), status}]), "kind", string(kind), "status", status)
		}
	}

	var waiting, followers int
	var oldest sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), MIN(created_at) FROM requests WHERE status = 'pending'`).Scan(&waiting, &oldest); err != nil {
		return err
	}
	age := 0.0
	if oldest.Valid {
		at, err := time.Parse(time.RFC3339, oldest.String)
		if err != nil {
			return err
		}
		age = max(0, time.Since(at).Seconds())
	}
	s.Gauge("hail_requests_waiting", "Requests waiting for an admin's decision.", float64(waiting))
	s.Gauge("hail_requests_waiting_oldest_age_seconds", "How long the oldest request waiting for a decision has waited, 0 when none is.", age)

	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_followers`).Scan(&followers); err != nil {
		return err
	}
	s.Gauge("hail_request_followers", "Times someone has joined a request another person made, counted over the requests kept.", float64(followers))
	return nil
}

// library describes what is remembered of Prism's and Pilot's libraries.
func library(svc *catalog.Service, s *metrics.Set) {
	for _, state := range svc.Library() {
		kind := string(state.Kind)
		s.Gauge("hail_library_snapshot_age_seconds", "How long ago the list of what Prism (movie) or Pilot (show) holds was read. It is read again when someone needs it and it is over a minute old, so it grows while nobody does. Absent when none is remembered.", state.Age.Seconds(), "kind", kind)
		for _, a := range []catalog.Availability{catalog.Added, catalog.Partial, catalog.Available} {
			if a == catalog.Partial && state.Kind == catalog.Movie {
				continue // a movie is there or not
			}
			s.Gauge("hail_library_titles", "Titles in that list, by how much of each is there: added (nothing to watch yet), partial (some episodes), available.", float64(state.Titles[a]), "kind", kind, "availability", string(a))
		}
	}
}
