// Package plexid signs people in with their Plex account. It talks to
// plex.tv only: it creates a sign-in pin, learns whose account approved
// it, and lists the Plex servers that account can use.
package plexid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is plex.tv's API.
const DefaultBaseURL = "https://plex.tv"

// authPage is where a person approves a pin.
const authPage = "https://app.plex.tv/auth"

// ErrUnauthorized is returned when plex.tv refuses a token.
var ErrUnauthorized = errors.New("plex.tv refused the token")

// ErrPinGone is returned for a pin plex.tv no longer knows: it expired or
// never existed.
var ErrPinGone = errors.New("the sign-in request expired")

const maxBody = 4 << 20

// Client talks to plex.tv as one installed copy of this app.
type Client struct {
	baseURL string
	// clientID names this installation to plex.tv. It must stay the same
	// between creating a pin and checking it.
	clientID string
	product  string
	http     *http.Client
	metrics  *Metrics
}

// New returns a client. baseURL is DefaultBaseURL outside tests; a nil
// httpClient gets a 20 second timeout.
func New(baseURL, clientID, product string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), clientID: clientID, product: product, http: httpClient}
}

// do makes one call to plex.tv; name is what the metrics call it.
func (c *Client) do(ctx context.Context, name, method, path, token string, out any) error {
	start := time.Now()
	err := c.send(ctx, method, path, token, out)
	c.metrics.called(name, time.Since(start), err)
	return err
}

func (c *Client) send(ctx context.Context, method, path, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("plex.tv: building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Client-Identifier", c.clientID)
	req.Header.Set("X-Plex-Product", c.product)
	if token != "" {
		// In a header, so it is never part of a URL in an error or a log.
		req.Header.Set("X-Plex-Token", token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("plex.tv: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return ErrPinGone
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("plex.tv: %s answered %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("plex.tv: reading the answer from %s: %w", path, err)
	}
	return nil
}

// Pin is a sign-in request waiting for a person to approve it.
type Pin struct {
	ID   int64
	Code string
}

// CreatePin starts a sign-in.
func (c *Client) CreatePin(ctx context.Context) (Pin, error) {
	var body struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := c.do(ctx, callCreatePin, http.MethodPost, "/api/v2/pins?strong=true", "", &body); err != nil {
		return Pin{}, err
	}
	if body.ID == 0 || body.Code == "" {
		return Pin{}, errors.New("plex.tv: the sign-in request came back empty")
	}
	return Pin{ID: body.ID, Code: body.Code}, nil
}

// AuthURL is the plex.tv page where the person approves the pin.
func (c *Client) AuthURL(pin Pin) string {
	q := url.Values{}
	q.Set("clientID", c.clientID)
	q.Set("code", pin.Code)
	q.Set("context[device][product]", c.product)
	return authPage + "#?" + q.Encode()
}

// PinToken returns the account token once the pin has been approved, and
// "" while it is still waiting. ErrPinGone means it expired.
func (c *Client) PinToken(ctx context.Context, pinID int64) (string, error) {
	var body struct {
		AuthToken *string `json:"authToken"`
	}
	if err := c.do(ctx, callCheckPin, http.MethodGet, "/api/v2/pins/"+strconv.FormatInt(pinID, 10), "", &body); err != nil {
		return "", err
	}
	if body.AuthToken == nil {
		return "", nil
	}
	return *body.AuthToken, nil
}

// Account is a Plex account.
type Account struct {
	ID int64
	// Name is what to call the person: their display name, or failing
	// that their username.
	Name      string
	AvatarURL string
}

// Account returns the account a token belongs to.
func (c *Client) Account(ctx context.Context, token string) (Account, error) {
	var body struct {
		ID           int64  `json:"id"`
		Username     string `json:"username"`
		Title        string `json:"title"`
		FriendlyName string `json:"friendlyName"`
		Thumb        string `json:"thumb"`
	}
	if err := c.do(ctx, callAccount, http.MethodGet, "/api/v2/user", token, &body); err != nil {
		return Account{}, err
	}
	if body.ID == 0 {
		return Account{}, errors.New("plex.tv: the account came back without an id")
	}
	name := body.FriendlyName
	for _, alt := range []string{body.Title, body.Username} {
		if name == "" {
			name = alt
		}
	}
	return Account{ID: body.ID, Name: name, AvatarURL: body.Thumb}, nil
}

// Server is a Plex Media Server an account can use.
type Server struct {
	// MachineID is the server's own identifier, the same for everyone.
	MachineID string
	Name      string
	// Owned is true when the account is the server's owner, false when
	// the server is shared with it.
	Owned bool
}

// Servers lists the Plex servers the token's account owns or has been
// given access to.
func (c *Client) Servers(ctx context.Context, token string) ([]Server, error) {
	var body []struct {
		Name             string `json:"name"`
		ClientIdentifier string `json:"clientIdentifier"`
		Provides         string `json:"provides"`
		Owned            bool   `json:"owned"`
	}
	if err := c.do(ctx, callServers, http.MethodGet, "/api/v2/resources?includeHttps=1", token, &body); err != nil {
		return nil, err
	}
	var out []Server
	for _, r := range body {
		// The list also holds players and other devices.
		isServer := false
		for _, p := range strings.Split(r.Provides, ",") {
			isServer = isServer || strings.TrimSpace(p) == "server"
		}
		if isServer && r.ClientIdentifier != "" {
			out = append(out, Server{MachineID: r.ClientIdentifier, Name: r.Name, Owned: r.Owned})
		}
	}
	return out, nil
}
