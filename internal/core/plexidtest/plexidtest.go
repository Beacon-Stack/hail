// Package plexidtest is a stand-in for plex.tv in tests. Its answers have
// the shape of the real ones (checked against plex.tv in December 2026):
// a pin's authToken is null until approved, an account has id, username,
// title, friendlyName and thumb, and the resource list mixes servers with
// players and marks each as owned or not.
package plexidtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Person is a Plex account the fake knows.
type Person struct {
	ID   int64
	Name string
	// Owns and SharedWith are machine ids of servers.
	Owns       []string
	SharedWith []string
}

// Server is the fake plex.tv.
type Server struct {
	*httptest.Server

	mu      sync.Mutex
	people  map[string]Person // by token
	pins    map[int64]string  // pin id -> token once approved ("" waiting)
	nextPin int64
	// Fail makes every request to a path with this prefix answer 500.
	Fail string
	// ClientIDs lists the client identifier of each request, in order.
	ClientIDs []string
}

// New starts a fake plex.tv with nobody in it.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{people: map[string]Person{}, pins: map[int64]string{}, nextPin: 1000}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Add makes a person known under a token.
func (s *Server) Add(token string, p Person) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.people[token] = p
}

// Remove forgets a token, as when a person signs the app out at plex.tv.
func (s *Server) Remove(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.people, token)
}

// Approve is the person approving a pin in their browser.
func (s *Server) Approve(pinID int64, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins[pinID] = token
}

// ApproveLatest approves the most recently created pin.
func (s *Server) ApproveLatest(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pins[s.nextPin] = token
}

// Expire makes plex.tv forget a pin.
func (s *Server) Expire(pinID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pins, pinID)
}

// LatestPin is the id of the most recently created pin.
func (s *Server) LatestPin() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextPin
}

// SetFail sets Fail.
func (s *Server) SetFail(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Fail = prefix
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ClientIDs = append(s.ClientIDs, r.Header.Get("X-Plex-Client-Identifier"))

	if s.Fail != "" && strings.HasPrefix(r.URL.Path, s.Fail) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }

	switch {
	case r.URL.Path == "/api/v2/pins" && r.Method == http.MethodPost:
		s.nextPin++
		s.pins[s.nextPin] = ""
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{"id": s.nextPin, "code": fmt.Sprintf("code%d", s.nextPin), "authToken": nil, "expiresIn": 1800})

	case strings.HasPrefix(r.URL.Path, "/api/v2/pins/") && r.Method == http.MethodGet:
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/v2/pins/"), 10, 64)
		token, ok := s.pins[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			write(map[string]any{"errors": []any{map[string]any{"code": 1020, "message": "Code not found or expired"}}})
			return
		}
		var auth any
		if token != "" {
			auth = token
		}
		write(map[string]any{"id": id, "code": fmt.Sprintf("code%d", id), "authToken": auth})

	case r.URL.Path == "/api/v2/user":
		p, ok := s.people[r.Header.Get("X-Plex-Token")]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		write(map[string]any{
			"id": p.ID, "uuid": "u" + strconv.FormatInt(p.ID, 10), "username": strings.ToLower(p.Name),
			"title": p.Name, "friendlyName": p.Name, "email": strings.ToLower(p.Name) + "@example.com",
			"thumb": "https://plex.tv/users/" + strconv.FormatInt(p.ID, 10) + "/avatar",
		})

	case r.URL.Path == "/api/v2/resources":
		p, ok := s.people[r.Header.Get("X-Plex-Token")]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		list := []map[string]any{
			{"name": "Living Room TV", "clientIdentifier": "player-1", "provides": "client,player", "owned": true},
		}
		for _, id := range p.Owns {
			list = append(list, map[string]any{"name": "Server " + id, "clientIdentifier": id, "provides": "server", "owned": true})
		}
		for _, id := range p.SharedWith {
			list = append(list, map[string]any{"name": "Server " + id, "clientIdentifier": id, "provides": "server", "owned": false})
		}
		write(list)

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}
