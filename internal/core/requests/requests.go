// Package requests is what people have asked for: asking, the admin's
// decision, handing an approved title to Prism or Pilot, and noticing
// when it is ready to watch.
package requests

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/users"
	dbgen "github.com/beacon-stack/hail/internal/db/generated"
)

// Statuses.
const (
	StatusPending    = "pending"    // waiting for an admin
	StatusProcessing = "processing" // handed to Prism; not ready yet
	StatusAvailable  = "available"  // ready to watch
	StatusDeclined   = "declined"
	StatusFailed     = "failed" // handing it over went wrong; can be retried
)

const maxNote = 500

// ErrNotFound is returned for a request that does not exist.
var ErrNotFound = errors.New("no such request")

// RefusedError says why something was not done, in words for the person
// who tried.
type RefusedError struct{ Reason string }

func (e RefusedError) Error() string { return e.Reason }

// Catalog is what this package needs of Prism and Pilot.
type Catalog interface {
	AddShow(ctx context.Context, tmdbID int, all bool, seasons []int) (string, error)
	ShowReady(ctx context.Context, pilotID string, all bool, seasons []int, now time.Time) (bool, error)
	Title(ctx context.Context, kind catalog.Kind, tmdbID int) (catalog.Detail, error)
	AddMovie(ctx context.Context, tmdbID int) (string, error)
	SearchMovie(ctx context.Context, prismID string) error
	MoviesNow(ctx context.Context) (map[int]catalog.Availability, error)
}

// Request is something a person asked for.
type Request struct {
	ID         string
	Kind       catalog.Kind
	TMDBID     int
	Title      string
	Year       int
	PosterPath string
	Status     string
	Note       string
	// AllSeasons and Seasons say what of a show was asked for.
	AllSeasons bool
	Seasons    []int
	// DeclineReason is shown to the people who asked.
	DeclineReason string
	// Error is why handing it over failed; for admins only.
	Error       string
	UserID      string
	UserName    string
	DecidedBy   string
	Followers   int
	CreatedAt   time.Time
	DecidedAt   time.Time
	AvailableAt time.Time
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseStamp(v *string) time.Time {
	if v == nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, *v)
	return t
}

// Want is what of a show is asked for: all of it, including seasons
// announced later, or the seasons listed. Movies ignore it.
type Want struct {
	All     bool
	Seasons []int
}

func joinSeasons(seasons []int) string {
	parts := make([]string, len(seasons))
	for i, n := range seasons {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

func splitSeasons(text string) []int {
	if text == "" {
		return nil
	}
	var out []int
	for _, part := range strings.Split(text, ",") {
		if n, err := strconv.Atoi(part); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// union merges two season lists, sorted, each number once.
func union(a, b []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, n := range append(append([]int{}, a...), b...) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// covers reports whether what was already asked for includes want.
func covers(row dbgen.Request, want Want) bool {
	if row.AllSeasons == 1 {
		return true
	}
	if want.All {
		return false
	}
	have := map[int]bool{}
	for _, n := range splitSeasons(row.Seasons) {
		have[n] = true
	}
	for _, n := range want.Seasons {
		if !have[n] {
			return false
		}
	}
	return true
}

// checkSeasons settles what of a show is being asked for, against what
// Pilot has. Specials cannot be asked for.
func checkSeasons(detail catalog.Detail, want Want) (Want, error) {
	regular := map[int]catalog.Season{}
	anyOpen := false
	for _, sn := range detail.Seasons {
		if sn.Number > 0 {
			regular[sn.Number] = sn
			anyOpen = anyOpen || sn.Requestable
		}
	}
	if want.All {
		if detail.Availability != catalog.NotInLibrary && !anyOpen {
			return Want{}, RefusedError{"Every season of " + detail.Title + " is already in the library or on its way."}
		}
		return Want{All: true}, nil
	}
	seasons := union(want.Seasons, nil)
	if len(seasons) == 0 {
		return Want{}, RefusedError{"Choose at least one season."}
	}
	for _, n := range seasons {
		sn, ok := regular[n]
		if !ok {
			return Want{}, RefusedError{fmt.Sprintf("%s has no season %d.", detail.Title, n)}
		}
		if !sn.Requestable {
			return Want{}, RefusedError{fmt.Sprintf("Season %d of %s is already in the library or on its way.", n, detail.Title)}
		}
	}
	return Want{Seasons: seasons}, nil
}

func fromRow(r dbgen.Request) Request {
	return Request{
		AllSeasons: r.AllSeasons == 1, Seasons: splitSeasons(r.Seasons),
		ID: r.ID, Kind: catalog.Kind(r.Kind), TMDBID: int(r.TmdbID), Title: r.Title, Year: int(r.Year),
		PosterPath: r.PosterPath, Status: r.Status, Note: r.Note, DeclineReason: r.DeclineReason, Error: r.Error,
		UserID: r.UserID, CreatedAt: parseStamp(&r.CreatedAt), DecidedAt: parseStamp(r.DecidedAt), AvailableAt: parseStamp(r.AvailableAt),
	}
}

// Service keeps the requests.
type Service struct {
	q       dbgen.Querier
	catalog Catalog
	logger  *slog.Logger
	now     func() time.Time
	// metrics is set by Instrument; nil leaves events uncounted.
	metrics *eventMetrics

	// searches tracks searches running in the background, so tests and
	// shutdown can wait for them.
	searches sync.WaitGroup
}

// New creates a Service.
func New(db *sql.DB, cat Catalog, logger *slog.Logger) *Service {
	return &Service{q: dbgen.New(db), catalog: cat, logger: logger, now: time.Now}
}

// Wait returns once background searches have finished.
func (s *Service) Wait() { s.searches.Wait() }

func (s *Service) get(ctx context.Context, id string) (dbgen.Request, error) {
	row, err := s.q.GetRequest(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return dbgen.Request{}, ErrNotFound
	}
	if err != nil {
		return dbgen.Request{}, fmt.Errorf("loading the request: %w", err)
	}
	return row, nil
}

// Create asks for a title on behalf of user; want says which seasons of
// a show. When someone has already asked for it, user joins that request
// and joined is true; seasons they add widen it while it is undecided.
//
// A requester's request waits for an admin. An admin's own is approved
// as it is made.
func (s *Service) Create(ctx context.Context, user users.User, kind catalog.Kind, tmdbID int, note string, want Want) (req Request, joined bool, err error) {
	if kind != catalog.Movie && kind != catalog.Show {
		return Request{}, false, RefusedError{"Only movies and shows can be asked for."}
	}
	note = strings.TrimSpace(note)
	if len(note) > maxNote {
		return Request{}, false, RefusedError{fmt.Sprintf("Keep the note under %d characters.", maxNote)}
	}

	// The title's name and state come from Prism or Pilot, never from
	// the caller.
	detail, err := s.catalog.Title(ctx, kind, tmdbID)
	if err != nil {
		return Request{}, false, err
	}
	if kind == catalog.Show {
		if want, err = checkSeasons(detail, want); err != nil {
			return Request{}, false, err
		}
	} else {
		want = Want{}
		switch detail.Availability {
		case catalog.Available:
			return Request{}, false, RefusedError{detail.Title + " is already in the library."}
		case catalog.Added, catalog.Partial:
			return Request{}, false, RefusedError{detail.Title + " has already been added and is on its way."}
		case catalog.NotInLibrary:
			// Nothing of it here: it can be asked for.
		}
	}
	all := int64(0)
	if want.All {
		all = 1
	}

	now := stamp(s.now())
	row, err := s.q.CreateRequest(ctx, dbgen.CreateRequestParams{
		ID: uuid.NewString(), UserID: user.ID, Kind: string(kind), TmdbID: int64(tmdbID),
		Title: detail.Title, Year: int64(detail.Year), PosterPath: detail.PosterPath, Note: note,
		AllSeasons: all, Seasons: joinSeasons(want.Seasons), CreatedAt: now,
	})
	if err != nil {
		// The unique index refused it: a request for this title is open.
		existing, findErr := s.q.GetOpenRequest(ctx, dbgen.GetOpenRequestParams{Kind: string(kind), TmdbID: int64(tmdbID)})
		if findErr != nil {
			return Request{}, false, fmt.Errorf("storing the request: %w", err)
		}
		if kind == catalog.Show && !covers(existing, want) {
			// More of the show than was asked for before. An undecided
			// request grows; a decided one was approved as it stood.
			busy := RefusedError{"Other seasons of " + existing.Title + " have been asked for and are being dealt with. Ask for more once they are ready."}
			if existing.Status != StatusPending {
				return Request{}, false, busy
			}
			n, err := s.q.WidenRequest(ctx, dbgen.WidenRequestParams{
				AllSeasons: all, Seasons: joinSeasons(union(splitSeasons(existing.Seasons), want.Seasons)), ID: existing.ID,
			})
			if err != nil {
				return Request{}, false, fmt.Errorf("adding seasons to the request: %w", err)
			}
			if n == 0 {
				return Request{}, false, busy
			}
			s.metrics.count(kind, eventWidened)
			if existing, err = s.get(ctx, existing.ID); err != nil {
				return Request{}, false, err
			}
		}
		if existing.UserID == user.ID {
			return fromRow(existing), false, nil
		}
		added, err := s.q.AddFollower(ctx, dbgen.AddFollowerParams{RequestID: existing.ID, UserID: user.ID, CreatedAt: now})
		if err != nil {
			return Request{}, false, fmt.Errorf("joining the request: %w", err)
		}
		if added > 0 {
			s.metrics.count(kind, eventJoined)
		}
		s.logger.Info("request joined", "title", existing.Title, "by", user.Name)
		return fromRow(existing), true, nil
	}
	s.metrics.count(kind, eventCreated)
	s.logger.Info("request made", "title", row.Title, "by", user.Name)

	if user.IsAdmin() {
		approved, err := s.Approve(ctx, user, row.ID)
		if err != nil {
			return Request{}, false, err
		}
		return approved, false, nil
	}
	return fromRow(row), false, nil
}

// List returns the requests viewer may see: an admin all of them, anyone
// else the ones they made or joined. Waiting ones come first.
func (s *Service) List(ctx context.Context, viewer users.User) ([]Request, error) {
	rows, err := s.q.ListRequests(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing requests: %w", err)
	}
	var mine map[string]bool
	if !viewer.IsAdmin() {
		ids, err := s.q.ListRequestIDsForUser(ctx, viewer.ID)
		if err != nil {
			return nil, fmt.Errorf("listing a person's requests: %w", err)
		}
		mine = make(map[string]bool, len(ids))
		for _, id := range ids {
			mine[id] = true
		}
	}
	out := make([]Request, 0, len(rows))
	for _, r := range rows {
		if mine != nil && !mine[r.ID] {
			continue
		}
		req := Request{
			ID: r.ID, Kind: catalog.Kind(r.Kind), TMDBID: int(r.TmdbID), Title: r.Title, Year: int(r.Year),
			PosterPath: r.PosterPath, Status: r.Status, Note: r.Note, DeclineReason: r.DeclineReason,
			AllSeasons: r.AllSeasons == 1, Seasons: splitSeasons(r.Seasons),
			UserID: r.UserID, UserName: r.UserName, DecidedBy: r.DecidedByName, Followers: int(r.Followers),
			CreatedAt: parseStamp(&r.CreatedAt), DecidedAt: parseStamp(r.DecidedAt), AvailableAt: parseStamp(r.AvailableAt),
		}
		// Why Prism refused is the admin's business: it can name
		// folders and addresses.
		if viewer.IsAdmin() {
			req.Error = r.Error
		}
		out = append(out, req)
	}
	return out, nil
}

// Open is a title's request in progress.
type Open struct {
	Status string
	// Mine is true when the viewer made or joined it.
	Mine bool
	// AllSeasons and Seasons say what of a show it covers.
	AllSeasons bool
	Seasons    []int
}

// OpenByTitle returns the requests in progress, keyed by kind and TMDB
// id, for marking titles in lists.
func (s *Service) OpenByTitle(ctx context.Context, viewer users.User) (map[catalog.Kind]map[int]Open, error) {
	rows, err := s.q.ListOpenRequests(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing open requests: %w", err)
	}
	ids, err := s.q.ListRequestIDsForUser(ctx, viewer.ID)
	if err != nil {
		return nil, fmt.Errorf("listing a person's requests: %w", err)
	}
	mine := make(map[string]bool, len(ids))
	for _, id := range ids {
		mine[id] = true
	}
	out := map[catalog.Kind]map[int]Open{catalog.Movie: {}, catalog.Show: {}}
	for _, r := range rows {
		out[catalog.Kind(r.Kind)][int(r.TmdbID)] = Open{Status: r.Status, Mine: mine[r.ID], AllSeasons: r.AllSeasons == 1, Seasons: splitSeasons(r.Seasons)}
	}
	return out, nil
}

// decide moves a request from one status to another, if it is still in
// the first.
func (s *Service) decide(ctx context.Context, id, from, to string, by users.User, declineReason, failure, targetID string) error {
	now := stamp(s.now())
	var decidedBy *string
	if by.ID != "" {
		decidedBy = &by.ID
	}
	n, err := s.q.DecideRequest(ctx, dbgen.DecideRequestParams{
		ID: id, FromStatus: from, Status: to, DeclineReason: declineReason, Error: failure,
		TargetID: targetID, DecidedBy: decidedBy, DecidedAt: &now,
	})
	if err != nil {
		return fmt.Errorf("saving the decision: %w", err)
	}
	if n == 0 {
		return RefusedError{"Someone else has already dealt with this request. Reload the list."}
	}
	return nil
}

// Approve hands a waiting request to Prism or Pilot.
func (s *Service) Approve(ctx context.Context, admin users.User, id string) (Request, error) {
	return s.fulfil(ctx, admin, id, StatusPending)
}

// Retry hands a failed request over again.
func (s *Service) Retry(ctx context.Context, admin users.User, id string) (Request, error) {
	return s.fulfil(ctx, admin, id, StatusFailed)
}

// fulfil adds the title to Prism or Pilot and starts a search. The
// request ends as processing, or as failed with the reason.
func (s *Service) fulfil(ctx context.Context, admin users.User, id, from string) (Request, error) {
	row, err := s.get(ctx, id)
	if err != nil {
		return Request{}, err
	}
	if row.Status != from {
		return Request{}, RefusedError{"This request is " + row.Status + "; it cannot be " + map[string]string{StatusPending: "approved", StatusFailed: "retried"}[from] + "."}
	}
	kind := catalog.Kind(row.Kind)

	var targetID string
	var addErr error
	if kind == catalog.Show {
		// Pilot searches in the background by itself.
		targetID, addErr = s.catalog.AddShow(ctx, int(row.TmdbID), row.AllSeasons == 1, splitSeasons(row.Seasons))
	} else {
		targetID, addErr = s.catalog.AddMovie(ctx, int(row.TmdbID))
	}
	if addErr != nil {
		s.logger.Warn("request could not be handed over", "title", row.Title, "kind", row.Kind, "error", addErr)
		if err := s.decide(ctx, id, from, StatusFailed, admin, "", failureText(kind, addErr), ""); err != nil {
			return Request{}, err
		}
		s.metrics.count(kind, eventFailed)
	} else {
		if err := s.decide(ctx, id, from, StatusProcessing, admin, "", "", targetID); err != nil {
			return Request{}, err
		}
		s.metrics.count(kind, eventApproved)
		s.logger.Info("request approved", "title", row.Title, "by", admin.Name)
		if kind == catalog.Movie {
			// The search asks every indexer and can take minutes; the
			// admin does not wait for it. If it finds nothing Prism keeps
			// looking, since the movie is monitored.
			s.searches.Add(1)
			go func() {
				defer s.searches.Done()
				if err := s.catalog.SearchMovie(context.WithoutCancel(ctx), targetID); err != nil {
					s.logger.Warn("first search for a requested movie failed; Prism will keep looking", "title", row.Title, "error", err)
				}
			}()
		}
	}
	updated, err := s.get(ctx, id)
	if err != nil {
		return Request{}, err
	}
	return fromRow(updated), nil
}

// failureText is what an admin reads when handing over failed.
func failureText(kind catalog.Kind, err error) string {
	app := "Prism"
	if kind == catalog.Show {
		app = "Pilot"
	}
	var setup catalog.SetupError
	if errors.As(err, &setup) {
		return setup.Reason
	}
	var appErr *catalog.AppError
	if errors.As(err, &appErr) {
		if appErr.Detail != "" {
			return app + " refused: " + appErr.Detail
		}
		return fmt.Sprintf("%s answered with an error (%d).", app, appErr.Status)
	}
	return app + " could not be reached. Check that it is running and registered with Pulse, then retry."
}

// Decline turns a waiting request down. The reason is shown to the
// people who asked.
func (s *Service) Decline(ctx context.Context, admin users.User, id, reason string) (Request, error) {
	reason = strings.TrimSpace(reason)
	if len(reason) > maxNote {
		return Request{}, RefusedError{fmt.Sprintf("Keep the reason under %d characters.", maxNote)}
	}
	row, err := s.get(ctx, id)
	if err != nil {
		return Request{}, err
	}
	if row.Status != StatusPending && row.Status != StatusFailed {
		return Request{}, RefusedError{"This request is " + row.Status + "; it cannot be declined."}
	}
	if err := s.decide(ctx, id, row.Status, StatusDeclined, admin, reason, "", row.TargetID); err != nil {
		return Request{}, err
	}
	s.metrics.count(catalog.Kind(row.Kind), eventDeclined)
	s.logger.Info("request declined", "title", row.Title, "by", admin.Name)
	updated, err := s.get(ctx, id)
	if err != nil {
		return Request{}, err
	}
	return fromRow(updated), nil
}

// Track marks requests whose title has arrived. A library that cannot be
// read changes nothing: unreadable is not "not here".
func (s *Service) Track(ctx context.Context) error {
	rows, err := s.q.ListProcessingRequests(ctx)
	if err != nil {
		return fmt.Errorf("listing requests in progress: %w", err)
	}
	var movies map[int]catalog.Availability
	var firstErr error
	for _, r := range rows {
		ready := false
		if catalog.Kind(r.Kind) == catalog.Show {
			ok, err := s.catalog.ShowReady(ctx, r.TargetID, r.AllSeasons == 1, splitSeasons(r.Seasons), s.now())
			if err != nil {
				// One show Pilot cannot answer for does not hold up the rest.
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			ready = ok
		} else {
			if movies == nil {
				if movies, err = s.catalog.MoviesNow(ctx); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					movies = map[int]catalog.Availability{}
				}
			}
			ready = movies[int(r.TmdbID)] == catalog.Available
		}
		if !ready {
			continue
		}
		now := stamp(s.now())
		n, err := s.q.MarkRequestAvailable(ctx, dbgen.MarkRequestAvailableParams{AvailableAt: &now, ID: r.ID})
		if err != nil {
			return fmt.Errorf("marking a request available: %w", err)
		}
		if n == 1 {
			s.metrics.count(catalog.Kind(r.Kind), eventFulfilled)
			s.logger.Info("requested title is ready", "title", r.Title)
		}
	}
	return firstErr
}

// Run tracks requests every interval until ctx ends.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := s.Track(ctx)
			if ctx.Err() != nil {
				return
			}
			s.metrics.checked(err)
			if err != nil {
				s.logger.Warn("could not check on requests in progress", "error", err)
			}
		}
	}
}
