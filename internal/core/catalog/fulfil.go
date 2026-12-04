package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// searchTimeout bounds one automatic search in Prism, which asks every
// indexer and can take a while.
const searchTimeout = 3 * time.Minute

// SetupError means the library app is reachable but an admin has to
// decide something before a title can be added. Its text is for admins.
type SetupError struct{ Reason string }

func (e SetupError) Error() string { return e.Reason }

// MovieState is what Prism holds of a movie right now, not from memory.
type MovieState struct {
	// InLibrary is false when Prism does not have the movie at all.
	InLibrary    bool
	ID           string
	Availability Availability
}

// MovieNow asks Prism afresh what it holds of a movie.
func (s *Service) MovieNow(ctx context.Context, tmdbID int) (MovieState, error) {
	s.forget(Movie)
	have, err := s.owns(ctx, Movie)
	if err != nil {
		return MovieState{}, err
	}
	o, ok := have[tmdbID]
	if !ok {
		return MovieState{Availability: NotInLibrary}, nil
	}
	return MovieState{InLibrary: true, ID: o.id, Availability: o.availability}, nil
}

// MoviesNow returns the availability of every movie in Prism, by TMDB id,
// read at most once a minute.
func (s *Service) MoviesNow(ctx context.Context) (map[int]Availability, error) {
	have, err := s.owns(ctx, Movie)
	if err != nil {
		return nil, err
	}
	out := make(map[int]Availability, len(have))
	for id, o := range have {
		out[id] = o.availability
	}
	return out, nil
}

// defaults picks where a requested title goes and at what quality. With
// one library in the app there is nothing to choose: it is that library
// and its default profile.
func (s *Service) defaults(ctx context.Context, kind Kind) (libraryID, profileID string, err error) {
	app := appName(kind)
	var libraries []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		DefaultProfileID string `json:"default_quality_profile_id"`
	}
	if err := s.get(ctx, kind, "/api/v1/libraries", nil, &libraries); err != nil {
		return "", "", err
	}
	switch len(libraries) {
	case 0:
		return "", "", SetupError{app + " has no library to put " + string(kind) + "s in. Add one in " + app + ", then retry."}
	case 1:
		if libraries[0].DefaultProfileID == "" {
			return "", "", SetupError{fmt.Sprintf("%s's library %q has no default quality profile. Set one in %s, then retry.", app, libraries[0].Name, app)}
		}
		return libraries[0].ID, libraries[0].DefaultProfileID, nil
	default:
		names := make([]string, 0, len(libraries))
		for _, l := range libraries {
			names = append(names, l.Name)
		}
		sort.Strings(names)
		return "", "", SetupError{app + " has several libraries (" + strings.Join(names, ", ") + ") and this app cannot yet be told which one requests go to."}
	}
}

// appName is the app that holds a kind, for messages to admins.
func appName(kind Kind) string {
	if kind == Show {
		return "Pilot"
	}
	return "Prism"
}

// AddMovie makes sure Prism has the movie and is looking for it, and
// returns Prism's id for it. Running it twice adds the movie once.
func (s *Service) AddMovie(ctx context.Context, tmdbID int) (string, error) {
	state, err := s.MovieNow(ctx, tmdbID)
	if err != nil {
		return "", err
	}
	if state.InLibrary {
		return state.ID, s.monitorMovie(ctx, state.ID)
	}

	libraryID, profileID, err := s.defaults(ctx, Movie)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `json:"id"`
	}
	err = s.do(ctx, Movie, http.MethodPost, "/api/v1/movies", nil, map[string]any{
		"tmdb_id": tmdbID, "library_id": libraryID, "quality_profile_id": profileID, "monitored": true,
	}, &created)
	s.forget(Movie)
	var appErr *AppError
	if errors.As(err, &appErr) && appErr.Status == http.StatusConflict {
		// Someone added it between the look and the add.
		state, err := s.MovieNow(ctx, tmdbID)
		if err != nil {
			return "", err
		}
		if !state.InLibrary {
			return "", fmt.Errorf("%w: Prism says the movie exists but does not list it", ErrUnavailable)
		}
		return state.ID, nil
	}
	if err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", fmt.Errorf("%w: Prism added the movie without saying its id", ErrUnavailable)
	}
	return created.ID, nil
}

// monitorMovie switches monitoring on for a movie Prism already has, so
// it keeps looking. Prism's update replaces the whole record, so the
// rest is sent back as it was.
func (s *Service) monitorMovie(ctx context.Context, id string) error {
	path := "/api/v1/movies/" + url.PathEscape(id)
	var m struct {
		Title               string   `json:"title"`
		Monitored           bool     `json:"monitored"`
		LibraryID           string   `json:"library_id"`
		QualityProfileID    string   `json:"quality_profile_id"`
		MinimumAvailability string   `json:"minimum_availability"`
		TagIDs              []string `json:"tag_ids"`
	}
	if err := s.get(ctx, Movie, path, nil, &m); err != nil {
		return err
	}
	if m.Monitored {
		return nil
	}
	return s.do(ctx, Movie, http.MethodPut, path, nil, map[string]any{
		"title": m.Title, "monitored": true, "library_id": m.LibraryID, "quality_profile_id": m.QualityProfileID,
		"minimum_availability": m.MinimumAvailability, "tag_ids": m.TagIDs,
	}, nil)
}

// SearchMovie has Prism look for the movie now and grab the best release.
// Finding nothing is not an error worth failing a request over: the movie
// is monitored, so Prism keeps looking.
func (s *Service) SearchMovie(ctx context.Context, prismID string) error {
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	return s.do(ctx, Movie, http.MethodPost, "/api/v1/movies/"+url.PathEscape(prismID)+"/search", nil, nil, nil)
}
