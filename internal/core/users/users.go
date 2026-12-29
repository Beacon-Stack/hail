// Package users is who may use the app: signing people in with their
// Plex account, deciding whether they are let in and as what, and keeping
// their sessions.
package users

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/beacon-stack/hail/internal/core/plexid"
	dbgen "github.com/beacon-stack/hail/internal/db/generated"
)

// Roles.
const (
	RoleAdmin     = "admin"
	RoleRequester = "requester"
)

// Settings keys.
const (
	keyClientID   = "plex_client_id"
	keyServerID   = "plex_server_id"
	keyServerName = "plex_server_name"
)

// SessionTTL is how long a sign-in lasts.
const SessionTTL = 30 * 24 * time.Hour

// flowTTL is how long a person has to approve a sign-in at plex.tv.
const flowTTL = 15 * time.Minute

// maxFlows caps sign-ins in progress, so starting them cannot fill memory.
const maxFlows = 500

// ErrNotFound is returned for a person the app does not know.
var ErrNotFound = errors.New("no such person")

// ErrTooManySignIns is returned when too many sign-ins are in progress.
var ErrTooManySignIns = errors.New("too many sign-ins are in progress; try again in a few minutes")

// User is a person who has signed in.
type User struct {
	ID            string
	PlexAccountID int64
	Name          string
	AvatarURL     string
	Role          string
	Blocked       bool
	CreatedAt     time.Time
	LastSeenAt    time.Time
}

// IsAdmin reports whether the person runs the app.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

func toUser(r dbgen.User) User {
	return User{
		ID: r.ID, PlexAccountID: r.PlexAccountID, Name: r.Name, AvatarURL: r.AvatarUrl,
		Role: r.Role, Blocked: r.Blocked, CreatedAt: parseStamp(r.CreatedAt), LastSeenAt: parseStamp(r.LastSeenAt),
	}
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseStamp(v string) time.Time {
	t, _ := time.Parse(time.RFC3339, v)
	return t
}

// Options configures a Service.
type Options struct {
	// PlexURL is plex.tv's address; plexid.DefaultBaseURL when empty.
	PlexURL string
	// Product is the app's name as plex.tv shows it on the approval page.
	Product string
	// ServerName picks which Plex server to use when the owner has
	// several: its name or its machine id. Only read at first setup.
	ServerName string
	// HTTPClient reaches plex.tv; nil uses plexid's own.
	HTTPClient *http.Client
}

// Service signs people in and keeps their sessions.
type Service struct {
	q      dbgen.Querier
	opts   Options
	logger *slog.Logger
	now    func() time.Time
	// metrics is set by Instrument; nil leaves sign-ins uncounted.
	metrics *signInMetrics

	mu    sync.Mutex
	flows map[string]flow
}

// flow is a sign-in waiting for approval at plex.tv.
type flow struct {
	pinID   int64
	started time.Time
}

// New creates a Service.
func New(db *sql.DB, opts Options, logger *slog.Logger) *Service {
	if opts.PlexURL == "" {
		opts.PlexURL = plexid.DefaultBaseURL
	}
	return &Service{q: dbgen.New(db), opts: opts, logger: logger, now: time.Now, flows: map[string]flow{}}
}

func (s *Service) setting(ctx context.Context, key string) (string, error) {
	v, err := s.q.GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("loading setting %s: %w", key, err)
	}
	return v, nil
}

// plex returns the plex.tv client, making this installation's identifier
// the first time.
func (s *Service) plex(ctx context.Context) (*plexid.Client, error) {
	if _, err := s.q.SetSettingIfUnset(ctx, dbgen.SetSettingIfUnsetParams{
		Key: keyClientID, Value: "beacon-hail-" + uuid.NewString(), UpdatedAt: stamp(s.now()),
	}); err != nil {
		return nil, fmt.Errorf("saving the app's Plex identifier: %w", err)
	}
	id, err := s.setting(ctx, keyClientID)
	if err != nil {
		return nil, err
	}
	return plexid.New(s.opts.PlexURL, id, s.opts.Product, s.opts.HTTPClient).WithMetrics(s.metrics.plexTV()), nil
}

// Setup says whether the app has been claimed by a Plex server's owner,
// and that server's name.
type Setup struct {
	Claimed    bool
	ServerName string
}

// Setup reports whether the app has its Plex server yet.
func (s *Service) Setup(ctx context.Context) (Setup, error) {
	id, err := s.setting(ctx, keyServerID)
	if err != nil {
		return Setup{}, err
	}
	name, err := s.setting(ctx, keyServerName)
	if err != nil {
		return Setup{}, err
	}
	return Setup{Claimed: id != "", ServerName: name}, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Start begins a sign-in. It returns a secret naming the sign-in, for the
// browser that started it to keep, and the plex.tv page where the person
// approves it.
func (s *Service) Start(ctx context.Context) (flowID, authURL string, err error) {
	flowID, authURL, err = s.start(ctx)
	switch {
	case errors.Is(err, ErrTooManySignIns):
		s.metrics.ended(signInRateLimited)
	case err != nil:
		s.metrics.ended(signInFailed)
	}
	return flowID, authURL, err
}

func (s *Service) start(ctx context.Context) (flowID, authURL string, err error) {
	s.mu.Lock()
	now := s.now()
	for id, f := range s.flows {
		if now.Sub(f.started) > flowTTL {
			delete(s.flows, id)
		}
	}
	full := len(s.flows) >= maxFlows
	s.mu.Unlock()
	if full {
		return "", "", ErrTooManySignIns
	}

	client, err := s.plex(ctx)
	if err != nil {
		return "", "", err
	}
	pin, err := client.CreatePin(ctx)
	if err != nil {
		return "", "", err
	}
	flowID, err = randomToken()
	if err != nil {
		return "", "", fmt.Errorf("making a sign-in id: %w", err)
	}
	s.mu.Lock()
	s.flows[flowID] = flow{pinID: pin.ID, started: now}
	s.mu.Unlock()
	return flowID, client.AuthURL(pin), nil
}

// Status of a sign-in.
const (
	StatusWaiting  = "waiting"   // not approved at plex.tv yet
	StatusSignedIn = "signed_in" // let in
	StatusRefused  = "refused"   // approved, but not let in; or expired
)

// Result is where a sign-in stands.
type Result struct {
	Status string
	// Message says why, in words for the person, when Refused.
	Message string
	// User and SessionToken are set when SignedIn. The token goes in the
	// browser's cookie and nowhere else.
	User         User
	SessionToken string
	// blocked marks a refusal of someone an admin has blocked.
	blocked bool
}

func refused(format string, args ...any) Result {
	return Result{Status: StatusRefused, Message: fmt.Sprintf(format, args...)}
}

// Check asks whether the sign-in named by flowID has been approved, and
// when it has, decides whether the person is let in.
//
// fromLocal says the browser is on the app's own network. Until a Plex
// server's owner has claimed the app, only a browser there may do so.
func (s *Service) Check(ctx context.Context, flowID string, fromLocal bool) (Result, error) {
	s.mu.Lock()
	f, ok := s.flows[flowID]
	if ok && s.now().Sub(f.started) > flowTTL {
		delete(s.flows, flowID)
		ok = false
	}
	s.mu.Unlock()
	if !ok || flowID == "" {
		s.metrics.ended(signInExpired)
		return refused("The sign-in took too long. Start again."), nil
	}

	client, err := s.plex(ctx)
	if err != nil {
		return Result{}, err
	}
	token, err := client.PinToken(ctx, f.pinID)
	if errors.Is(err, plexid.ErrPinGone) {
		s.dropFlow(flowID)
		s.metrics.ended(signInExpired)
		return refused("The sign-in took too long. Start again."), nil
	}
	if err != nil {
		return Result{}, err
	}
	if token == "" {
		return Result{Status: StatusWaiting}, nil
	}

	// Approved: the sign-in is used up whatever happens next.
	s.dropFlow(flowID)
	res, err := s.signIn(ctx, client, token, fromLocal)
	s.metrics.ended(signInOutcome(res, err))
	return res, err
}

func (s *Service) dropFlow(flowID string) {
	s.mu.Lock()
	delete(s.flows, flowID)
	s.mu.Unlock()
}

// signIn decides whether the account behind token is let in. The token is
// used for the two questions below and then dropped; it is never stored.
func (s *Service) signIn(ctx context.Context, client *plexid.Client, token string, fromLocal bool) (Result, error) {
	account, err := client.Account(ctx, token)
	if err != nil {
		return Result{}, err
	}
	servers, err := client.Servers(ctx, token)
	if err != nil {
		return Result{}, err
	}

	serverID, err := s.setting(ctx, keyServerID)
	if err != nil {
		return Result{}, err
	}
	if serverID == "" {
		res, claimed, err := s.claim(ctx, account, servers, fromLocal)
		if err != nil || !claimed {
			return res, err
		}
		if serverID, err = s.setting(ctx, keyServerID); err != nil {
			return Result{}, err
		}
	}

	var server *plexid.Server
	for i := range servers {
		if servers[i].MachineID == serverID {
			server = &servers[i]
		}
	}
	if server == nil {
		name, _ := s.setting(ctx, keyServerName)
		s.logger.Info("sign-in refused: no access to the Plex server", "account", account.ID)
		return refused("Your Plex account does not have access to %s. Ask its owner to share it with you, then sign in again.", orDefault(name, "this Plex server")), nil
	}

	now := stamp(s.now())
	role := RoleRequester
	if server.Owned {
		role = RoleAdmin
	}
	existing, err := s.q.GetUserByPlexAccount(ctx, account.ID)
	var row dbgen.User
	switch {
	case errors.Is(err, sql.ErrNoRows):
		row, err = s.q.CreateUser(ctx, dbgen.CreateUserParams{
			ID: uuid.NewString(), PlexAccountID: account.ID, Name: account.Name, AvatarUrl: account.AvatarURL,
			Role: role, CreatedAt: now, LastSeenAt: now,
		})
		if err != nil {
			return Result{}, fmt.Errorf("storing the new person: %w", err)
		}
		s.logger.Info("new person signed in", "name", account.Name, "role", role)
	case err != nil:
		return Result{}, fmt.Errorf("loading the person: %w", err)
	default:
		if existing.Blocked {
			s.logger.Info("sign-in refused: blocked", "name", existing.Name)
			res := refused("Your access has been turned off. Ask the owner of %s.", orDefault(server.Name, "the Plex server"))
			res.blocked = true
			return res, nil
		}
		// The server's owner is always an admin. Anyone else keeps the
		// role an admin gave them.
		if !server.Owned {
			role = existing.Role
		}
		row, err = s.q.UpdateUserSeen(ctx, dbgen.UpdateUserSeenParams{
			Name: account.Name, AvatarUrl: account.AvatarURL, Role: role, LastSeenAt: now, ID: existing.ID,
		})
		if err != nil {
			return Result{}, fmt.Errorf("updating the person: %w", err)
		}
	}

	session, err := randomToken()
	if err != nil {
		return Result{}, fmt.Errorf("making a session: %w", err)
	}
	if err := s.q.CreateSession(ctx, dbgen.CreateSessionParams{
		TokenHash: hashToken(session), UserID: row.ID, CreatedAt: now, ExpiresAt: stamp(s.now().Add(SessionTTL)),
	}); err != nil {
		return Result{}, fmt.Errorf("storing the session: %w", err)
	}
	_ = s.q.DeleteExpiredSessions(ctx, now)
	return Result{Status: StatusSignedIn, User: toUser(row), SessionToken: session}, nil
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// claim makes the signing-in account's Plex server the app's, when the
// app has none yet. It returns claimed false with the reason when this
// account or this browser may not do that.
func (s *Service) claim(ctx context.Context, account plexid.Account, servers []plexid.Server, fromLocal bool) (Result, bool, error) {
	var owned []plexid.Server
	for _, sv := range servers {
		if sv.Owned {
			owned = append(owned, sv)
		}
	}
	const notSetUp = "This app has not been set up yet. The owner of the Plex server has to sign in first"
	if len(owned) == 0 {
		return refused(notSetUp + "."), false, nil
	}
	// Whoever claims the app runs it, so a stranger who finds it first
	// on the internet must not be able to.
	if !fromLocal {
		s.logger.Warn("sign-in refused: first setup attempted from outside the local network", "account", account.ID)
		return refused(notSetUp + ", from a device on the same network as the app."), false, nil
	}

	chosen := owned[0]
	if want := strings.TrimSpace(s.opts.ServerName); want != "" {
		found := false
		for _, sv := range owned {
			if strings.EqualFold(sv.Name, want) || sv.MachineID == want {
				chosen, found = sv, true
			}
		}
		if !found {
			return refused("Your Plex account does not own a server called %q. It owns: %s.", want, serverNames(owned)), false, nil
		}
	} else if len(owned) > 1 {
		return refused("Your Plex account owns several servers (%s). Set HAIL_PLEX_SERVER to the name of the one to use, restart the app, and sign in again.", serverNames(owned)), false, nil
	}

	now := stamp(s.now())
	n, err := s.q.SetSettingIfUnset(ctx, dbgen.SetSettingIfUnsetParams{Key: keyServerID, Value: chosen.MachineID, UpdatedAt: now})
	if err != nil {
		return Result{}, false, fmt.Errorf("saving the Plex server: %w", err)
	}
	if n == 1 {
		// Someone signing in at the same moment may have claimed it
		// first; only the winner names the server.
		if err := s.q.SetSetting(ctx, dbgen.SetSettingParams{Key: keyServerName, Value: chosen.Name, UpdatedAt: now}); err != nil {
			return Result{}, false, fmt.Errorf("saving the Plex server's name: %w", err)
		}
		s.logger.Info("app set up", "plex_server", chosen.Name, "owner", account.Name)
	}
	return Result{}, true, nil
}

func serverNames(list []plexid.Server) string {
	names := make([]string, 0, len(list))
	for _, sv := range list {
		names = append(names, sv.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SessionUser returns the person a session cookie belongs to. It is false
// for an unknown or expired session and for a blocked person.
func (s *Service) SessionUser(ctx context.Context, token string) (User, bool) {
	if token == "" {
		return User{}, false
	}
	row, err := s.q.GetSessionUser(ctx, dbgen.GetSessionUserParams{TokenHash: hashToken(token), ExpiresAt: stamp(s.now())})
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.logger.Warn("could not look up a session", "error", err)
		}
		return User{}, false
	}
	return toUser(row), true
}

// SignOut ends a session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.q.DeleteSession(ctx, hashToken(token))
}

// List returns everyone who has signed in, admins first.
func (s *Service) List(ctx context.Context) ([]User, error) {
	rows, err := s.q.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing people: %w", err)
	}
	out := make([]User, 0, len(rows))
	for _, r := range rows {
		out = append(out, toUser(r))
	}
	return out, nil
}

// InvalidChangeError says why a change to a person was not made, in words
// for the admin.
type InvalidChangeError struct{ Reason string }

func (e InvalidChangeError) Error() string { return e.Reason }

// SetAccess changes a person's role, whether they are blocked, or both
// (nil leaves one as it is). actorID is the admin making the change, who
// cannot change themselves: that keeps at least one admin.
func (s *Service) SetAccess(ctx context.Context, actorID, id string, role *string, blocked *bool) (User, error) {
	if id == actorID {
		return User{}, InvalidChangeError{"You cannot change your own access."}
	}
	row, err := s.q.GetUser(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("loading the person: %w", err)
	}
	newRole, newBlocked := row.Role, row.Blocked
	if role != nil {
		if *role != RoleAdmin && *role != RoleRequester {
			return User{}, InvalidChangeError{"A role is admin or requester."}
		}
		newRole = *role
	}
	if blocked != nil {
		newBlocked = *blocked
	}
	updated, err := s.q.UpdateUserAccess(ctx, dbgen.UpdateUserAccessParams{Role: newRole, Blocked: newBlocked, ID: id})
	if err != nil {
		return User{}, fmt.Errorf("saving the change: %w", err)
	}
	if newBlocked {
		if err := s.q.DeleteUserSessions(ctx, id); err != nil {
			return User{}, fmt.Errorf("ending their sessions: %w", err)
		}
	}
	s.logger.Info("access changed", "name", updated.Name, "role", updated.Role, "blocked", updated.Blocked)
	return toUser(updated), nil
}
