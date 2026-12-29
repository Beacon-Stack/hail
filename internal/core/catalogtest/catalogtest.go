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

	"github.com/beacon-stack/hail/internal/core/catalog"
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
	// Unaired maps season number to how many of its last episodes have
	// not aired yet.
	Unaired map[int]int
}

// InLibrary is a title the app has.
type InLibrary struct {
	TMDBID int
	// Movies: Prism's status, "downloaded" when it has the file.
	Status string
	// Shows: files on disk per season (its first episodes).
	Files map[int]int
	// Shows: seasons Pilot is monitoring.
	Monitored map[int]bool
	// Shows: the series itself is switched off.
	Unmonitored bool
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
	// libraries is what GET /libraries answers (Prism).
	libraries []map[string]any
	// monitored is which library movies are monitored, by TMDB id.
	monitored map[int]bool
	// failAdd makes adding a movie fail with this message.
	failAdd string
	// Calls counts requests by path.
	Calls map[string]int
	// lastBrowse is the query of the latest /discover/browse.
	lastBrowse string
}

// LastBrowse is the query string of the latest browse the app was asked
// for, keys in order ("category=popular&page=2").
func (a *App) LastBrowse() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastBrowse
}

func newApp(t *testing.T, kind catalog.Kind, key string, titles []Title) *App {
	t.Helper()
	a := &App{kind: kind, key: key, titles: titles, Calls: map[string]int{}, monitored: map[int]bool{}}
	a.libraries = []map[string]any{{"id": "library-1", "name": "movies", "default_quality_profile_id": "profile-any"}}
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

// SetLibraries replaces Prism's libraries: each pair is a name and its
// default quality profile id.
func (a *App) SetLibraries(pairs ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.libraries = nil
	for i := 0; i+1 < len(pairs); i += 2 {
		a.libraries = append(a.libraries, map[string]any{"id": "library-" + pairs[i], "name": pairs[i], "default_quality_profile_id": pairs[i+1]})
	}
}

// FailAdd makes adding a movie fail with a message; "" stops that.
func (a *App) FailAdd(message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failAdd = message
}

// Import gives a library show files for the first n episodes of a
// season, as when Pilot imports them.
func (a *App) Import(tmdbID, season, n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.library {
		if a.library[i].TMDBID == tmdbID {
			if a.library[i].Files == nil {
				a.library[i].Files = map[int]int{}
			}
			a.library[i].Files[season] = n
		}
	}
}

// Show returns a copy of what the library holds of a show.
func (a *App) Show(tmdbID int) (InLibrary, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range a.library {
		if l.TMDBID == tmdbID {
			return l, true
		}
	}
	return InLibrary{}, false
}

// Download marks a library movie as downloaded, as when Prism imports it.
func (a *App) Download(tmdbID int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.library {
		if a.library[i].TMDBID == tmdbID {
			a.library[i].Status = "downloaded"
		}
	}
}

// Monitored reports whether a library movie is monitored.
func (a *App) Monitored(tmdbID int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.monitored[tmdbID]
}

// Holds reports whether the library has a title.
func (a *App) Holds(tmdbID int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range a.library {
		if l.TMDBID == tmdbID {
			return true
		}
	}
	return false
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
	a.Calls[r.Method+" "+r.URL.Path]++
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
		page := 1
		if path == "/api/v1/discover/browse" {
			a.lastBrowse = r.URL.Query().Encode()
			if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && n > 0 {
				page = n
			}
		}
		// Every browse list is three pages long.
		total := 1
		if path == "/api/v1/discover/browse" {
			total = 3
		}
		write(map[string]any{"results": results, "page": page, "total_pages": total})

	case path == "/api/v1/discover/genres":
		// Real ids: Action for movies, Drama for shows.
		if a.kind == catalog.Movie {
			write([]map[string]any{{"id": 28, "name": "Action"}, {"id": 35, "name": "Comedy"}})
		} else {
			write([]map[string]any{{"id": 18, "name": "Drama"}})
		}

	case path == "/api/v1/discover/providers":
		write([]map[string]any{{"id": 8, "name": "Netflix " + r.URL.Query().Get("region"), "logo_path": "/n.jpg"}})

	case path == "/api/v1/libraries":
		write(a.libraries)

	case path == "/api/v1/series" && r.Method == http.MethodPost:
		var in struct {
			TMDBID      int    `json:"tmdb_id"`
			LibraryID   string `json:"library_id"`
			ProfileID   string `json:"quality_profile_id"`
			MonitorType string `json:"monitor_type"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if a.failAdd != "" {
			w.WriteHeader(http.StatusInternalServerError)
			write(map[string]any{"status": 500, "detail": a.failAdd})
			return
		}
		for _, l := range a.library {
			if l.TMDBID == in.TMDBID {
				w.WriteHeader(http.StatusConflict)
				write(map[string]any{"status": 409, "detail": "series already in library"})
				return
			}
		}
		if in.LibraryID == "" || in.ProfileID == "" || find(in.TMDBID) == nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			write(map[string]any{"status": 422, "detail": "bad series"})
			return
		}
		monitored := map[int]bool{}
		if in.MonitorType == "all" {
			for n := range find(in.TMDBID).Seasons {
				monitored[n] = true
			}
		}
		a.library = append(a.library, InLibrary{TMDBID: in.TMDBID, Files: map[int]int{}, Monitored: monitored})
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{"id": libraryID(in.TMDBID), "tmdb_id": in.TMDBID})

	case strings.HasPrefix(path, "/api/v1/seasons/") && r.Method == http.MethodPut:
		// Season ids are "season-<tmdb>-<number>".
		parts := strings.Split(strings.TrimPrefix(path, "/api/v1/seasons/season-"), "-")
		var in struct {
			Monitored bool `json:"monitored"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if len(parts) == 2 {
			tmdbID, _ := strconv.Atoi(parts[0])
			n, _ := strconv.Atoi(parts[1])
			for i := range a.library {
				if a.library[i].TMDBID == tmdbID {
					if a.library[i].Monitored == nil {
						a.library[i].Monitored = map[int]bool{}
					}
					a.library[i].Monitored[n] = in.Monitored
				}
			}
		}
		write(map[string]any{"monitored": in.Monitored})

	case strings.HasPrefix(path, "/api/v1/series/lib-") && !strings.HasSuffix(path, "/seasons"):
		rest := strings.TrimPrefix(path, "/api/v1/series/lib-")
		idText, tail, _ := strings.Cut(rest, "/")
		id, _ := strconv.Atoi(idText)
		var entry *InLibrary
		for i := range a.library {
			if a.library[i].TMDBID == id {
				entry = &a.library[i]
			}
		}
		t := find(id)
		if entry == nil || t == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch {
		case tail == "search-missing" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			write(map[string]any{"queued": 1})
		case strings.HasPrefix(tail, "seasons/") && strings.HasSuffix(tail, "/episodes"):
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(tail, "seasons/"), "/episodes"))
			episodes := []map[string]any{}
			for ep := 1; ep <= t.Seasons[n]; ep++ {
				air := "2020-01-01"
				if ep > t.Seasons[n]-t.Unaired[n] {
					air = "2999-01-01"
				}
				episodes = append(episodes, map[string]any{"season_number": n, "episode_number": ep, "air_date": air, "has_file": ep <= entry.Files[n]})
			}
			write(episodes)
		case tail == "" && r.Method == http.MethodPut:
			var in struct {
				Monitored bool `json:"monitored"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			entry.Unmonitored = !in.Monitored
			write(map[string]any{"id": libraryID(id)})
		case tail == "":
			write(map[string]any{"id": libraryID(id), "title": t.Title, "monitored": !entry.Unmonitored, "library_id": "library-1", "quality_profile_id": "profile-any", "series_type": "standard"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}

	case path == "/api/v1/movies" && r.Method == http.MethodPost:
		var in struct {
			TMDBID    int    `json:"tmdb_id"`
			LibraryID string `json:"library_id"`
			ProfileID string `json:"quality_profile_id"`
			Monitored bool   `json:"monitored"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if a.failAdd != "" {
			w.WriteHeader(http.StatusInternalServerError)
			write(map[string]any{"status": 500, "detail": a.failAdd})
			return
		}
		for _, l := range a.library {
			if l.TMDBID == in.TMDBID {
				w.WriteHeader(http.StatusConflict)
				write(map[string]any{"status": 409, "detail": "movie is already in the library"})
				return
			}
		}
		if in.LibraryID == "" || in.ProfileID == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			write(map[string]any{"status": 422, "detail": "library_id and quality_profile_id are required"})
			return
		}
		a.library = append(a.library, InLibrary{TMDBID: in.TMDBID, Status: "released"})
		a.monitored[in.TMDBID] = in.Monitored
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{"id": libraryID(in.TMDBID), "tmdb_id": in.TMDBID})

	case strings.HasPrefix(path, "/api/v1/movies/lib-"):
		rest := strings.TrimPrefix(path, "/api/v1/movies/lib-")
		id, _ := strconv.Atoi(strings.TrimSuffix(rest, "/search"))
		switch {
		case strings.HasSuffix(rest, "/search") && r.Method == http.MethodPost:
			write(map[string]any{"result": "grabbed"})
		case r.Method == http.MethodPut:
			var in struct {
				Monitored bool `json:"monitored"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			a.monitored[id] = in.Monitored
			write(map[string]any{"id": libraryID(id)})
		default:
			write(map[string]any{"id": libraryID(id), "title": "T", "monitored": a.monitored[id], "library_id": "library-1", "quality_profile_id": "profile-any", "minimum_availability": "released", "tag_ids": []string{}})
		}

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
					seasons = append(seasons, map[string]any{
						"id": "season-" + strconv.Itoa(l.TMDBID) + "-" + strconv.Itoa(n), "season_number": n,
						"monitored": l.Monitored[n], "episode_count": count, "episode_file_count": l.Files[n],
					})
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
