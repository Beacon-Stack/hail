// Package catalog answers "what is there to ask for, and do we have it".
// It has no TMDB client of its own: it asks Prism about movies and Pilot
// about shows, which search TMDB and know their own libraries.
package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kind is what a title is.
type Kind string

// Kinds.
const (
	Movie Kind = "movie"
	Show  Kind = "show"
)

// Availability is how much of a title the library has.
type Availability string

// Availability values.
const (
	// NotInLibrary: nobody has added it.
	NotInLibrary Availability = "none"
	// Added: in Prism or Pilot, with nothing to watch yet.
	Added Availability = "added"
	// Partial: a show with some of its episodes.
	Partial Availability = "partial"
	// Available: ready to watch.
	Available Availability = "available"
)

// ErrNoApp is returned by a Locator when the app for a kind is not known:
// not installed, not registered with Pulse, or Pulse is not connected.
var ErrNoApp = errors.New("the app is not connected")

// ErrNotFound is returned for a title the app does not know.
var ErrNotFound = errors.New("no such title")

// ErrUnavailable is returned when the app for a kind cannot be reached.
// What went wrong is logged, not returned: the message may name internal
// addresses, and the caller may be anyone who can sign in.
var ErrUnavailable = errors.New("the library app could not be reached")

// App is where Prism or Pilot is and the key to call it with. The key
// never leaves this package.
type App struct {
	URL    string
	APIKey string
}

// Locator finds the app that handles a kind.
type Locator func(ctx context.Context, kind Kind) (App, error)

const (
	libraryTTL = 60 * time.Second
	// callTimeout bounds an ordinary call to Prism or Pilot.
	callTimeout = 20 * time.Second
	maxBody     = 16 << 20
	pageSize    = 250
)

// Service looks titles up.
type Service struct {
	locate Locator
	http   *http.Client
	logger *slog.Logger
	now    func() time.Time
	// metrics is set by Instrument; nil leaves calls uncounted.
	metrics *callMetrics

	mu      sync.Mutex
	library map[Kind]*librarySnapshot
}

// owned is what the library holds of one title.
type owned struct {
	id           string
	availability Availability
}

type librarySnapshot struct {
	at     time.Time
	titles map[int]owned // by TMDB id
}

// New creates a Service. Each call gets callTimeout unless its context
// already has a deadline.
func New(locate Locator, httpClient *http.Client, logger *slog.Logger) *Service {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	return &Service{locate: locate, http: httpClient, logger: logger, now: time.Now, library: map[Kind]*librarySnapshot{}}
}

// AppError is Prism or Pilot saying no. Its text is for admins and logs
// only.
type AppError struct {
	Status int
	Detail string
}

func (e *AppError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("answered %d", e.Status)
	}
	return fmt.Sprintf("answered %d: %s", e.Status, e.Detail)
}

// get calls the app for kind and decodes its answer into out.
func (s *Service) get(ctx context.Context, kind Kind, path string, query url.Values, out any) error {
	return s.do(ctx, kind, http.MethodGet, path, query, nil, out)
}

// do calls the app for kind. in, when not nil, is sent as JSON; out,
// when not nil, receives the answer.
func (s *Service) do(ctx context.Context, kind Kind, method, path string, query url.Values, in, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	app, err := s.locate(ctx, kind)
	if err != nil {
		s.metrics.notLocated(kind, err)
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	start := time.Now()
	err = s.send(ctx, app, method, path, query, in, out)
	s.metrics.called(kind, time.Since(start), err)
	return err
}

// send is do once the app has been located.
func (s *Service) send(ctx context.Context, app App, method, path string, query url.Values, in, out any) error {
	u := strings.TrimRight(app.URL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("%w: building the request: %w", ErrUnavailable, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return fmt.Errorf("%w: building the request: %w", ErrUnavailable, err)
	}
	req.Header.Set("X-Api-Key", app.APIKey)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var problem struct {
			Detail string `json:"detail"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&problem)
		return fmt.Errorf("%w: %s %s: %w", ErrUnavailable, method, path, &AppError{Status: resp.StatusCode, Detail: problem.Detail})
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("%w: reading the answer from %s: %w", ErrUnavailable, path, err)
	}
	return nil
}

// forget drops the remembered library for a kind, after changing it.
func (s *Service) forget(kind Kind) {
	s.mu.Lock()
	delete(s.library, kind)
	s.mu.Unlock()
}

// owns returns what the library holds, by TMDB id, read at most once a
// minute per kind.
func (s *Service) owns(ctx context.Context, kind Kind) (map[int]owned, error) {
	s.mu.Lock()
	snap := s.library[kind]
	s.mu.Unlock()
	if snap != nil && s.now().Sub(snap.at) < libraryTTL {
		return snap.titles, nil
	}
	var (
		titles map[int]owned
		err    error
	)
	if kind == Movie {
		titles, err = s.readMovies(ctx)
	} else {
		titles, err = s.readShows(ctx)
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.library[kind] = &librarySnapshot{at: s.now(), titles: titles}
	s.mu.Unlock()
	return titles, nil
}

func pageQuery(page int) url.Values {
	return url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(pageSize)}}
}

func (s *Service) readMovies(ctx context.Context) (map[int]owned, error) {
	out := map[int]owned{}
	for page := 1; page <= 400; page++ {
		var body struct {
			Movies []struct {
				ID           string `json:"id"`
				TMDBID       int    `json:"tmdb_id"`
				Status       string `json:"status"`
				Availability string `json:"availability"`
			} `json:"movies"`
			Total int `json:"total"`
		}
		if err := s.get(ctx, Movie, "/api/v1/movies", pageQuery(page), &body); err != nil {
			return nil, err
		}
		for _, m := range body.Movies {
			a := Added
			// "downloaded": Prism has the file. "available": the media
			// server has it, whoever put it there.
			if m.Status == "downloaded" || m.Availability == "available" || m.Availability == "downloaded" {
				a = Available
			}
			out[m.TMDBID] = owned{id: m.ID, availability: a}
		}
		if len(body.Movies) == 0 || len(out) >= body.Total {
			break
		}
	}
	return out, nil
}

// showAvailability compares episodes on disk with episodes known. Known
// episodes include ones that have not aired, so a show still running
// reads as Partial until its last episode arrives.
func showAvailability(episodes, files int) Availability {
	switch {
	case files <= 0:
		return Added
	case files >= episodes:
		return Available
	default:
		return Partial
	}
}

func (s *Service) readShows(ctx context.Context) (map[int]owned, error) {
	out := map[int]owned{}
	for page := 1; page <= 400; page++ {
		var body struct {
			Series []struct {
				ID        string `json:"id"`
				TMDBID    int    `json:"tmdb_id"`
				Episodes  int    `json:"episode_count"`
				FileCount int    `json:"episode_file_count"`
			} `json:"series"`
			Total int `json:"total"`
		}
		if err := s.get(ctx, Show, "/api/v1/series", pageQuery(page), &body); err != nil {
			return nil, err
		}
		for _, sr := range body.Series {
			out[sr.TMDBID] = owned{id: sr.ID, availability: showAvailability(sr.Episodes, sr.FileCount)}
		}
		if len(body.Series) == 0 || len(out) >= body.Total {
			break
		}
	}
	return out, nil
}

// Item is a title in a list.
type Item struct {
	Kind         Kind
	TMDBID       int
	Title        string
	Year         int
	Overview     string
	PosterPath   string
	Rating       float64
	Availability Availability
}

type listItem struct {
	TMDBID     int     `json:"tmdb_id"`
	Title      string  `json:"title"`
	Year       int     `json:"year"`
	Overview   string  `json:"overview"`
	PosterPath string  `json:"poster_path"`
	Rating     float64 `json:"rating"`
}

// Page is one page of a list.
type Page struct {
	Items []Item
	// Page is the 1-based page these items are.
	Page int
	// TotalPages is how many pages the list has.
	TotalPages int
}

// list reads one of an app's discover lists and marks what the library
// has.
func (s *Service) list(ctx context.Context, kind Kind, path string, query url.Values) ([]Item, error) {
	page, err := s.listPage(ctx, kind, path, query)
	return page.Items, err
}

// listPage is list with the page numbers the app answered with.
func (s *Service) listPage(ctx context.Context, kind Kind, path string, query url.Values) (Page, error) {
	var body struct {
		Results    []listItem `json:"results"`
		Page       int        `json:"page"`
		TotalPages int        `json:"total_pages"`
	}
	if err := s.get(ctx, kind, path, query, &body); err != nil {
		return Page{}, err
	}
	have, err := s.owns(ctx, kind)
	if err != nil {
		return Page{}, err
	}
	out := make([]Item, 0, len(body.Results))
	for _, r := range body.Results {
		a := NotInLibrary
		if o, ok := have[r.TMDBID]; ok {
			a = o.availability
		}
		out = append(out, Item{
			Kind: kind, TMDBID: r.TMDBID, Title: r.Title, Year: r.Year, Overview: r.Overview,
			PosterPath: r.PosterPath, Rating: r.Rating, Availability: a,
		})
	}
	return Page{Items: out, Page: max(body.Page, 1), TotalPages: max(body.TotalPages, 1)}, nil
}

// Results is a merged list of movies and shows.
type Results struct {
	Items []Item
	// Missing names the kinds that could not be asked, so the page can
	// say which half is absent.
	Missing []Kind
}

// both asks Prism and Pilot at the same time and merges the answers,
// taking turns so neither kind fills the top of the list.
func (s *Service) both(ctx context.Context, what string, ask func(kind Kind) ([]Item, error)) Results {
	kinds := []Kind{Movie, Show}
	lists := make([][]Item, len(kinds))
	errs := make([]error, len(kinds))
	var wg sync.WaitGroup
	for i, kind := range kinds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lists[i], errs[i] = ask(kind)
		}()
	}
	wg.Wait()

	var res Results
	for i, kind := range kinds {
		if errs[i] != nil {
			s.logger.Warn("catalog: half of the answer is missing", "what", what, "kind", string(kind), "error", errs[i])
			res.Missing = append(res.Missing, kind)
		}
	}
	for i := 0; i < len(lists[0]) || i < len(lists[1]); i++ {
		for _, l := range lists {
			if i < len(l) {
				res.Items = append(res.Items, l[i])
			}
		}
	}
	return res
}

// Search looks a title up among movies and shows.
func (s *Service) Search(ctx context.Context, query string) Results {
	query = strings.TrimSpace(query)
	if query == "" {
		return Results{}
	}
	res := s.both(ctx, "search", func(kind Kind) ([]Item, error) {
		return s.list(ctx, kind, "/api/v1/discover/search", url.Values{"q": {query}})
	})
	// The best match of either kind first: an exact title beats the turn
	// order.
	exact := make([]Item, 0, len(res.Items))
	rest := make([]Item, 0, len(res.Items))
	for _, it := range res.Items {
		if strings.EqualFold(it.Title, query) {
			exact = append(exact, it)
		} else {
			rest = append(rest, it)
		}
	}
	res.Items = append(exact, rest...)
	return res
}

// BrowseFilter picks a list and narrows it. The zero value of a field
// means "any".
type BrowseFilter struct {
	// Category is trending, popular, top-rated, new or coming-soon.
	Category string
	Page     int
	// Genres are TMDB genre ids. Movies must be in every one; shows are
	// filtered by the first only, which is all Pilot takes.
	Genres []int
	// Provider is a TMDB streaming service id.
	Provider  int
	MinRating float64
	// Region is the country streaming services and release dates are
	// for (ISO 3166-1).
	Region string

	// The rest narrow movies only: Pilot's lists do not take them.

	// Sort replaces the list's own order: rating, newest or revenue.
	Sort string
	// Decade is its first year: 1990 is 1990-1999.
	Decade int
	// Runtime is short, medium or long.
	Runtime string
	// Language is the original language (ISO 639-1).
	Language string
}

// query is the filter as the app for kind takes it. Only what is set is
// sent, and a show's query leaves out what Pilot does not know.
func (f BrowseFilter) query(kind Kind) url.Values {
	q := url.Values{}
	set := func(key, value string) {
		if value != "" {
			q.Set(key, value)
		}
	}
	num := func(key string, n int) {
		if n > 0 {
			q.Set(key, strconv.Itoa(n))
		}
	}
	set("category", f.Category)
	num("page", f.Page)
	num("provider", f.Provider)
	if f.MinRating > 0 {
		q.Set("min_rating", strconv.FormatFloat(f.MinRating, 'f', -1, 64))
	}
	set("region", f.Region)
	genres := f.Genres
	if kind == Show && len(genres) > 1 {
		genres = genres[:1]
	}
	ids := make([]string, 0, len(genres))
	for _, g := range genres {
		if g > 0 {
			ids = append(ids, strconv.Itoa(g))
		}
	}
	set("genre", strings.Join(ids, ","))
	if kind == Movie {
		set("sort", f.Sort)
		num("decade", f.Decade)
		set("runtime", f.Runtime)
		set("language", f.Language)
	}
	return q
}

// Browse returns a page of one of the "what is out there" lists for one
// kind, narrowed by the filter.
func (s *Service) Browse(ctx context.Context, kind Kind, f BrowseFilter) (Page, error) {
	return s.listPage(ctx, kind, "/api/v1/discover/browse", f.query(kind))
}

// Named is something a list can be narrowed to: a genre or a streaming
// service.
type Named struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Genres lists the genres titles of a kind can be filtered by.
func (s *Service) Genres(ctx context.Context, kind Kind) ([]Named, error) {
	var out []Named
	if err := s.get(ctx, kind, "/api/v1/discover/genres", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Providers lists the streaming services of a country.
func (s *Service) Providers(ctx context.Context, kind Kind, region string) ([]Named, error) {
	var out []Named
	if err := s.get(ctx, kind, "/api/v1/discover/providers", url.Values{"region": {region}}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Person is someone in a title's cast.
type Person struct {
	Name        string
	Character   string
	ProfilePath string
}

// Season is one season of a show.
type Season struct {
	Number   int
	Episodes int
	AirDate  string
	// Availability is NotInLibrary when the show is not in Pilot.
	Availability Availability
	// Requestable is true when asking for the season would change
	// something: Pilot does not have the show, or has the season switched
	// off and incomplete. A season Pilot is already fetching is not.
	Requestable bool
}

// Detail is everything shown on a title's page.
type Detail struct {
	Item
	BackdropPath string
	Genres       []string
	Cast         []Person
	// Movies only.
	RuntimeMinutes int
	ReleaseDate    string
	// Shows only.
	Network      string
	Status       string
	FirstAirDate string
	Seasons      []Season
}

type castMember struct {
	Name        string `json:"name"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
}

func toCast(in []castMember) []Person {
	const most = 12
	out := make([]Person, 0, most)
	for _, c := range in {
		if len(out) == most {
			break
		}
		out = append(out, Person(c))
	}
	return out
}

// Title returns one title's page.
func (s *Service) Title(ctx context.Context, kind Kind, tmdbID int) (Detail, error) {
	var body struct {
		listItem
		BackdropPath   string       `json:"backdrop_path"`
		Genres         []string     `json:"genres"`
		Cast           []castMember `json:"cast"`
		RuntimeMinutes int          `json:"runtime_minutes"`
		ReleaseDate    string       `json:"release_date"`
		Network        string       `json:"network"`
		Status         string       `json:"status"`
		FirstAirDate   string       `json:"first_air_date"`
		Seasons        []struct {
			Number   int    `json:"season_number"`
			Episodes int    `json:"episode_count"`
			AirDate  string `json:"air_date"`
		} `json:"seasons"`
	}
	if err := s.get(ctx, kind, "/api/v1/discover/"+strconv.Itoa(tmdbID), nil, &body); err != nil {
		return Detail{}, err
	}
	have, err := s.owns(ctx, kind)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{
		Item: Item{
			Kind: kind, TMDBID: body.TMDBID, Title: body.Title, Year: body.Year, Overview: body.Overview,
			PosterPath: body.PosterPath, Rating: body.Rating, Availability: NotInLibrary,
		},
		BackdropPath: body.BackdropPath, Genres: body.Genres, Cast: toCast(body.Cast),
	}
	o, inLibrary := have[tmdbID]
	if inLibrary {
		d.Availability = o.availability
	}
	if kind == Movie {
		d.RuntimeMinutes, d.ReleaseDate = body.RuntimeMinutes, body.ReleaseDate
		return d, nil
	}

	d.Network, d.Status, d.FirstAirDate = body.Network, body.Status, body.FirstAirDate
	files := map[int]int{}
	monitored := map[int]bool{}
	if inLibrary {
		seasons, err := s.pilotSeasons(ctx, o.id)
		if err != nil {
			return Detail{}, err
		}
		for _, sn := range seasons {
			files[sn.Number] = sn.Files
			monitored[sn.Number] = sn.Monitored
		}
	}
	for _, sn := range body.Seasons {
		// Specials are not something to ask for a season of.
		if sn.Number == 0 {
			continue
		}
		a := NotInLibrary
		if inLibrary {
			a = showAvailability(sn.Episodes, files[sn.Number])
		}
		d.Seasons = append(d.Seasons, Season{
			Number: sn.Number, Episodes: sn.Episodes, AirDate: sn.AirDate, Availability: a,
			Requestable: !inLibrary || (a != Available && !monitored[sn.Number]),
		})
	}
	return d, nil
}
