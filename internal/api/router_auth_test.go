package api

// The rules this app must never break, tested through the real router.
// It is the one Beacon app meant for people who are not its owner, so:
//
//   - nothing but /health, the sign-in routes and the page itself answers
//     someone who has not signed in, wherever they are;
//   - a requester cannot do an admin's things;
//   - no answer carries a Plex token.
//
// If one of these fails, fix the router or the middleware, not the test.
// When you add an endpoint, add it to adminEndpoints or everyoneEndpoints.

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	beaconlog "github.com/beacon-stack/pulse/pkg/log"
	"github.com/beacon-stack/pulse/pkg/metrics"
	"github.com/coder/websocket"

	"github.com/beacon-stack/hail/internal/api/middleware"
	"github.com/beacon-stack/hail/internal/api/ws"
	"github.com/beacon-stack/hail/internal/appmetrics"
	"github.com/beacon-stack/hail/internal/config"
	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/catalogtest"
	"github.com/beacon-stack/hail/internal/core/plexidtest"
	"github.com/beacon-stack/hail/internal/core/requests"
	"github.com/beacon-stack/hail/internal/core/users"
	"github.com/beacon-stack/hail/internal/pulse"
	"github.com/beacon-stack/hail/internal/testutil"
)

const (
	testAPIKey = "f00dfacef00dfacef00dfacef00dfacef00dfacef00dfacef00dfacef00dface"

	// Olive owns the Plex server; Sam has been given access; Rex has not.
	oliveToken = "plex-token-olive"
	samToken   = "plex-token-sam"
	rexToken   = "plex-token-rex"

	testPulseURL = "http://pulse.internal:9696"
)

type endpoint struct{ method, path, body string }

// adminEndpoints answer an admin and the API key only.
var adminEndpoints = []endpoint{
	{"GET", "/api/v1/system/status", ""},
	{"GET", "/api/v1/system/apikey", ""},
	{"GET", "/api/v1/system/logs", ""},
	{"GET", "/api/v1/people", ""},
	{"PATCH", "/api/v1/people/someone", `{"blocked":true}`},
	{"POST", "/api/v1/requests/some-id/approve", ""},
	{"POST", "/api/v1/requests/some-id/retry", ""},
	{"POST", "/api/v1/requests/some-id/decline", `{"reason":"no"}`},
	// On chi, not a huma operation: middleware.RequireAdmin guards it.
	{"GET", "/metrics", ""},
}

// everyoneEndpoints answer any signed-in person.
var everyoneEndpoints = []endpoint{
	{"GET", "/api/v1/search?q=dune", ""},
	{"GET", "/api/v1/browse?kind=movie", ""},
	{"GET", "/api/v1/browse/genres?kind=movie", ""},
	{"GET", "/api/v1/browse/providers?kind=show", ""},
	{"GET", "/api/v1/movies/438631", ""},
	{"GET", "/api/v1/shows/95396", ""},
	{"GET", "/api/v1/requests", ""},
	{"POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":949}`},
}

// otherProtected need a sign-in but are not JSON operations.
var otherProtected = []endpoint{
	{"GET", "/api/docs", ""},
	{"GET", "/api/openapi.json", ""},
	{"GET", "/api/v1/ws", ""},
	{"GET", "/api/v1/no-such-route", ""},
	{"POST", "/api/v1/auth/no-such-route", ""},
}

type testEnv struct {
	t    *testing.T
	srv  *httptest.Server
	plex *plexidtest.Server
	// prism is the stand-in Prism behind movie lookups.
	prism *catalogtest.App
	// pilot is the stand-in Pilot behind show lookups.
	pilot *catalogtest.App
	// db and requests are the app's own, for what no route can do.
	db       *sql.DB
	requests *requests.Service
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	m := metrics.New(metrics.Options{App: "hail", Version: "test", BuildTime: "now"})
	logger := m.WrapLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	plex := plexidtest.New(t)
	plex.Add(oliveToken, plexidtest.Person{ID: 1, Name: "Olive", Owns: []string{"home"}})
	plex.Add(samToken, plexidtest.Person{ID: 2, Name: "Sam", SharedWith: []string{"home"}})
	plex.Add(rexToken, plexidtest.Person{ID: 3, Name: "Rex", Owns: []string{"rex-own"}})

	_, logSystem := beaconlog.New(beaconlog.Config{Service: "hail", Level: "error", Format: "json"})
	t.Cleanup(func() { logSystem.Close(context.Background()) })
	prism := catalogtest.Prism(t,
		catalogtest.Title{TMDBID: 438631, Title: "Dune", Year: 2021},
		catalogtest.Title{TMDBID: 949, Title: "Heat", Year: 1995},
		catalogtest.Title{TMDBID: 348, Title: "Alien", Year: 1979},
	)
	pilot := catalogtest.Pilot(t, catalogtest.Title{TMDBID: 95396, Title: "Severance", Year: 2022, Seasons: map[int]int{1: 9, 2: 10}})
	prism.Have(catalogtest.InLibrary{TMDBID: 438631, Status: "downloaded"})
	cat := catalog.New(catalogtest.Locator(prism, pilot), nil, logger)
	database := testutil.DB(t)
	dir := t.TempDir()
	people := users.New(database, users.Options{PlexURL: plex.URL, Product: "Beacon Hail"}, logger)
	reqs := requests.New(database, cat, logger)
	hub := ws.NewHub(logger)
	appmetrics.Register(m, appmetrics.Deps{
		DB: database, Users: people, Catalog: cat, Requests: reqs, WSClients: hub.Clients,
		PulseStatus: func() pulse.Status {
			return pulse.Status{State: pulse.StateConnected, URL: testPulseURL, ServiceID: "svc-hail-1", AdvertiseURL: "http://hail.internal:8686"}
		},
	})
	h := NewRouter(RouterConfig{
		APIKey:     config.Secret(testAPIKey),
		Users:      people,
		Catalog:    cat,
		Requests:   reqs,
		Logger:     logger,
		StartTime:  time.Now(),
		DBPath:     filepath.Join(dir, "hail.db"),
		ConfigFile: filepath.Join(dir, "config.yaml"),
		WSHub:      hub,
		LogSystem:  logSystem,
		Metrics:    m,
		Static: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<!doctype html><title>spa</title>"))
		}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &testEnv{t: t, srv: srv, plex: plex, prism: prism, pilot: pilot, db: database, requests: reqs}
}

// browser is one person's browser: it keeps cookies.
type browser struct {
	e      *testEnv
	client *http.Client
	// header is added to every request.
	header map[string]string
}

func (e *testEnv) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{e: e, client: &http.Client{Jar: jar}, header: map[string]string{}}
}

func (b *browser) do(method, path, body string, hdr ...string) (int, string) {
	b.e.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, b.e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		b.e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range b.header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// signIn goes through the whole sign-in as the account behind token and
// returns the last answer.
func (b *browser) signIn(token string) string {
	b.e.t.Helper()
	if code, body := b.do("POST", "/api/v1/auth/plex/start", ""); code != 200 || !strings.Contains(body, "app.plex.tv/auth") {
		b.e.t.Fatalf("start = %d %s", code, body)
	}
	b.e.plex.ApproveLatest(token)
	code, body := b.do("POST", "/api/v1/auth/plex/check", "")
	if code != 200 {
		b.e.t.Fatalf("check = %d %s", code, body)
	}
	return body
}

// people returns an admin browser and a requester browser.
func (e *testEnv) people() (olive, sam *browser) {
	e.t.Helper()
	olive, sam = e.browser(), e.browser()
	if body := olive.signIn(oliveToken); !strings.Contains(body, `"role":"admin"`) {
		e.t.Fatalf("Olive = %s", body)
	}
	if body := sam.signIn(samToken); !strings.Contains(body, `"role":"requester"`) {
		e.t.Fatalf("Sam = %s", body)
	}
	return olive, sam
}

func all(lists ...[]endpoint) []endpoint {
	var out []endpoint
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// The test server is reached over 127.0.0.1, the most local address there
// is. Nothing may answer for that reason.
func TestAuth_NothingAnswersWithoutSigningIn(t *testing.T) {
	e := newTestEnv(t)
	e.people() // the app is set up and in use
	for _, ep := range all(adminEndpoints, everyoneEndpoints, otherProtected) {
		for name, hdr := range map[string][]string{
			"no credentials":       nil,
			"browser on same site": {"Sec-Fetch-Site", "same-origin"},
			"wrong api key":        {"X-Api-Key", "not-the-key"},
			"made-up session":      {"Cookie", middleware.SessionCookieName + "=made-up"},
		} {
			code, body := e.browser().do(ep.method, ep.path, ep.body, hdr...)
			if code != http.StatusUnauthorized {
				t.Errorf("%s %s with %s = %d; want 401. Body: %.120s", ep.method, ep.path, name, code, body)
			}
		}
	}
}

func TestAuth_OpenRoutesAreOnlyTheseFew(t *testing.T) {
	e := newTestEnv(t)
	b := e.browser()
	if code, body := b.do("GET", "/health", ""); code != 200 || !strings.Contains(body, "ok") {
		t.Errorf("/health = %d %s", code, body)
	}
	if code, body := b.do("GET", "/", ""); code != 200 || !strings.Contains(body, "spa") {
		t.Errorf("the page = %d %s", code, body)
	}
	code, body := b.do("GET", "/api/v1/auth/me", "")
	if code != 200 || !strings.Contains(body, `"signed_in":false`) || !strings.Contains(body, `"set_up":false`) {
		t.Errorf("me = %d %s", code, body)
	}
	if code, _ := b.do("POST", "/api/v1/auth/logout", ""); code != http.StatusNoContent {
		t.Errorf("logout with no session = %d", code)
	}
}

func TestAuth_ARequesterCannotDoAnAdminsThings(t *testing.T) {
	e := newTestEnv(t)
	olive, sam := e.people()

	for _, ep := range adminEndpoints {
		if code, body := sam.do(ep.method, ep.path, ep.body); code != http.StatusForbidden {
			t.Errorf("requester %s %s = %d; want 403. Body: %.120s", ep.method, ep.path, code, body)
		} else if strings.Contains(body, testAPIKey) {
			t.Errorf("%s leaked the API key to a requester", ep.path)
		}
		if code, _ := olive.do(ep.method, ep.path, ep.body); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("admin %s %s = %d", ep.method, ep.path, code)
		}
		if code, _ := e.browser().do(ep.method, ep.path, ep.body, "X-Api-Key", testAPIKey); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("api key %s %s = %d", ep.method, ep.path, code)
		}
	}
	for _, ep := range everyoneEndpoints {
		if code, _ := sam.do(ep.method, ep.path, ep.body); code == http.StatusForbidden || code == http.StatusUnauthorized {
			t.Errorf("requester %s %s = %d", ep.method, ep.path, code)
		}
	}

	// The event stream carries everything, so it is the admin's.
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/v1/ws"
	for name, want := range map[string]int{"sam": http.StatusForbidden, "olive": http.StatusSwitchingProtocols} {
		b := map[string]*browser{"sam": sam, "olive": olive}[name]
		conn, resp, _ := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{HTTPClient: b.client})
		if conn != nil {
			_ = conn.CloseNow()
		}
		if resp == nil || resp.StatusCode != want {
			t.Errorf("%s opening the event stream = %v; want %d", name, resp, want)
		}
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
}

// Every huma operation is in one of the two lists, so a new one cannot
// slip in without someone deciding who may call it.
func TestAuth_EveryOperationIsListed(t *testing.T) {
	e := newTestEnv(t)
	_, spec := e.browser().do("GET", "/api/openapi.json", "", "X-Api-Key", testAPIKey)
	listed := map[string]bool{}
	for _, ep := range all(adminEndpoints, everyoneEndpoints) {
		path, _, _ := strings.Cut(ep.path, "?")
		listed[path] = true
	}
	// Paths with a parameter, each covered above with a real value.
	for _, templated := range []string{
		"/api/v1/people/{id}", "/api/v1/movies/{tmdbId}", "/api/v1/shows/{tmdbId}",
		"/api/v1/requests/{id}/approve", "/api/v1/requests/{id}/retry", "/api/v1/requests/{id}/decline",
	} {
		listed[templated] = true
	}
	paths := strings.Split(spec, `"/api/v1/`)[1:]
	if len(paths) < 4 {
		t.Fatalf("found %d paths in the API description; the test is not reading it", len(paths))
	}
	for _, line := range paths {
		path := "/api/v1/" + line[:strings.Index(line, `"`)]
		if strings.Contains(path, "#") || strings.Contains(path, " ") {
			continue
		}
		if !listed[path] && !strings.HasPrefix(path, "/api/v1/system/log") {
			t.Errorf("%s is not in adminEndpoints or everyoneEndpoints in router_auth_test.go", path)
		}
	}
}

func TestSignIn_ThroughTheRouter(t *testing.T) {
	e := newTestEnv(t)

	// Not set up: the owner may claim it from the local network only.
	outside := e.browser()
	outside.header["X-Forwarded-For"] = "203.0.113.9"
	if body := outside.signIn(oliveToken); !strings.Contains(body, `"status":"refused"`) || !strings.Contains(body, "same network") {
		t.Fatalf("first setup from outside = %s", body)
	}
	// Nor through a public name that points at the app's local address
	// (DNS rebinding): the browser is local, the name it used is not.
	rebind := e.browser()
	rebind.header["Host"] = "hail.evil.example"
	if body := rebind.signIn(oliveToken); !strings.Contains(body, `"status":"refused"`) || !strings.Contains(body, "same network") {
		t.Fatalf("first setup under a public host name = %s", body)
	}
	if _, body := e.browser().do("GET", "/api/v1/auth/me", ""); !strings.Contains(body, `"set_up":false`) {
		t.Fatalf("me after two refused setups = %s", body)
	}

	olive, sam := e.people()

	if _, body := olive.do("GET", "/api/v1/auth/me", ""); !strings.Contains(body, `"signed_in":true`) || !strings.Contains(body, `"name":"Olive"`) || !strings.Contains(body, `"plex_server":"Server home"`) {
		t.Errorf("Olive's me = %s", body)
	}
	// Once set up, people sign in from anywhere.
	if body := outside.signIn(samToken); !strings.Contains(body, `"status":"signed_in"`) {
		t.Errorf("Sam from outside = %s", body)
	}
	// No access to the server: refused, no session.
	rex := e.browser()
	if body := rex.signIn(rexToken); !strings.Contains(body, `"status":"refused"`) || !strings.Contains(body, "does not have access") {
		t.Errorf("Rex = %s", body)
	}
	if _, body := rex.do("GET", "/api/v1/auth/me", ""); !strings.Contains(body, `"signed_in":false`) {
		t.Errorf("Rex's me = %s", body)
	}

	// Someone who knows a sign-in is in progress but did not start it
	// cannot collect it.
	victim, thief := e.browser(), e.browser()
	victim.do("POST", "/api/v1/auth/plex/start", "")
	e.plex.ApproveLatest(oliveToken)
	if _, body := thief.do("POST", "/api/v1/auth/plex/check", ""); !strings.Contains(body, `"status":"refused"`) {
		t.Errorf("a browser that started nothing = %s", body)
	}
	thief.do("POST", "/api/v1/auth/plex/start", "")
	if _, body := thief.do("POST", "/api/v1/auth/plex/check", ""); !strings.Contains(body, `"status":"waiting"`) {
		t.Errorf("a browser with its own unapproved sign-in = %s", body)
	}

	// Blocking takes effect on the next request; signing out ends a session.
	_, list := olive.do("GET", "/api/v1/people", "")
	samID := between(list, `{"id":"`, `","name":"Sam"`)
	if code, body := olive.do("PATCH", "/api/v1/people/"+samID, `{"blocked":true}`); code != 200 {
		t.Fatalf("blocking Sam = %d %s", code, body)
	}
	if _, body := sam.do("GET", "/api/v1/auth/me", ""); !strings.Contains(body, `"signed_in":false`) {
		t.Errorf("blocked Sam's me = %s", body)
	}
	oliveID := between(list, `{"id":"`, `","name":"Olive"`)
	if code, _ := olive.do("PATCH", "/api/v1/people/"+oliveID, `{"role":"requester"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("Olive demoting herself = %d", code)
	}
	olive.do("POST", "/api/v1/auth/logout", "")
	if code, _ := olive.do("GET", "/api/v1/people", ""); code != http.StatusUnauthorized {
		t.Errorf("after signing out = %d", code)
	}
}

func between(s, before, after string) string {
	j := strings.Index(s, after)
	if j < 0 {
		return ""
	}
	i := strings.LastIndex(s[:j], before)
	if i < 0 {
		return ""
	}
	return s[i+len(before) : j]
}

// A request riding on a cookie must come from the app's own pages.
func TestAuth_OtherSitesCannotUseTheCookie(t *testing.T) {
	e := newTestEnv(t)
	olive, sam := e.people()
	_, list := olive.do("GET", "/api/v1/people", "")
	samID := between(list, `{"id":"`, `","name":"Sam"`)

	for name, hdr := range map[string][]string{
		"cross-site fetch": {"Sec-Fetch-Site", "cross-site"},
		"same-site fetch":  {"Sec-Fetch-Site", "same-site"},
		"foreign origin":   {"Origin", "https://evil.example"},
	} {
		if code, _ := olive.do("PATCH", "/api/v1/people/"+samID, `{"blocked":true}`, hdr...); code != http.StatusForbidden {
			t.Errorf("%s = %d; want 403", name, code)
		}
		if code, body := olive.do("GET", "/metrics", "", hdr...); code != http.StatusForbidden || strings.Contains(body, "hail_") {
			t.Errorf("reading the metrics by %s = %d; want 403", name, code)
		}
		if code, _ := e.browser().do("POST", "/api/v1/auth/plex/start", "", hdr...); code != http.StatusForbidden {
			t.Errorf("starting a sign-in by %s = %d; want 403", name, code)
		}
	}
	if _, body := sam.do("GET", "/api/v1/auth/me", ""); !strings.Contains(body, `"signed_in":true`) {
		t.Error("a cross-site request blocked Sam")
	}
	// The API key is not ambient, so it is not held to this.
	if code, _ := e.browser().do("GET", "/api/v1/people", "", "X-Api-Key", testAPIKey, "Sec-Fetch-Site", "cross-site"); code != 200 {
		t.Errorf("api key from a script = %d", code)
	}
}

func TestNoAnswerCarriesAPlexToken(t *testing.T) {
	e := newTestEnv(t)
	olive := e.browser()
	answers := []string{olive.signIn(oliveToken)}
	sam := e.browser()
	answers = append(answers, sam.signIn(samToken), e.browser().signIn(rexToken))
	for _, ep := range all(adminEndpoints, []endpoint{{"GET", "/api/v1/auth/me", ""}}) {
		_, body := olive.do(ep.method, ep.path, ep.body)
		answers = append(answers, body)
	}
	for _, a := range answers {
		for _, secret := range []string{oliveToken, samToken, rexToken, "example.com"} {
			if strings.Contains(a, secret) {
				t.Errorf("%q appears in an answer: %.200s", secret, a)
			}
		}
	}
}

// Search is the first thing a requester can do. It must work for them,
// and must not hand them the keys it uses or say where Prism lives.
func TestCatalog_ARequesterCanSearchAndLearnsNothingElse(t *testing.T) {
	e := newTestEnv(t)
	_, sam := e.people()

	code, body := sam.do("GET", "/api/v1/search?q=dune", "")
	if code != 200 || !strings.Contains(body, `"title":"Dune"`) || !strings.Contains(body, `"availability":"available"`) || !strings.Contains(body, `"missing":[]`) {
		t.Fatalf("search = %d %s", code, body)
	}
	code, body = sam.do("GET", "/api/v1/shows/95396", "")
	if code != 200 || !strings.Contains(body, `"seasons":[{"number":1,"episodes":9`) ||
		!strings.Contains(body, `"kind":"show","tmdb_id":95396,"title":"Severance","year":2022`) || !strings.Contains(body, `"availability":"none","backdrop_path"`) {
		t.Fatalf("show = %d %s", code, body)
	}
	if code, _ := sam.do("GET", "/api/v1/movies/1", ""); code != http.StatusNotFound {
		t.Errorf("unknown movie = %d; want 404", code)
	}

	answers := []string{}
	for _, ep := range everyoneEndpoints {
		_, body := sam.do(ep.method, ep.path, ep.body)
		answers = append(answers, body)
	}
	e.prism.SetDown(true)
	code, body = sam.do("GET", "/api/v1/movies/438631", "")
	if code != http.StatusBadGateway {
		t.Errorf("movie with Prism down = %d; want 502", code)
	}
	_, half := sam.do("GET", "/api/v1/search?q=severance", "")
	if !strings.Contains(half, `"missing":["movie"]`) || !strings.Contains(half, "Severance") {
		t.Errorf("search with Prism down = %s", half)
	}
	for _, a := range append(answers, body, half) {
		for _, secret := range []string{catalogtest.PrismKey, catalogtest.PilotKey, e.prism.URL} {
			if strings.Contains(a, secret) {
				t.Errorf("%q appears in an answer to a requester: %.200s", secret, a)
			}
		}
	}
}

// A requester narrows a list: the filters reach Prism, the answer says
// which page it is, and values that are not what they claim are refused
// here instead of being passed along.
func TestCatalog_BrowseWithFilters(t *testing.T) {
	e := newTestEnv(t)
	_, sam := e.people()

	code, body := sam.do("GET", "/api/v1/browse?kind=movie&category=top-rated&genre=28,35&min_rating=7&decade=1990&sort=rating&region=GB&page=2", "")
	if code != 200 || !strings.Contains(body, `"page":2,"total_pages":3`) || !strings.Contains(body, `"title":"Dune"`) {
		t.Fatalf("browse = %d %s", code, body)
	}
	if got, want := e.prism.LastBrowse(), "category=top-rated&decade=1990&genre=28%2C35&min_rating=7&page=2&region=GB&sort=rating"; got != want {
		t.Errorf("Prism was asked\n  %s\nwant\n  %s", got, want)
	}

	code, body = sam.do("GET", "/api/v1/browse/genres?kind=movie", "")
	if code != 200 || !strings.Contains(body, `{"id":28,"name":"Action"}`) {
		t.Errorf("genres = %d %s", code, body)
	}
	code, body = sam.do("GET", "/api/v1/browse/providers?kind=show&region=GB", "")
	if code != 200 || !strings.Contains(body, `{"id":8,"name":"Netflix GB"}`) || strings.Contains(body, "logo_path") {
		t.Errorf("providers = %d %s", code, body)
	}

	asked := e.prism.Count("/api/v1/discover/browse")
	for _, bad := range []string{
		"category=everything", "region=gb", "region=GBR", "language=FR", "language=fra", "sort=title",
		"runtime=epic", "page=0", "page=501", "min_rating=11", "genre=action", "decade=-1",
	} {
		if code, _ := sam.do("GET", "/api/v1/browse?kind=movie&"+bad, ""); code != http.StatusUnprocessableEntity {
			t.Errorf("browse with %s = %d; want 422", bad, code)
		}
	}
	if n := e.prism.Count("/api/v1/discover/browse"); n != asked {
		t.Errorf("Prism was asked %d more times for values that should have been refused", n-asked)
	}
}

// The whole loop through the router: a requester asks, sees only their
// own, cannot decide; the admin approves; nobody but the admin learns
// why something failed.
func TestRequests_ThroughTheRouter(t *testing.T) {
	e := newTestEnv(t)
	olive, sam := e.people()
	bo := e.browser()
	e.plex.Add("plex-token-bo", plexidtest.Person{ID: 4, Name: "Bo", SharedWith: []string{"home"}})
	bo.signIn("plex-token-bo")

	code, body := sam.do("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":949,"note":"please"}`)
	if code != 200 || !strings.Contains(body, `"status":"pending"`) || !strings.Contains(body, `"mine":true`) || !strings.Contains(body, `"title":"Heat"`) {
		t.Fatalf("asking = %d %s", code, body)
	}
	id := between(body, `"id":"`, `","kind"`)

	// Dune is already here.
	if code, body := sam.do("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":438631}`); code != http.StatusConflict || !strings.Contains(body, "already in the library") {
		t.Errorf("asking for what we have = %d %s", code, body)
	}
	// The API key is not a person.
	if code, _ := e.browser().do("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":348}`, "X-Api-Key", testAPIKey); code != http.StatusForbidden {
		t.Errorf("asking with the API key = %d; want 403", code)
	}

	// Search now marks Heat as asked for: Sam's own for Sam, someone's for Bo.
	if _, s := sam.do("GET", "/api/v1/search?q=heat", ""); !strings.Contains(s, `"request":"pending","request_mine":true`) {
		t.Errorf("Sam's search = %s", s)
	}
	_, boSearch := bo.do("GET", "/api/v1/movies/949", "")
	if !strings.Contains(boSearch, `"request":"pending"`) || strings.Contains(boSearch, "request_mine") {
		t.Errorf("Bo's view of Heat = %s", boSearch)
	}
	// Bo sees none of Sam's requests, and cannot decide on one by its id.
	if _, list := bo.do("GET", "/api/v1/requests", ""); !strings.Contains(list, `"requests":[]`) {
		t.Errorf("Bo's list = %s", list)
	}
	for _, action := range []string{"approve", "decline", "retry"} {
		if code, _ := bo.do("POST", "/api/v1/requests/"+id+"/"+action, `{}`); code != http.StatusForbidden {
			t.Errorf("a requester's %s = %d; want 403", action, code)
		}
	}
	if e.prism.Holds(949) {
		t.Fatal("Heat was added before an admin approved it")
	}

	// Prism refuses; the admin sees why, Sam does not.
	e.prism.FailAdd("root folder /data/movies is not writable")
	code, body = olive.do("POST", "/api/v1/requests/"+id+"/approve", "")
	if code != 200 || !strings.Contains(body, `"status":"failed"`) || !strings.Contains(body, "not writable") {
		t.Fatalf("approve with Prism failing = %d %s", code, body)
	}
	if _, list := sam.do("GET", "/api/v1/requests", ""); !strings.Contains(list, `"status":"failed"`) || strings.Contains(list, "not writable") || strings.Contains(list, "/data/movies") {
		t.Errorf("Sam's list after the failure = %s", list)
	}
	// Bo, who did not ask, learns only that someone has.
	if _, view := bo.do("GET", "/api/v1/movies/949", ""); !strings.Contains(view, `"request":"pending"`) || strings.Contains(view, "failed") {
		t.Errorf("Bo's view of a failed request = %s", view)
	}
	e.prism.FailAdd("")
	if code, body := olive.do("POST", "/api/v1/requests/"+id+"/retry", ""); code != 200 || !strings.Contains(body, `"status":"processing"`) {
		t.Fatalf("retry = %d %s", code, body)
	}
	if !e.prism.Holds(949) {
		t.Error("Heat is not in Prism after approval")
	}
	if code, _ := olive.do("POST", "/api/v1/requests/"+id+"/approve", ""); code != http.StatusConflict {
		t.Errorf("approving twice = %d; want 409", code)
	}
	if code, _ := olive.do("POST", "/api/v1/requests/nope/decline", `{}`); code != http.StatusNotFound {
		t.Errorf("declining nothing = %d; want 404", code)
	}

	// A show: seasons are chosen, and Pilot gets them only on approval.
	code, body = sam.do("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396}`)
	if code != http.StatusConflict || !strings.Contains(body, "Choose at least one season") {
		t.Errorf("a show with no seasons chosen = %d %s", code, body)
	}
	code, body = sam.do("POST", "/api/v1/requests", `{"kind":"show","tmdb_id":95396,"seasons":[2]}`)
	if code != 200 || !strings.Contains(body, `"seasons":[2]`) || !strings.Contains(body, `"status":"pending"`) {
		t.Fatalf("asking for a season = %d %s", code, body)
	}
	showID := between(body, `"id":"`, `","kind"`)
	if _, view := bo.do("GET", "/api/v1/shows/95396", ""); !strings.Contains(view, `"request":"pending"`) || !strings.Contains(view, `"request_seasons":[2]`) || !strings.Contains(view, `"requestable":true`) {
		t.Errorf("Bo's view of the show = %s", view)
	}
	if e.pilot.Holds(95396) {
		t.Fatal("the show reached Pilot before approval")
	}
	if code, body := olive.do("POST", "/api/v1/requests/"+showID+"/approve", ""); code != 200 || !strings.Contains(body, `"status":"processing"`) {
		t.Fatalf("approving the show = %d %s", code, body)
	}
	if got, _ := e.pilot.Show(95396); !got.Monitored[2] || got.Monitored[1] {
		t.Errorf("Pilot monitors %v; want season 2 only", got.Monitored)
	}

	// The admin's own request needs no approval.
	if code, body := olive.do("POST", "/api/v1/requests", `{"kind":"movie","tmdb_id":348}`); code != 200 || !strings.Contains(body, `"status":"processing"`) {
		t.Errorf("the admin asking = %d %s", code, body)
	}
	if _, list := olive.do("GET", "/api/v1/requests", ""); !strings.Contains(list, `"requested_by":"Sam"`) || !strings.Contains(list, `"title":"Alien"`) {
		t.Errorf("the admin's list = %s", list)
	}
}

func TestSignIn_StartingIsRateLimited(t *testing.T) {
	e := newTestEnv(t)
	b := e.browser()
	limited := false
	for i := 0; i < 15; i++ {
		if code, _ := b.do("POST", "/api/v1/auth/plex/start", ""); code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Error("15 sign-ins started at once from one address, none refused")
	}
}
