package api

// What /metrics says, who may read it, and what must never be in it.
// router_auth_test.go lists /metrics in adminEndpoints, so the guards
// there cover it as well.

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/beacon-stack/hail/internal/api/middleware"
	"github.com/beacon-stack/hail/internal/core/catalogtest"
	"github.com/beacon-stack/hail/internal/core/plexidtest"
)

const boToken = "plex-token-bo"

// scrape reads /metrics as a script with the API key. Figures counted
// from the database are kept for ten seconds, so set the scene first.
func (e *testEnv) scrape() string {
	e.t.Helper()
	code, body := e.browser().do("GET", "/metrics", "", "X-Api-Key", testAPIKey)
	if code != http.StatusOK || !strings.Contains(body, "hail_people{") {
		e.t.Fatalf("/metrics = %d %.200s", code, body)
	}
	return body
}

// has checks that the scrape holds exactly these lines.
func has(t *testing.T, body string, lines ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		have[line] = true
	}
	for _, want := range lines {
		if have[want] {
			continue
		}
		name, _, _ := strings.Cut(want, "{")
		var near []string
		for line := range have {
			if strings.HasPrefix(line, name) {
				near = append(near, "  "+line)
			}
		}
		t.Errorf("the scrape has no line\n  %s\nlines about it:\n%s", want, strings.Join(near, "\n"))
	}
}

// value is the number behind a series; it fails when there is none.
func value(t *testing.T, body, series string) float64 {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if text, ok := strings.CutPrefix(line, series+" "); ok {
			v, err := strconv.ParseFloat(text, 64)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatalf("the scrape has no %s", series)
	return 0
}

// must makes a request that has to succeed and returns the answer.
func (b *browser) must(method, path, body string) string {
	b.e.t.Helper()
	code, answer := b.do(method, path, body)
	if code != http.StatusOK {
		b.e.t.Fatalf("%s %s = %d %s", method, path, code, answer)
	}
	return answer
}

// use has four people use the app: every way a sign-in can end, and
// requests in several states.
func (e *testEnv) use() (olive, sam *browser) {
	e.t.Helper()
	olive, sam = e.people()
	e.plex.Add(boToken, plexidtest.Person{ID: 4, Name: "Bo", SharedWith: []string{"home"}})
	bo := e.browser()
	bo.signIn(boToken)
	e.browser().signIn(rexToken)

	// Heat: Sam asks, Bo joins (twice, which counts once), Prism refuses,
	// a retry works, the file arrives.
	id := between(sam.must("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":949,"note":"a secret note"}`), `"id":"`, `","kind"`)
	bo.must("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":949}`)
	bo.must("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":949}`)
	e.prism.FailAdd("root folder /data/movies is not writable")
	olive.must("POST", "/api/v1/requests/"+id+"/approve", "")
	e.prism.FailAdd("")
	olive.must("POST", "/api/v1/requests/"+id+"/retry", "")
	e.requests.Wait()
	// Alien: the admin's own.
	olive.must("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":348}`)
	e.requests.Wait()
	e.prism.Download(949)
	if err := e.requests.Track(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	// Severance: Sam asks for a season, Bo adds one, Olive says no; Sam
	// asks again and has waited two hours.
	id = between(sam.must("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396,"seasons":[2]}`), `"id":"`, `","kind"`)
	bo.must("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396,"seasons":[1]}`)
	olive.must("POST", "/api/v1/requests/"+id+"/decline", `{"reason":"a private reason"}`)
	sam.must("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396,"seasons":[1]}`)
	if _, err := e.db.Exec(`UPDATE requests SET created_at = ? WHERE status = 'pending'`, time.Now().UTC().Add(-2*time.Hour).Format(time.RFC3339)); err != nil {
		e.t.Fatal(err)
	}

	// Bo is blocked and tries again.
	boID := between(olive.must("GET", "/api/v1/people", ""), `{"id":"`, `","name":"Bo"`)
	olive.must("PATCH", "/api/v1/people/"+boID, `{"blocked":true}`)
	bo.signIn(boToken)
	return olive, sam
}

func TestMetrics_HailFigures(t *testing.T) {
	e := newTestEnv(t)
	olive, _ := e.use()

	// plex.tv fails once a sign-in is approved.
	b := e.browser()
	b.must("POST", "/api/v1/auth/plex/start", "")
	e.plex.ApproveLatest(samToken)
	e.plex.SetFail("/api/v2/user")
	if code, _ := b.do("POST", "/api/v1/auth/plex/check", ""); code != http.StatusBadGateway {
		t.Fatalf("a sign-in with plex.tv failing = %d", code)
	}
	e.plex.SetFail("")
	// plex.tv forgets another before it is approved.
	b = e.browser()
	b.must("POST", "/api/v1/auth/plex/start", "")
	e.plex.Expire(e.plex.LatestPin())
	b.must("POST", "/api/v1/auth/plex/check", "")
	// Then someone keeps starting them until they are told to wait.
	started := 0
	for {
		code, _ := e.browser().do("POST", "/api/v1/auth/plex/start", "")
		if code == http.StatusTooManyRequests {
			break
		}
		if started++; started > 50 {
			t.Fatal("starting sign-ins was never limited")
		}
	}

	conn, resp, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/api/v1/ws", &websocket.DialOptions{HTTPClient: olive.client})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()

	body := e.scrape()
	has(t, body,
		`hail_set_up{app="hail"} 1`,
		`hail_people{app="hail",blocked="false",role="admin"} 1`,
		`hail_people{app="hail",blocked="true",role="admin"} 0`,
		`hail_people{app="hail",blocked="false",role="requester"} 1`,
		`hail_people{app="hail",blocked="true",role="requester"} 1`,
		`hail_sessions_active{app="hail"} 2`,

		`hail_sign_ins_total{app="hail",outcome="success"} 3`,
		`hail_sign_ins_total{app="hail",outcome="refused"} 1`,
		`hail_sign_ins_total{app="hail",outcome="blocked"} 1`,
		`hail_sign_ins_total{app="hail",outcome="expired"} 1`,
		`hail_sign_ins_total{app="hail",outcome="failed"} 1`,
		`hail_sign_ins_total{app="hail",outcome="rate_limited"} 1`,
		`hail_sign_ins_in_progress{app="hail"} `+strconv.Itoa(started),
		`hail_plex_calls_total{app="hail",call="account",outcome="ok"} 5`,
		`hail_plex_calls_total{app="hail",call="account",outcome="error"} 1`,
		`hail_plex_calls_total{app="hail",call="check_pin",outcome="not_found"} 1`,
		`hail_plex_calls_total{app="hail",call="servers",outcome="unreachable"} 0`,
		`hail_plex_call_duration_seconds_count{app="hail",call="account"} 6`,

		`hail_requests{app="hail",kind="movie",status="available"} 1`,
		`hail_requests{app="hail",kind="movie",status="processing"} 1`,
		`hail_requests{app="hail",kind="movie",status="failed"} 0`,
		`hail_requests{app="hail",kind="show",status="declined"} 1`,
		`hail_requests{app="hail",kind="show",status="pending"} 1`,
		`hail_requests_waiting{app="hail"} 1`,
		`hail_request_followers{app="hail"} 2`,
		`hail_request_events_total{app="hail",event="created",kind="movie"} 2`,
		`hail_request_events_total{app="hail",event="joined",kind="movie"} 1`,
		`hail_request_events_total{app="hail",event="failed",kind="movie"} 1`,
		`hail_request_events_total{app="hail",event="approved",kind="movie"} 2`,
		`hail_request_events_total{app="hail",event="fulfilled",kind="movie"} 1`,
		`hail_request_events_total{app="hail",event="declined",kind="movie"} 0`,
		`hail_request_events_total{app="hail",event="created",kind="show"} 2`,
		`hail_request_events_total{app="hail",event="widened",kind="show"} 1`,
		`hail_request_events_total{app="hail",event="joined",kind="show"} 1`,
		`hail_request_events_total{app="hail",event="declined",kind="show"} 1`,

		// Prism's one bad answer was to the first try at adding Heat.
		`hail_catalog_calls_total{app="hail",outcome="error",target="prism"} 1`,
		`hail_catalog_calls_total{app="hail",outcome="not_located",target="pilot"} 0`,
		`hail_catalog_located{app="hail",target="prism"} 1`,
		`hail_catalog_reachable{app="hail",target="prism"} 1`,
		`hail_catalog_reachable{app="hail",target="pilot"} 1`,
		`hail_library_titles{app="hail",availability="available",kind="movie"} 2`,
		`hail_library_titles{app="hail",availability="added",kind="movie"} 1`,
		`hail_library_titles{app="hail",availability="partial",kind="show"} 0`,

		`hail_websocket_clients{app="hail"} 1`,
		`hail_pulse_registration{app="hail",state="connected"} 1`,
		`hail_pulse_registration{app="hail",state="failed"} 0`,
		`beacon_build_info{app="hail",build_time="now",go_version="`+goVersion(body)+`",version="test"} 1`,
		`beacon_http_requests_total{app="hail",method="POST",route="/api/v1/requests/{id}/approve",status="200"} 1`,
		`beacon_db_open_connections{app="hail",db_name="main"} `+strconv.FormatFloat(value(t, body, `beacon_db_open_connections{app="hail",db_name="main"}`), 'f', -1, 64),
	)
	for _, collector := range []string{"people", "requests", "setup", "library", "pulse"} {
		has(t, body, `beacon_metrics_collect_success{app="hail",collector="`+collector+`"} 1`)
	}
	if age := value(t, body, `hail_requests_waiting_oldest_age_seconds{app="hail"}`); age < 7200 || age > 7320 {
		t.Errorf("the oldest request has waited %v seconds; want about 7200", age)
	}
	for _, kind := range []string{"movie", "show"} {
		if age := value(t, body, `hail_library_snapshot_age_seconds{app="hail",kind="`+kind+`"}`); age < 0 || age > 60 {
			t.Errorf("the %s library was read %v seconds ago", kind, age)
		}
	}
	if at := value(t, body, `hail_catalog_last_attempt_timestamp_seconds{app="hail",target="prism"}`); time.Since(time.Unix(int64(at), 0)) > time.Minute {
		t.Errorf("Prism was last called at %v", at)
	}
}

func goVersion(body string) string { return between(body, `go_version="`, `",version="test"`) }

// A fresh install says so, and does not claim to know what it has not
// tried.
func TestMetrics_BeforeAnyoneSignsIn(t *testing.T) {
	body := newTestEnv(t).scrape()
	has(t, body,
		`hail_set_up{app="hail"} 0`,
		`hail_people{app="hail",blocked="false",role="admin"} 0`,
		`hail_sessions_active{app="hail"} 0`,
		`hail_requests_waiting{app="hail"} 0`,
		`hail_requests_waiting_oldest_age_seconds{app="hail"} 0`,
		`hail_sign_ins_total{app="hail",outcome="success"} 0`,
	)
	for _, unknown := range []string{"hail_catalog_reachable{", "hail_catalog_located{", "hail_library_snapshot_age_seconds{"} {
		if strings.Contains(body, unknown) {
			t.Errorf("%s is shown before anything was asked of Prism or Pilot", unknown)
		}
	}
}

// Expired sessions and those of blocked people do not count as active.
func TestMetrics_OnlyLiveSessionsAreActive(t *testing.T) {
	e := newTestEnv(t)
	e.people()
	e.browser().signIn(samToken)
	if _, err := e.db.Exec(`UPDATE sessions SET expires_at = '2020-01-01T00:00:00Z' WHERE user_id = (SELECT id FROM users WHERE name = 'Olive')`); err != nil {
		t.Fatal(err)
	}
	has(t, e.scrape(), `hail_sessions_active{app="hail"} 2`)
}

// The rounds of checking on requests are counted, good and bad.
func TestMetrics_RequestChecks(t *testing.T) {
	e := newTestEnv(t)
	olive, _ := e.people()
	olive.must("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":348}`)
	e.requests.Wait()

	check := func(outcome string) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); e.requests.Run(ctx, time.Millisecond) }()
		defer func() { cancel(); <-done }()
		series := `hail_request_checks_total{app="hail",outcome="` + outcome + `"}`
		for deadline := time.Now().Add(5 * time.Second); value(t, e.scrape(), series) == 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no check ended as %s", outcome)
			}
		}
	}
	check("ok")
	has(t, e.scrape(), `hail_request_checks_total{app="hail",outcome="failed"} 0`)
	// A show whose episodes Pilot cannot give is not remembered between
	// rounds, so an outage shows at once.
	olive.must("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396,"seasons":[1]}`)
	e.pilot.SetDown(true)
	check("failed")
}

// Only an admin reads the metrics: a session of theirs or the API key in
// its header. The test server is reached over 127.0.0.1, where the other
// Beacon apps would ask for nothing.
func TestMetrics_AreTheAdminsOnly(t *testing.T) {
	e := newTestEnv(t)
	olive, sam := e.people()

	for name, tc := range map[string]struct {
		who  *browser
		path string
		hdr  []string
		want int
	}{
		"an admin":                     {olive, "/metrics", nil, http.StatusOK},
		"the API key":                  {e.browser(), "/metrics", []string{"X-Api-Key", testAPIKey}, http.StatusOK},
		"a requester":                  {sam, "/metrics", nil, http.StatusForbidden},
		"a requester with a wrong key": {sam, "/metrics", []string{"X-Api-Key", "wrong"}, http.StatusUnauthorized},
		"nobody, on this machine":      {e.browser(), "/metrics", nil, http.StatusUnauthorized},
		"nobody, from outside":         {e.browser(), "/metrics", []string{"X-Forwarded-For", "203.0.113.9"}, http.StatusUnauthorized},
		"a made-up session":            {e.browser(), "/metrics", []string{"Cookie", middleware.SessionCookieName + "=made-up"}, http.StatusUnauthorized},
		"the key in the address":       {e.browser(), "/metrics?apikey=" + testAPIKey, nil, http.StatusUnauthorized},
		"the key as a bearer token":    {e.browser(), "/metrics", []string{"Authorization", "Bearer " + testAPIKey}, http.StatusUnauthorized},
	} {
		code, body := tc.who.do("GET", tc.path, "", tc.hdr...)
		if code != tc.want {
			t.Errorf("%s got %d; want %d. Body: %.120s", name, code, tc.want, body)
		}
		if got := strings.Contains(body, "hail_") || strings.Contains(body, "beacon_"); got != (tc.want == http.StatusOK) {
			t.Errorf("%s was shown figures: %v", name, got)
		}
	}

	// Made a requester, blocked or signed out, a person stops reading at
	// once.
	samID := between(olive.must("GET", "/api/v1/people", ""), `{"id":"`, `","name":"Sam"`)
	for _, step := range []struct {
		change string
		want   int
	}{
		{`{"role":"admin"}`, http.StatusOK},
		{`{"role":"requester"}`, http.StatusForbidden},
		{`{"blocked":true}`, http.StatusUnauthorized},
	} {
		olive.must("PATCH", "/api/v1/people/"+samID, step.change)
		if code, _ := sam.do("GET", "/metrics", ""); code != step.want {
			t.Errorf("Sam after %s = %d; want %d", step.change, code, step.want)
		}
	}
}

var labelPattern = regexp.MustCompile(`([a-z_]+)="((?:[^"\\]|\\.)*)"`)

// The scrape goes to another system and is kept there, so it holds
// nothing about a person or a title, and no address or key.
func TestMetrics_SayNothingAboutAnyone(t *testing.T) {
	e := newTestEnv(t)
	olive, sam := e.use()
	for _, ep := range everyoneEndpoints {
		sam.do(ep.method, ep.path, ep.body)
	}
	// Failures too: their reasons hold addresses.
	e.prism.Close()
	e.pilot.SetDown(true)
	sam.do("GET", "/api/v1/search?q=severance", "")
	sam.do("GET", "/api/v1/movies/438631", "")

	secrets := []string{
		"Olive", "Rex", "olive", "rex", "example.com", "plex-token", "Server home", "plex.tv/users",
		"Dune", "Heat", "Alien", "Severance", "severance", "dune", "secret note", "private reason", "/data/movies",
		testAPIKey, catalogtest.PrismKey, catalogtest.PilotKey, "secret-key",
		"127.0.0.1", "http://", "pulse.internal", "hail.internal", "svc-hail-1", "beacon-hail-", "hail.db", "config.yaml",
	}
	// Every id and stored secret, straight from the database.
	for _, query := range []string{
		`SELECT id FROM users`, `SELECT name FROM users`, `SELECT id FROM requests`, `SELECT title FROM requests`,
		`SELECT token_hash FROM sessions`, `SELECT target_id FROM requests WHERE target_id <> ''`, `SELECT value FROM settings`,
	} {
		rows, err := e.db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			n++
			// "Sam", "Bo" and "home" are parts of ordinary words in the
			// help texts; the labels are checked one by one below.
			if len(v) > 4 {
				secrets = append(secrets, v)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
		if n == 0 {
			t.Fatalf("%s found nothing; the test is not seeding it", query)
		}
	}
	for _, b := range []*browser{olive, sam} {
		req, _ := http.NewRequest(http.MethodGet, e.srv.URL, nil)
		for _, c := range b.client.Jar.Cookies(req.URL) {
			secrets = append(secrets, c.Value)
		}
	}

	body := e.scrape()
	has(t, body,
		`hail_catalog_reachable{app="hail",target="prism"} 0`,
		`hail_catalog_located{app="hail",target="prism"} 1`,
	)
	for _, secret := range secrets {
		if strings.Contains(body, secret) {
			t.Errorf("%q is in the scrape", secret)
		}
	}

	// Whatever else is added: a hail_* label takes one of these values,
	// and a new value has to be put here by someone who has thought about
	// what it gives away.
	allowed := map[string]string{
		"app":          "hail",
		"role":         "admin requester",
		"blocked":      "true false",
		"kind":         "movie show",
		"status":       "pending processing available declined failed",
		"event":        "created joined widened approved declined failed fulfilled",
		"availability": "added partial available",
		"target":       "prism pilot",
		"call":         "create_pin check_pin account servers",
		"state":        "disabled connecting connected failed",
		"outcome": "ok not_found refused error timeout unreachable not_located canceled unauthorized " +
			"success blocked rate_limited expired failed",
	}
	series := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "beacon_http_") {
			for _, l := range labelPattern.FindAllStringSubmatch(line, -1) {
				if l[1] == "route" && regexp.MustCompile(`[0-9]{2,}|\?`).MatchString(l[2]) {
					t.Errorf("a route holds an id or a query: %s", line)
				}
			}
		}
		if !strings.HasPrefix(line, "hail_") {
			continue
		}
		series++
		for _, l := range labelPattern.FindAllStringSubmatch(line, -1) {
			if l[1] == "le" {
				continue
			}
			ok := false
			for _, v := range strings.Fields(allowed[l[1]]) {
				ok = ok || v == l[2]
			}
			if !ok {
				t.Errorf("label %s=%q is not one of the allowed values, in %s", l[1], l[2], line)
			}
		}
	}
	if series < 50 {
		t.Errorf("only %d hail_ lines were checked", series)
	}
}
