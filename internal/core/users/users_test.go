package users

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/beacon-stack/requests/internal/core/plexidtest"
	"github.com/beacon-stack/requests/internal/testutil"
)

// The cast: Olive owns the Plex server "home". Sam has been given access
// to it. Rex has a Plex account and no access. Mia owns two servers.
const (
	oliveToken = "token-olive"
	samToken   = "token-sam"
	rexToken   = "token-rex"
	miaToken   = "token-mia"
)

type env struct {
	t    *testing.T
	db   *sql.DB
	plex *plexidtest.Server
	svc  *Service
	now  time.Time
}

func newEnv(t *testing.T, opts Options) *env {
	t.Helper()
	e := &env{t: t, db: testutil.DB(t), plex: plexidtest.New(t), now: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	opts.PlexURL = e.plex.URL
	opts.Product = "Beacon Requests"
	e.svc = New(e.db, opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.svc.now = func() time.Time { return e.now }

	e.plex.Add(oliveToken, plexidtest.Person{ID: 1, Name: "Olive", Owns: []string{"home"}, SharedWith: []string{"elsewhere"}})
	e.plex.Add(samToken, plexidtest.Person{ID: 2, Name: "Sam", SharedWith: []string{"home"}})
	e.plex.Add(rexToken, plexidtest.Person{ID: 3, Name: "Rex", Owns: []string{"rex-own"}})
	e.plex.Add(miaToken, plexidtest.Person{ID: 4, Name: "Mia", Owns: []string{"attic", "cellar"}})
	return e
}

// signIn runs a whole sign-in: start, approve at plex.tv, check.
func (e *env) signIn(token string, fromLocal bool) Result {
	e.t.Helper()
	flowID, _, err := e.svc.Start(context.Background())
	if err != nil {
		e.t.Fatalf("Start() = %v", err)
	}
	e.plex.ApproveLatest(token)
	res, err := e.svc.Check(context.Background(), flowID, fromLocal)
	if err != nil {
		e.t.Fatalf("Check() = %v", err)
	}
	return res
}

// setUp has Olive claim the app.
func (e *env) setUp() User {
	e.t.Helper()
	res := e.signIn(oliveToken, true)
	if res.Status != StatusSignedIn {
		e.t.Fatalf("Olive's first sign-in = %+v", res)
	}
	return res.User
}

func (e *env) claimed() bool {
	e.t.Helper()
	s, err := e.svc.Setup(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return s.Claimed
}

func (e *env) people() []User {
	e.t.Helper()
	list, err := e.svc.List(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func TestFirstSignIn_TheOwnerClaimsTheApp(t *testing.T) {
	e := newEnv(t, Options{})
	if e.claimed() {
		t.Fatal("a new app is already claimed")
	}

	res := e.signIn(oliveToken, true)
	if res.Status != StatusSignedIn || res.User.Name != "Olive" || res.User.Role != RoleAdmin || res.SessionToken == "" {
		t.Fatalf("Olive's sign-in = %+v", res)
	}
	setup, _ := e.svc.Setup(context.Background())
	if !setup.Claimed || setup.ServerName != "Server home" {
		t.Errorf("setup = %+v", setup)
	}
	if u, ok := e.svc.SessionUser(context.Background(), res.SessionToken); !ok || u.ID != res.User.ID {
		t.Errorf("the session does not lead back to Olive: %+v %v", u, ok)
	}
}

func TestFirstSignIn_OnlyFromTheLocalNetwork(t *testing.T) {
	e := newEnv(t, Options{})
	res := e.signIn(oliveToken, false)
	if res.Status != StatusRefused || !strings.Contains(res.Message, "same network") {
		t.Fatalf("Olive from outside = %+v", res)
	}
	if e.claimed() || len(e.people()) != 0 {
		t.Error("a sign-in from outside claimed the app")
	}
}

func TestFirstSignIn_NotBySomeoneWithoutAServer(t *testing.T) {
	e := newEnv(t, Options{})
	res := e.signIn(samToken, true)
	if res.Status != StatusRefused || !strings.Contains(res.Message, "not been set up") {
		t.Fatalf("Sam first = %+v", res)
	}
	if e.claimed() || len(e.people()) != 0 {
		t.Error("someone with no server claimed the app")
	}
}

func TestFirstSignIn_SeveralServersNeedAChoice(t *testing.T) {
	e := newEnv(t, Options{})
	res := e.signIn(miaToken, true)
	if res.Status != StatusRefused || !strings.Contains(res.Message, "Server attic, Server cellar") || !strings.Contains(res.Message, "REQUESTS_PLEX_SERVER") {
		t.Fatalf("Mia with two servers = %+v", res)
	}
	if e.claimed() {
		t.Error("claimed without a choice")
	}

	chosen := newEnv(t, Options{ServerName: "server CELLAR"})
	res = chosen.signIn(miaToken, true)
	if res.Status != StatusSignedIn || res.User.Role != RoleAdmin {
		t.Fatalf("Mia with the server named = %+v", res)
	}
	if s, _ := chosen.svc.Setup(context.Background()); s.ServerName != "Server cellar" {
		t.Errorf("server = %q", s.ServerName)
	}

	wrong := newEnv(t, Options{ServerName: "garage"})
	if res := wrong.signIn(miaToken, true); res.Status != StatusRefused || wrong.claimed() {
		t.Errorf("a server name she does not own = %+v", res)
	}
}

func TestSignIn_WhoIsLetInOnceSetUp(t *testing.T) {
	e := newEnv(t, Options{})
	e.setUp()

	// Someone the server is shared with may ask for things, from anywhere.
	sam := e.signIn(samToken, false)
	if sam.Status != StatusSignedIn || sam.User.Role != RoleRequester {
		t.Fatalf("Sam = %+v", sam)
	}

	// A Plex account with no access to this server is refused and leaves
	// no trace, even though it owns a server of its own.
	rex := e.signIn(rexToken, true)
	if rex.Status != StatusRefused || !strings.Contains(rex.Message, "does not have access to Server home") || rex.SessionToken != "" {
		t.Fatalf("Rex = %+v", rex)
	}
	if got := len(e.people()); got != 2 {
		t.Errorf("%d people on record; want Olive and Sam", got)
	}

	// The owner signing in again from outside is still the admin.
	if again := e.signIn(oliveToken, false); again.Status != StatusSignedIn || again.User.Role != RoleAdmin {
		t.Errorf("Olive from outside, once set up = %+v", again)
	}
}

func TestSignIn_AccessTakenAwayAtPlexEndsIt(t *testing.T) {
	e := newEnv(t, Options{})
	e.setUp()
	if res := e.signIn(samToken, false); res.Status != StatusSignedIn {
		t.Fatal(res)
	}
	// Olive stops sharing the server with Sam.
	e.plex.Add(samToken, plexidtest.Person{ID: 2, Name: "Sam"})
	if res := e.signIn(samToken, false); res.Status != StatusRefused {
		t.Errorf("Sam after the share was removed = %+v", res)
	}
}

func TestSignIn_RolesAndBlocking(t *testing.T) {
	e := newEnv(t, Options{})
	olive := e.setUp()
	sam := e.signIn(samToken, false)
	ctx := context.Background()

	// Nobody changes their own access, so an admin always remains.
	block := true
	if _, err := e.svc.SetAccess(ctx, olive.ID, olive.ID, nil, &block); err == nil {
		t.Error("Olive blocked herself")
	}
	bad := "owner"
	if _, err := e.svc.SetAccess(ctx, olive.ID, sam.User.ID, &bad, nil); err == nil {
		t.Error("an unknown role was accepted")
	}
	if _, err := e.svc.SetAccess(ctx, olive.ID, "nobody", nil, &block); err != ErrNotFound {
		t.Errorf("changing an unknown person = %v", err)
	}

	// A promotion survives the next sign-in.
	admin := RoleAdmin
	if _, err := e.svc.SetAccess(ctx, olive.ID, sam.User.ID, &admin, nil); err != nil {
		t.Fatal(err)
	}
	if res := e.signIn(samToken, false); res.User.Role != RoleAdmin {
		t.Errorf("Sam after promotion = %+v", res.User)
	}

	// Blocking ends the sessions Sam has and refuses new ones.
	if _, err := e.svc.SetAccess(ctx, olive.ID, sam.User.ID, nil, &block); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.svc.SessionUser(ctx, sam.SessionToken); ok {
		t.Error("a blocked person's session still works")
	}
	if res := e.signIn(samToken, false); res.Status != StatusRefused || !strings.Contains(res.Message, "turned off") {
		t.Errorf("blocked Sam signing in = %+v", res)
	}

	// The owner cannot be locked out by a demotion: owning the server
	// makes them admin at every sign-in.
	requester := RoleRequester
	unblock := false
	if _, err := e.svc.SetAccess(ctx, olive.ID, sam.User.ID, &admin, &unblock); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetAccess(ctx, sam.User.ID, olive.ID, &requester, nil); err != nil {
		t.Fatal(err)
	}
	if res := e.signIn(oliveToken, false); res.User.Role != RoleAdmin {
		t.Errorf("the owner after being demoted = %+v", res.User)
	}
}

func TestCheck_TheStagesOfASignIn(t *testing.T) {
	e := newEnv(t, Options{})
	ctx := context.Background()

	flowID, authURL, err := e.svc.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(authURL, "https://app.plex.tv/auth#?") || !strings.Contains(authURL, "code=code1001") || !strings.Contains(authURL, "clientID=beacon-requests-") {
		t.Errorf("auth URL = %s", authURL)
	}

	// Not approved yet.
	if res, err := e.svc.Check(ctx, flowID, true); err != nil || res.Status != StatusWaiting {
		t.Fatalf("before approval = %+v, %v", res, err)
	}
	// Someone who does not hold the sign-in's secret gets nowhere, even
	// once it is approved.
	e.plex.ApproveLatest(oliveToken)
	for _, guess := range []string{"", "1001", "not-the-secret"} {
		if res, _ := e.svc.Check(ctx, guess, true); res.Status != StatusRefused || res.SessionToken != "" {
			t.Errorf("Check(%q) = %+v", guess, res)
		}
	}
	// The browser that started it is signed in, once.
	if res, _ := e.svc.Check(ctx, flowID, true); res.Status != StatusSignedIn {
		t.Fatalf("after approval = %+v", res)
	}
	if res, _ := e.svc.Check(ctx, flowID, true); res.Status != StatusRefused {
		t.Errorf("the same sign-in used twice = %+v", res)
	}

	// plex.tv was told the same installation each time.
	seen := map[string]bool{}
	for _, id := range e.plex.ClientIDs {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("client identifiers sent to plex.tv: %v", seen)
	}
}

func TestCheck_ExpiryAndPlexBeingDown(t *testing.T) {
	e := newEnv(t, Options{})
	ctx := context.Background()

	// plex.tv forgot the pin.
	flowID, _, _ := e.svc.Start(ctx)
	e.plex.Expire(e.plex.LatestPin())
	if res, err := e.svc.Check(ctx, flowID, true); err != nil || res.Status != StatusRefused {
		t.Errorf("expired at plex.tv = %+v, %v", res, err)
	}

	// The person took longer than a sign-in is kept.
	flowID, _, _ = e.svc.Start(ctx)
	e.plex.ApproveLatest(oliveToken)
	e.now = e.now.Add(flowTTL + time.Second)
	if res, _ := e.svc.Check(ctx, flowID, true); res.Status != StatusRefused {
		t.Errorf("after the time limit = %+v", res)
	}

	// plex.tv not answering is an error to retry, not a refusal, and
	// does not use the sign-in up.
	flowID, _, _ = e.svc.Start(ctx)
	e.plex.ApproveLatest(oliveToken)
	e.plex.SetFail("/api/v2/pins/")
	if _, err := e.svc.Check(ctx, flowID, true); err == nil {
		t.Error("plex.tv failing was not reported")
	}
	e.plex.SetFail("")
	if res, _ := e.svc.Check(ctx, flowID, true); res.Status != StatusSignedIn {
		t.Errorf("after plex.tv came back = %+v", res)
	}
}

func TestSessions_ExpireAndSignOut(t *testing.T) {
	e := newEnv(t, Options{})
	ctx := context.Background()
	res := e.signIn(oliveToken, true)

	for _, bad := range []string{"", "nope", res.SessionToken + "x"} {
		if _, ok := e.svc.SessionUser(ctx, bad); ok {
			t.Errorf("session %q accepted", bad)
		}
	}

	second := e.signIn(oliveToken, true)
	if err := e.svc.SignOut(ctx, second.SessionToken); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.svc.SessionUser(ctx, second.SessionToken); ok {
		t.Error("a signed-out session still works")
	}
	if _, ok := e.svc.SessionUser(ctx, res.SessionToken); !ok {
		t.Error("signing out one browser signed out another")
	}

	e.now = e.now.Add(SessionTTL + time.Minute)
	if _, ok := e.svc.SessionUser(ctx, res.SessionToken); ok {
		t.Error("a session outlived its time")
	}
}

// Neither a person's Plex token nor their session cookie is in the
// database: a copy of it must not let anyone in, here or at Plex.
func TestNothingSecretIsStored(t *testing.T) {
	e := newEnv(t, Options{})
	res := e.signIn(oliveToken, true)
	sam := e.signIn(samToken, false)

	for _, q := range []string{
		"SELECT key || '=' || value FROM settings",
		"SELECT id || name || avatar_url || role FROM users",
		"SELECT token_hash || user_id FROM sessions",
	} {
		rows, err := e.db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{oliveToken, samToken, res.SessionToken, sam.SessionToken, "example.com"} {
				if strings.Contains(v, secret) {
					t.Errorf("%q is stored: %s", secret, v)
				}
			}
		}
		_ = rows.Close()
	}
}
