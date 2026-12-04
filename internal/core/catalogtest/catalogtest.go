// Package catalogtest stands in for Prism and Pilot in tests. Its answers
// have the shape of the real ones (checked against both on 2026-12-04):
// discover lists carry tmdb_id, title, year, overview, poster_path and
// rating; Prism lists its movies under "movies" with status and
// availability; Pilot lists series with episode and file counts and
// answers /series/{id}/seasons with a bare array.
package catalogtest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/beacon-stack/requests/internal/core/catalog"
)

// Keys the fakes insist on. Tests check these never reach a response.
const (
	PrismKey = "prism-secret-key"
	PilotKey = "pilot-secret-key"
)

// Title is a movie or show the fake knows from "TMDB".
type Title struct {
	TMDBID int
	Title  string
	Year   int
	// Seasons maps season number to episode count (shows).
	Seasons map[int]int
}

// InLibrary is a title the app has.
type InLibrary struct {
	TMDBID int
	// Movies: Prism's status, "downloaded" when it has the file.
	Status string
	// Shows: files on disk per season.
	Files map[int]int
}

// App is a fake Prism or Pilot.
type App struct {
	*httptest.Server
	kind catalog.Kind
	key  string

	mu      sync.Mutex
	titles  []Title
	library []InLibrary
	down    bool
	// Calls counts requests by path.
	Calls map[string]int
}

func newApp(t *testing.T, kind catalog.Kind, key string, titles []Title) *App {
	t.Helper()
	a := &App{kind: kind, key: key, titles: titles, Calls: map[string]int{}}
	a.Server = httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.Close)
	return a
}

// Prism starts a fake Prism that finds the given movies.
func Prism(t *testing.T, titles ...Title) *App { return newApp(t, catalog.Movie, PrismKey, titles) }

// Pilot starts a fake Pilot that finds the given shows.
func Pilot(t *testing.T, titles ...Title) *App { return newApp(t, catalog.Show, PilotKey, titles) }

// Have puts titles in the app's library, replacing what was there.
func (a *App) Have(items ...InLibrary) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.library = items
}

// SetDown makes every request fail.
func (a *App) SetDown(down bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.down = down
}

// Count is how many requests a path has had.
func (a *App) Count(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.Calls[path]
}

// Locator finds the two fakes; nil for one that is not installed.
func Locator(prism, pilot *App) catalog.Locator {
	return func(_ context.Context, kind catalog.Kind) (catalog.App, error) {
		app := prism
		if kind == catalog.Show {
			app = pilot
		}
		if app == nil {
			return catalog.App{}, catalog.ErrNoApp
		}
		return catalog.App{URL: app.URL, APIKey: app.key}, nil
	}
}

func libraryID(tmdbID int) string { return "lib-" + strconv.Itoa(tmdbID) }

func (a *App) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Calls[r.URL.Path]++
	if a.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if r.Header.Get("X-Api-Key") != a.key {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	listItem := func(t Title) map[string]any {
		return map[string]any{
			"tmdb_id": t.TMDBID, "title": t.Title, "year": t.Year, "overview": "About " + t.Title + ".",
			"poster_path": "/poster" + strconv.Itoa(t.TMDBID) + ".jpg", "rating": 7.5,
		}
	}
	find := func(id int) *Title {
		for i := range a.titles {
			if a.titles[i].TMDBID == id {
				return &a.titles[i]
			}
		}
		return nil
	}
	path := r.URL.Path

	switch {
	case path == "/api/v1/discover/search" || path == "/api/v1/discover/browse":
		q := strings.ToLower(r.URL.Query().Get("q"))
		results := []map[string]any{}
		for _, t := range a.titles {
			if path == "/api/v1/discover/browse" || strings.Contains(strings.ToLower(t.Title), q) {
				results = append(results, listItem(t))
			}
		}
		write(map[string]any{"results": results, "page": 1, "total_pages": 1})

	case path == "/api/v1/movies" && a.kind == catalog.Movie:
		movies := []map[string]any{}
		for _, l := range a.library {
			availability := "wanted"
			if l.Status == "downloaded" {
				availability = "available"
			}
			movies = append(movies, map[string]any{"id": libraryID(l.TMDBID), "tmdb_id": l.TMDBID, "status": l.Status, "availability": availability})
		}
		if r.URL.Query().Get("page") != "1" {
			movies = []map[string]any{}
		}
		write(map[string]any{"movies": movies, "total": len(a.library), "page": 1, "per_page": 250})

	case path == "/api/v1/series" && a.kind == catalog.Show:
		series := []map[string]any{}
		for _, l := range a.library {
			episodes, files := 0, 0
			if t := find(l.TMDBID); t != nil {
				for n, count := range t.Seasons {
					if n > 0 {
						episodes += count
					}
				}
			}
			for n, count := range l.Files {
				if n > 0 {
					files += count
				}
			}
			series = append(series, map[string]any{"id": libraryID(l.TMDBID), "tmdb_id": l.TMDBID, "episode_count": episodes, "episode_file_count": files})
		}
		if r.URL.Query().Get("page") != "1" {
			series = []map[string]any{}
		}
		write(map[string]any{"series": series, "total": len(a.library), "page": 1, "per_page": 250})

	case strings.HasPrefix(path, "/api/v1/series/") && strings.HasSuffix(path, "/seasons"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/series/"), "/seasons")
		for _, l := range a.library {
			if libraryID(l.TMDBID) != id {
				continue
			}
			seasons := []map[string]any{}
			if t := find(l.TMDBID); t != nil {
				for n, count := range t.Seasons {
					seasons = append(seasons, map[string]any{"season_number": n, "episode_count": count, "episode_file_count": l.Files[n]})
				}
			}
			write(seasons)
			return
		}
		w.WriteHeader(http.StatusNotFound)

	case strings.HasPrefix(path, "/api/v1/discover/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(path, "/api/v1/discover/"))
		t := find(id)
		if t == nil {
			w.WriteHeader(http.StatusNotFound)
			write(map[string]any{"status": 404, "title": "Not Found"})
			return
		}
		body := listItem(*t)
		body["backdrop_path"] = "/backdrop.jpg"
		body["genres"] = []string{"Drama"}
		cast := []map[string]any{}
		for i := 0; i < 15; i++ {
			cast = append(cast, map[string]any{"id": i, "name": "Actor " + strconv.Itoa(i), "character": "Part " + strconv.Itoa(i), "profile_path": "/p.jpg"})
		}
		body["cast"] = cast
		if a.kind == catalog.Movie {
			body["runtime_minutes"] = 120
			body["release_date"] = strconv.Itoa(t.Year) + "-05-01"
		} else {
			body["network"] = "HBO"
			body["status"] = "continuing"
			seasons := []map[string]any{}
			for n := 0; n <= 20; n++ {
				if count, ok := t.Seasons[n]; ok {
					seasons = append(seasons, map[string]any{"season_number": n, "episode_count": count, "air_date": "2020-01-01"})
				}
			}
			body["seasons"] = seasons
		}
		write(body)

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}
