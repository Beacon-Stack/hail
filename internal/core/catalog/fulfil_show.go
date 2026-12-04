package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// pilotSeason is a season as Pilot lists it.
type pilotSeason struct {
	ID        string `json:"id"`
	Number    int    `json:"season_number"`
	Monitored bool   `json:"monitored"`
	Episodes  int    `json:"episode_count"`
	Files     int    `json:"episode_file_count"`
}

func (s *Service) pilotSeasons(ctx context.Context, pilotID string) ([]pilotSeason, error) {
	var seasons []pilotSeason
	if err := s.get(ctx, Show, "/api/v1/series/"+url.PathEscape(pilotID)+"/seasons", nil, &seasons); err != nil {
		return nil, err
	}
	return seasons, nil
}

// showNow asks Pilot afresh whether it has a show, and its id there.
func (s *Service) showNow(ctx context.Context, tmdbID int) (id string, ok bool, err error) {
	s.forget(Show)
	have, err := s.owns(ctx, Show)
	if err != nil {
		return "", false, err
	}
	o, ok := have[tmdbID]
	return o.id, ok, nil
}

// AddShow makes sure Pilot has the show and is fetching the seasons asked
// for (every season, and ones announced later, when all is true), and
// starts a search for what has aired. It returns Pilot's id for the show.
// Running it twice changes nothing the second time.
func (s *Service) AddShow(ctx context.Context, tmdbID int, all bool, seasons []int) (string, error) {
	id, inLibrary, err := s.showNow(ctx, tmdbID)
	if err != nil {
		return "", err
	}
	if !inLibrary {
		id, err = s.createShow(ctx, tmdbID, all)
		if err != nil {
			return "", err
		}
		if all {
			// Pilot monitors everything and searches by itself.
			return id, nil
		}
	} else if err := s.monitorShow(ctx, id); err != nil {
		return "", err
	}

	have, err := s.pilotSeasons(ctx, id)
	if err != nil {
		return "", err
	}
	byNumber := map[int]pilotSeason{}
	for _, sn := range have {
		byNumber[sn.Number] = sn
	}
	if all {
		seasons = seasons[:0:0]
		for _, sn := range have {
			if sn.Number > 0 {
				seasons = append(seasons, sn.Number)
			}
		}
	}
	for _, n := range seasons {
		sn, ok := byNumber[n]
		if !ok {
			return "", fmt.Errorf("%w: Pilot does not list season %d of the show yet", ErrUnavailable, n)
		}
		if !sn.Monitored {
			if err := s.do(ctx, Show, http.MethodPut, "/api/v1/seasons/"+url.PathEscape(sn.ID), nil, map[string]any{"monitored": true}, nil); err != nil {
				return "", err
			}
		}
	}
	// Pilot searches in the background and answers at once.
	for _, n := range seasons {
		path := "/api/v1/series/" + url.PathEscape(id) + "/search-missing"
		if err := s.do(ctx, Show, http.MethodPost, path, nil, map[string]any{"season": n}, nil); err != nil {
			return "", err
		}
	}
	s.forget(Show)
	return id, nil
}

// createShow adds a show to Pilot: with everything monitored and searched
// for when all is true, with nothing monitored otherwise (the caller
// switches on the seasons asked for).
func (s *Service) createShow(ctx context.Context, tmdbID int, all bool) (string, error) {
	libraryID, profileID, err := s.defaults(ctx, Show)
	if err != nil {
		return "", err
	}
	body := map[string]any{
		"tmdb_id": tmdbID, "library_id": libraryID, "quality_profile_id": profileID,
		"monitored": true, "monitor_type": "none",
	}
	if all {
		body["monitor_type"] = "all"
		body["search_for_missing"] = true
	}
	var created struct {
		ID string `json:"id"`
	}
	err = s.do(ctx, Show, http.MethodPost, "/api/v1/series", nil, body, &created)
	s.forget(Show)
	var appErr *AppError
	if errors.As(err, &appErr) && appErr.Status == http.StatusConflict {
		// Someone added it between the look and the add.
		id, ok, err := s.showNow(ctx, tmdbID)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("%w: Pilot says the show exists but does not list it", ErrUnavailable)
		}
		return id, nil
	}
	if err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", fmt.Errorf("%w: Pilot added the show without saying its id", ErrUnavailable)
	}
	return created.ID, nil
}

// monitorShow switches monitoring on for a show Pilot already has. The
// record's other fields are sent back as they were.
func (s *Service) monitorShow(ctx context.Context, id string) error {
	path := "/api/v1/series/" + url.PathEscape(id)
	var sr struct {
		Title            string `json:"title"`
		Monitored        bool   `json:"monitored"`
		LibraryID        string `json:"library_id"`
		QualityProfileID string `json:"quality_profile_id"`
		SeriesType       string `json:"series_type"`
	}
	if err := s.get(ctx, Show, path, nil, &sr); err != nil {
		return err
	}
	if sr.Monitored {
		return nil
	}
	return s.do(ctx, Show, http.MethodPut, path, nil, map[string]any{
		"title": sr.Title, "monitored": true, "library_id": sr.LibraryID,
		"quality_profile_id": sr.QualityProfileID, "series_type": sr.SeriesType,
	}, nil)
}

// ShowReady reports whether every episode that has aired, in the seasons
// asked for (every season when all is true), has a file. Episodes that
// have not aired do not hold it back, but a show with nothing to watch
// at all is not ready.
func (s *Service) ShowReady(ctx context.Context, pilotID string, all bool, seasons []int, now time.Time) (bool, error) {
	if all {
		have, err := s.pilotSeasons(ctx, pilotID)
		if err != nil {
			return false, err
		}
		seasons = seasons[:0:0]
		for _, sn := range have {
			if sn.Number > 0 {
				seasons = append(seasons, sn.Number)
			}
		}
	}
	today := now.UTC().Format("2006-01-02")
	files := 0
	for _, n := range seasons {
		var episodes []struct {
			AirDate string `json:"air_date"`
			HasFile bool   `json:"has_file"`
		}
		path := "/api/v1/series/" + url.PathEscape(pilotID) + "/seasons/" + strconv.Itoa(n) + "/episodes"
		if err := s.get(ctx, Show, path, nil, &episodes); err != nil {
			return false, err
		}
		for _, ep := range episodes {
			switch {
			case ep.HasFile:
				files++
			case ep.AirDate != "" && ep.AirDate <= today:
				return false, nil
			}
		}
	}
	return files > 0, nil
}
