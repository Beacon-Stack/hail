package middleware

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/beacon-stack/hail/internal/core/users"
)

// SessionCookieName is the browser session cookie.
const SessionCookieName = "hail_session"

// flowCookieName holds the secret naming a sign-in in progress, so only
// the browser that started a sign-in can finish it.
const flowCookieName = "hail_signin"

// flowCookieTTL matches how long plex.tv keeps a sign-in open.
const flowCookieTTL = 15 * time.Minute

// Identity is who a request is from.
type Identity struct {
	// User is the person. For a request made with the API key it is a
	// stand-in admin with no id.
	User users.User
	// ViaAPIKey is true for a script or another service, false for a
	// person in a browser.
	ViaAPIKey bool
}

type identityKey struct{}

// IdentityFrom returns who the request is from. It is false outside the
// routes behind Require.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(identityKey{}).(Identity)
	return id, ok
}

// Auth decides who a request is from. Everyone signs in with Plex, on the
// local network too: unlike the other Beacon apps this one is meant for
// people who are not its owner, so being nearby proves nothing.
type Auth struct {
	apiKey  string
	users   *users.Service
	trust   NetworkTrust
	limiter *loginLimiter
	logger  *slog.Logger
}

// NewAuth creates the authenticator. apiKey is the admin key scripts send
// as X-Api-Key; empty disables it.
func NewAuth(apiKey string, svc *users.Service, trust NetworkTrust, logger *slog.Logger) *Auth {
	return &Auth{apiKey: apiKey, users: svc, trust: trust, limiter: newLoginLimiter(time.Now), logger: logger}
}

func (a *Auth) identify(r *http.Request) (Identity, bool) {
	if key := r.Header.Get("X-Api-Key"); key != "" && a.apiKey != "" {
		if subtle.ConstantTimeCompare([]byte(key), []byte(a.apiKey)) == 1 {
			return Identity{User: users.User{Name: "API key", Role: users.RoleAdmin}, ViaAPIKey: true}, true
		}
		return Identity{}, false
	}
	if c, err := r.Cookie(SessionCookieName); err == nil {
		if u, ok := a.users.SessionUser(r.Context(), c.Value); ok {
			return Identity{User: u}, true
		}
	}
	return Identity{}, false
}

// Require lets a request through only when it comes from a signed-in
// person or carries the API key.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.identify(r)
		if !ok {
			writeAuthError(w, http.StatusUnauthorized, "Sign in first.")
			return
		}
		// A cookie is sent by the browser whatever page made the
		// request, so a request riding on one must come from this app's
		// own pages.
		if !id.ViaAPIKey && !crossSiteSafe(r) {
			writeAuthError(w, http.StatusForbidden, "This request came from another site.")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, id)))
	})
}

// RequireAdmin is for routes behind Require that are not huma operations
// (which have their own rule, see v1.AdminUnlessForEveryone).
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := IdentityFrom(r.Context()); !ok || !id.User.IsAdmin() {
			writeAuthError(w, http.StatusForbidden, "Only an admin can do that.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// crossSiteSafe reports whether a request that relies on ambient
// credentials came from our own UI rather than another site.
//
// Browsers only send Sec-Fetch-Site to secure origins (HTTPS or
// localhost), so over plain http://<LAN-IP> it is usually absent. Then
// Origin decides, for EVERY method: a WebSocket handshake is a GET, and
// browsers always send Origin on it. A request with no Origin at all
// isn't a cross-site browser request (top-level navigations and
// same-origin GETs omit it; non-browser clients aren't ambient).
func crossSiteSafe(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
	default: // "same-site", "cross-site", or anything unexpected
		return false
	}
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func writeAuthError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, "application/problem+json", map[string]any{
		"status": status,
		"title":  http.StatusText(status),
		"detail": detail,
	})
}

func writeJSON(w http.ResponseWriter, status int, contentType string, body any) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type userBody struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url,omitempty"`
	Role      string `json:"role"`
}

// MeHandler tells the UI who is signed in, and whether the app has been
// set up. Open to everyone: it is how the UI decides to show the sign-in
// page.
//
//	GET /api/v1/auth/me
func (a *Auth) MeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setup, err := a.users.Setup(r.Context())
		if err != nil {
			a.logger.Error("could not load the setup state", "error", err)
			writeAuthError(w, http.StatusInternalServerError, "Could not load the app's settings.")
			return
		}
		body := map[string]any{
			"signed_in":   false,
			"set_up":      setup.Claimed,
			"plex_server": setup.ServerName,
		}
		if id, ok := a.identify(r); ok && !id.ViaAPIKey {
			body["signed_in"] = true
			body["user"] = userBody{ID: id.User.ID, Name: id.User.Name, AvatarURL: id.User.AvatarURL, Role: id.User.Role}
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	}
}

// StartHandler begins a sign-in with Plex and answers with the plex.tv
// page where the person approves it.
//
//	POST /api/v1/auth/plex/start
func (a *Auth) StartHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !crossSiteSafe(r) {
			writeAuthError(w, http.StatusForbidden, "This request came from another site.")
			return
		}
		if ok, wait := a.limiter.allow(clientAddr(r, a.trust)); !ok {
			a.users.SignInRateLimited()
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			writeAuthError(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a moment and try again.")
			return
		}
		flowID, authURL, err := a.users.Start(r.Context())
		if errors.Is(err, users.ErrTooManySignIns) {
			writeAuthError(w, http.StatusServiceUnavailable, "Too many sign-ins are in progress. Try again in a few minutes.")
			return
		}
		if err != nil {
			a.logger.Warn("could not start a sign-in", "error", err)
			writeAuthError(w, http.StatusBadGateway, "Could not reach plex.tv to start signing in. Try again.")
			return
		}
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the scheme; plain http on a home network must still work
			Name: flowCookieName, Value: flowID, Path: "/api/v1/auth", MaxAge: int(flowCookieTTL.Seconds()),
			HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
		})
		writeJSON(w, http.StatusOK, "application/json", map[string]any{"auth_url": authURL})
	}
}

// CheckHandler reports whether the sign-in this browser started has been
// approved, and signs the person in when it has.
//
//	POST /api/v1/auth/plex/check
func (a *Auth) CheckHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !crossSiteSafe(r) {
			writeAuthError(w, http.StatusForbidden, "This request came from another site.")
			return
		}
		c, err := r.Cookie(flowCookieName)
		if err != nil {
			writeJSON(w, http.StatusOK, "application/json", map[string]any{
				"status": users.StatusRefused, "message": "The sign-in took too long. Start again.",
			})
			return
		}
		res, err := a.users.Check(r.Context(), c.Value, a.trust.localBypassAllowed(r))
		if err != nil {
			a.logger.Warn("could not check a sign-in", "error", err)
			writeAuthError(w, http.StatusBadGateway, "Could not reach plex.tv to finish signing in. Try again.")
			return
		}
		body := map[string]any{"status": res.Status}
		if res.Status != users.StatusWaiting {
			clearCookie(w, r, flowCookieName, "/api/v1/auth")
		}
		switch res.Status {
		case users.StatusRefused:
			body["message"] = res.Message
		case users.StatusSignedIn:
			http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the scheme; plain http on a home network must still work
				Name: SessionCookieName, Value: res.SessionToken, Path: "/", MaxAge: int(users.SessionTTL.Seconds()),
				HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
			})
			body["user"] = userBody{ID: res.User.ID, Name: res.User.Name, AvatarURL: res.User.AvatarURL, Role: res.User.Role}
		}
		writeJSON(w, http.StatusOK, "application/json", body)
	}
}

// LogoutHandler ends the browser's session.
//
//	POST /api/v1/auth/logout
func (a *Auth) LogoutHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !crossSiteSafe(r) {
			writeAuthError(w, http.StatusForbidden, "This request came from another site.")
			return
		}
		if c, err := r.Cookie(SessionCookieName); err == nil {
			if err := a.users.SignOut(r.Context(), c.Value); err != nil {
				a.logger.Warn("could not end a session", "error", err)
			}
		}
		clearCookie(w, r, SessionCookieName, "/")
		w.WriteHeader(http.StatusNoContent)
	}
}

func clearCookie(w http.ResponseWriter, r *http.Request, name, path string) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the scheme; plain http on a home network must still work
		Name: name, Value: "", Path: path, MaxAge: -1,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode,
	})
}
