package requests

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/beacon-stack/requests/internal/core/catalog"
	"github.com/beacon-stack/requests/internal/core/catalogtest"
	"github.com/beacon-stack/requests/internal/core/users"
	"github.com/beacon-stack/requests/internal/testutil"
)

var (
	dune  = catalogtest.Title{TMDBID: 438631, Title: "Dune", Year: 2021}
	heat  = catalogtest.Title{TMDBID: 949, Title: "Heat", Year: 1995}
	alien = catalogtest.Title{TMDBID: 348, Title: "Alien", Year: 1979}
	// Three seasons and a special; the last two episodes of season 3
	// have not aired.
	slowHorses = catalogtest.Title{
		TMDBID: 95480, Title: "Slow Horses", Year: 2022,
		Seasons: map[int]int{0: 1, 1: 6, 2: 6, 3: 6}, Unaired: map[int]int{3: 2},
	}
)

type env struct {
	t     *testing.T
	db    *sql.DB
	prism *catalogtest.App
	pilot *catalogtest.App
	svc   *Service
	olive users.User // admin
	sam   users.User
	bo    users.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, db: testutil.DB(t), prism: catalogtest.Prism(t, dune, heat, alien), pilot: catalogtest.Pilot(t, slowHorses)}
	e.svc = New(e.db, catalog.New(catalogtest.Locator(e.prism, e.pilot), nil, logger), logger)
	e.olive = e.person("olive", 1, "Olive", users.RoleAdmin)
	e.sam = e.person("sam", 2, "Sam", users.RoleRequester)
	e.bo = e.person("bo", 3, "Bo", users.RoleRequester)
	return e
}

func (e *env) person(id string, account int, name, role string) users.User {
	e.t.Helper()
	const now = "2026-12-04T00:00:00Z"
	if _, err := e.db.Exec(`INSERT INTO users (id, plex_account_id, name, role, created_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)`, id, account, name, role, now, now); err != nil {
		e.t.Fatal(err)
	}
	return users.User{ID: id, PlexAccountID: int64(account), Name: name, Role: role}
}

func (e *env) ask(user users.User, title catalogtest.Title) Request {
	e.t.Helper()
	req, _, err := e.svc.Create(context.Background(), user, catalog.Movie, title.TMDBID, "", Want{})
	if err != nil {
		e.t.Fatalf("%s asking for %s: %v", user.Name, title.Title, err)
	}
	return req
}

func (e *env) list(viewer users.User) []Request {
	e.t.Helper()
	list, err := e.svc.List(context.Background(), viewer)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

func refused(err error) string {
	var r RefusedError
	if errors.As(err, &r) {
		return r.Reason
	}
	return ""
}

func TestCreate_ARequesterWaitsForAnAdmin(t *testing.T) {
	e := newEnv(t)
	req, joined, err := e.svc.Create(context.Background(), e.sam, catalog.Movie, dune.TMDBID, "  for movie night  ", Want{})
	if err != nil || joined {
		t.Fatalf("Create = %v, joined %v", err, joined)
	}
	// Title, year and poster are Prism's, not the caller's.
	if req.Status != StatusPending || req.Title != "Dune" || req.Year != 2021 || req.PosterPath == "" || req.Note != "for movie night" {
		t.Errorf("request = %+v", req)
	}
	if e.prism.Holds(dune.TMDBID) {
		t.Error("the movie was added to Prism before anyone approved it")
	}
}

func TestCreate_AnAdminsOwnRequestGoesStraightThrough(t *testing.T) {
	e := newEnv(t)
	req := e.ask(e.olive, dune)
	e.svc.Wait()
	if req.Status != StatusProcessing {
		t.Fatalf("status = %s (%s); want processing", req.Status, req.Error)
	}
	if !e.prism.Holds(dune.TMDBID) || !e.prism.Monitored(dune.TMDBID) {
		t.Error("the movie is not in Prism, monitored")
	}
	if n := e.prism.Count("POST /api/v1/movies/lib-438631/search"); n != 1 {
		t.Errorf("searches started = %d; want 1", n)
	}
}

func TestCreate_WhatCannotBeAskedFor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.prism.Have(
		catalogtest.InLibrary{TMDBID: heat.TMDBID, Status: "downloaded"},
		catalogtest.InLibrary{TMDBID: alien.TMDBID, Status: "released"},
	)
	if _, _, err := e.svc.Create(ctx, e.sam, catalog.Movie, heat.TMDBID, "", Want{}); !strings.Contains(refused(err), "already in the library") {
		t.Errorf("a movie we have = %v", err)
	}
	if _, _, err := e.svc.Create(ctx, e.sam, catalog.Movie, alien.TMDBID, "", Want{}); !strings.Contains(refused(err), "on its way") {
		t.Errorf("a movie already added = %v", err)
	}
	if _, _, err := e.svc.Create(ctx, e.sam, catalog.Movie, 1, "", Want{}); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("a movie that does not exist = %v", err)
	}
	if _, _, err := e.svc.Create(ctx, e.sam, catalog.Movie, dune.TMDBID, strings.Repeat("x", 501), Want{}); refused(err) == "" {
		t.Errorf("a very long note = %v", err)
	}
	e.prism.SetDown(true)
	if _, _, err := e.svc.Create(ctx, e.sam, catalog.Movie, dune.TMDBID, "", Want{}); !errors.Is(err, catalog.ErrUnavailable) {
		t.Errorf("with Prism down = %v", err)
	}
	if got := len(e.list(e.olive)); got != 0 {
		t.Errorf("%d requests stored by refused attempts", got)
	}
}

func TestCreate_ASecondPersonJoins(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	first := e.ask(e.sam, dune)

	second, joined, err := e.svc.Create(ctx, e.bo, catalog.Movie, dune.TMDBID, "", Want{})
	if err != nil || !joined || second.ID != first.ID {
		t.Fatalf("Bo asking for the same = %+v, joined %v, %v", second, joined, err)
	}
	// Asking again, by either, changes nothing.
	if again, joined, _ := e.svc.Create(ctx, e.sam, catalog.Movie, dune.TMDBID, "", Want{}); joined || again.ID != first.ID {
		t.Errorf("Sam asking twice = %+v, joined %v", again, joined)
	}
	if _, joined, _ := e.svc.Create(ctx, e.bo, catalog.Movie, dune.TMDBID, "", Want{}); !joined {
		t.Error("Bo asking twice was not a join")
	}
	all := e.list(e.olive)
	if len(all) != 1 || all[0].Followers != 1 || all[0].UserName != "Sam" {
		t.Errorf("requests = %+v; want one, asked by Sam, with one follower", all)
	}
}

// Many people asking for the same title at the same moment make one request.
func TestCreate_AtTheSameMoment(t *testing.T) {
	e := newEnv(t)
	people := []users.User{e.sam, e.bo}
	for i := 0; i < 6; i++ {
		people = append(people, e.person("p"+string(rune('a'+i)), 10+i, "P", users.RoleRequester))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(people))
	for i, p := range people {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = e.svc.Create(context.Background(), p, catalog.Movie, dune.TMDBID, "", Want{})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Errorf("Create = %v", err)
		}
	}
	all := e.list(e.olive)
	if len(all) != 1 || all[0].Followers != len(people)-1 {
		t.Errorf("requests = %d with %d followers; want 1 with %d", len(all), all[0].Followers, len(people)-1)
	}
}

func TestList_APersonSeesOnlyTheirOwn(t *testing.T) {
	e := newEnv(t)
	e.ask(e.sam, dune)
	e.ask(e.bo, heat)
	e.svc.Create(context.Background(), e.bo, catalog.Movie, dune.TMDBID, "", Want{}) //nolint:errcheck // joins Sam's

	if got := e.list(e.olive); len(got) != 2 {
		t.Errorf("admin sees %d; want 2", len(got))
	}
	sam := e.list(e.sam)
	if len(sam) != 1 || sam[0].Title != "Dune" {
		t.Errorf("Sam sees %+v; want Dune only", sam)
	}
	if got := e.list(e.bo); len(got) != 2 {
		t.Errorf("Bo sees %d; want the one made and the one joined", len(got))
	}

	open, err := e.svc.OpenByTitle(context.Background(), e.sam)
	if err != nil {
		t.Fatal(err)
	}
	if o := open[catalog.Movie][dune.TMDBID]; o.Status != StatusPending || !o.Mine {
		t.Errorf("Dune for Sam = %+v", o)
	}
	// Sam learns that Heat has been asked for, not by whom.
	if o := open[catalog.Movie][heat.TMDBID]; o.Status != StatusPending || o.Mine {
		t.Errorf("Heat for Sam = %+v", o)
	}
}

func TestApprove_AddsTheMovieOnceAndTracksIt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req := e.ask(e.sam, dune)

	approved, err := e.svc.Approve(ctx, e.olive, req.ID)
	e.svc.Wait()
	if err != nil || approved.Status != StatusProcessing {
		t.Fatalf("Approve = %+v, %v", approved, err)
	}
	if !e.prism.Holds(dune.TMDBID) {
		t.Fatal("not added to Prism")
	}
	// A second approval (two admins, a double tap) is refused and adds nothing.
	if _, err := e.svc.Approve(ctx, e.olive, req.ID); refused(err) == "" {
		t.Errorf("approving twice = %v", err)
	}
	if n := e.prism.Count("POST /api/v1/movies"); n != 1 {
		t.Errorf("Prism was asked to add the movie %d times", n)
	}

	// Not downloaded yet: still in progress.
	if err := e.svc.Track(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.list(e.sam)[0]; got.Status != StatusProcessing || got.DecidedBy != "Olive" {
		t.Errorf("before the download = %+v", got)
	}
	// Prism imports it; the next check after the library is read again sees it.
	e.prism.Download(dune.TMDBID)
	fresh := New(e.db, catalog.New(catalogtest.Locator(e.prism, nil), nil, e.svc.logger), e.svc.logger)
	if err := fresh.Track(ctx); err != nil {
		t.Fatal(err)
	}
	got := e.list(e.sam)[0]
	if got.Status != StatusAvailable || got.AvailableAt.IsZero() {
		t.Errorf("after the download = %+v", got)
	}
	// Once it is here it can be asked for again only if it goes away.
	if _, _, err := e.svc.Create(ctx, e.bo, catalog.Movie, dune.TMDBID, "", Want{}); refused(err) == "" {
		t.Errorf("asking for an available movie = %v", err)
	}
}

func TestApprove_AMovieSomeoneAddedMeanwhile(t *testing.T) {
	e := newEnv(t)
	req := e.ask(e.sam, dune)
	// Added by hand in Prism, unmonitored, after the request was made.
	e.prism.Have(catalogtest.InLibrary{TMDBID: dune.TMDBID, Status: "released"})

	approved, err := e.svc.Approve(context.Background(), e.olive, req.ID)
	e.svc.Wait()
	if err != nil || approved.Status != StatusProcessing {
		t.Fatalf("Approve = %+v, %v", approved, err)
	}
	if n := e.prism.Count("POST /api/v1/movies"); n != 0 {
		t.Errorf("tried to add a movie Prism already has (%d times)", n)
	}
	if !e.prism.Monitored(dune.TMDBID) {
		t.Error("the movie was left unmonitored, so Prism would never fetch it")
	}
}

func TestApprove_FailureCanBeRetried(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req := e.ask(e.sam, dune)

	e.prism.FailAdd("root folder /data/movies is not writable")
	failed, err := e.svc.Approve(ctx, e.olive, req.ID)
	if err != nil || failed.Status != StatusFailed {
		t.Fatalf("Approve with Prism failing = %+v, %v", failed, err)
	}
	// The admin reads why; the person who asked does not.
	if got := e.list(e.olive)[0].Error; !strings.Contains(got, "not writable") {
		t.Errorf("admin's error = %q", got)
	}
	if got := e.list(e.sam)[0]; got.Error != "" || got.Status != StatusFailed {
		t.Errorf("requester's view = %+v", got)
	}
	// Still one open request: someone else asking joins it.
	if _, joined, _ := e.svc.Create(ctx, e.bo, catalog.Movie, dune.TMDBID, "", Want{}); !joined {
		t.Error("asking for a failed title did not join it")
	}

	e.prism.FailAdd("")
	retried, err := e.svc.Retry(ctx, e.olive, req.ID)
	e.svc.Wait()
	if err != nil || retried.Status != StatusProcessing || retried.Error != "" {
		t.Fatalf("Retry = %+v, %v", retried, err)
	}
	if _, err := e.svc.Retry(ctx, e.olive, req.ID); refused(err) == "" {
		t.Errorf("retrying something not failed = %v", err)
	}
}

func TestApprove_PrismNeedsSettingUp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.prism.SetLibraries("movies", "p1", "kids", "p2")
	req := e.ask(e.sam, dune)
	failed, _ := e.svc.Approve(ctx, e.olive, req.ID)
	if failed.Status != StatusFailed || !strings.Contains(e.list(e.olive)[0].Error, "several libraries (kids, movies)") {
		t.Errorf("with two libraries = %s: %q", failed.Status, e.list(e.olive)[0].Error)
	}
	e.prism.SetLibraries()
	if r, _ := e.svc.Retry(ctx, e.olive, req.ID); r.Status != StatusFailed || !strings.Contains(r.Error, "no library") {
		t.Errorf("with no library = %+v", r)
	}
	e.prism.SetDown(true)
	if r, _ := e.svc.Retry(ctx, e.olive, req.ID); r.Status != StatusFailed || !strings.Contains(r.Error, "error (502)") {
		t.Errorf("with Prism answering 502 = %+v", r)
	}
}

func TestDecline(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req := e.ask(e.sam, dune)

	declined, err := e.svc.Decline(ctx, e.olive, req.ID, " We have the 1984 one. ")
	if err != nil || declined.Status != StatusDeclined || declined.DeclineReason != "We have the 1984 one." {
		t.Fatalf("Decline = %+v, %v", declined, err)
	}
	if e.prism.Holds(dune.TMDBID) {
		t.Error("a declined movie was added")
	}
	if got := e.list(e.sam)[0]; got.DeclineReason != "We have the 1984 one." {
		t.Errorf("the requester does not see the reason: %+v", got)
	}
	if _, err := e.svc.Approve(ctx, e.olive, req.ID); refused(err) == "" {
		t.Errorf("approving a declined request = %v", err)
	}
	if _, err := e.svc.Decline(ctx, e.olive, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("declining nothing = %v", err)
	}
	// A declined title can be asked for again, as a new request.
	again := e.ask(e.bo, dune)
	if again.ID == req.ID || again.Status != StatusPending {
		t.Errorf("asking again after a decline = %+v", again)
	}
}

// A library that cannot be read must not change any request.
func TestTrack_PrismDownChangesNothing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req := e.ask(e.sam, dune)
	if _, err := e.svc.Approve(ctx, e.olive, req.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()
	e.prism.SetDown(true)
	fresh := New(e.db, catalog.New(catalogtest.Locator(e.prism, nil), nil, e.svc.logger), e.svc.logger)
	if err := fresh.Track(ctx); err == nil {
		t.Error("Track reported nothing wrong with Prism down")
	}
	if got := e.list(e.olive)[0].Status; got != StatusProcessing {
		t.Errorf("status = %s; want processing", got)
	}
}

func TestRun_StopsWithItsContext(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.svc.Run(ctx, time.Millisecond)
		close(done)
	}()
	time.Sleep(5 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func (e *env) askShow(user users.User, want Want) (Request, bool, error) {
	return e.svc.Create(context.Background(), user, catalog.Show, slowHorses.TMDBID, "", want)
}

func TestShow_ChosenSeasonsGoToPilotOnApproval(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	req, _, err := e.askShow(e.sam, Want{Seasons: []int{2, 1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if req.Status != StatusPending || req.AllSeasons || len(req.Seasons) != 2 || req.Seasons[0] != 1 || req.Seasons[1] != 2 {
		t.Fatalf("request = %+v; want pending for seasons 1 and 2", req)
	}
	if _, ok := e.pilot.Show(slowHorses.TMDBID); ok {
		t.Fatal("the show reached Pilot before an admin approved it")
	}

	got, err := e.svc.Approve(ctx, e.olive, req.ID)
	if err != nil || got.Status != StatusProcessing {
		t.Fatalf("approve = %+v, %v", got, err)
	}
	show, _ := e.pilot.Show(slowHorses.TMDBID)
	if !show.Monitored[1] || !show.Monitored[2] || show.Monitored[3] || show.Monitored[0] {
		t.Errorf("Pilot monitors %v; want seasons 1 and 2 only", show.Monitored)
	}

	// Ready only when both seasons are complete.
	e.pilot.Import(slowHorses.TMDBID, 1, 6)
	if err := e.svc.Track(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.list(e.olive)[0].Status; st != StatusProcessing {
		t.Errorf("after one season of two: %s", st)
	}
	e.pilot.Import(slowHorses.TMDBID, 2, 6)
	if err := e.svc.Track(ctx); err != nil {
		t.Fatal(err)
	}
	if st := e.list(e.olive)[0].Status; st != StatusAvailable {
		t.Errorf("after both seasons: %s", st)
	}

	// With those two here, season 3 can be asked for; season 1 cannot.
	if _, _, err := e.askShow(e.bo, Want{Seasons: []int{1}}); !strings.Contains(refused(err), "Season 1 of Slow Horses is already") {
		t.Errorf("a season we have = %v", err)
	}
	if again, _, err := e.askShow(e.bo, Want{Seasons: []int{3}}); err != nil || again.ID == req.ID || again.Status != StatusPending {
		t.Errorf("the next season = %+v, %v", again, err)
	}
}

func TestShow_AllSeasonsForAnAdmin(t *testing.T) {
	e := newEnv(t)
	req, _, err := e.askShow(e.olive, Want{All: true, Seasons: []int{2}})
	if err != nil || req.Status != StatusProcessing || !req.AllSeasons || len(req.Seasons) != 0 {
		t.Fatalf("request = %+v, %v", req, err)
	}
	show, _ := e.pilot.Show(slowHorses.TMDBID)
	if !show.Monitored[1] || !show.Monitored[2] || !show.Monitored[3] {
		t.Errorf("Pilot monitors %v; want everything", show.Monitored)
	}
	// Season 3's last two episodes have not aired: they do not hold it open.
	e.pilot.Import(slowHorses.TMDBID, 1, 6)
	e.pilot.Import(slowHorses.TMDBID, 2, 6)
	e.pilot.Import(slowHorses.TMDBID, 3, 4)
	if err := e.svc.Track(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := e.list(e.olive)[0].Status; st != StatusAvailable {
		t.Errorf("with every aired episode here: %s", st)
	}
	if _, _, err := e.askShow(e.sam, Want{All: true}); !strings.Contains(refused(err), "Every season") {
		t.Errorf("asking for all of a show being fetched in full = %v", err)
	}
}

func TestShow_WhatCannotBeAskedFor(t *testing.T) {
	e := newEnv(t)
	for name, want := range map[string]Want{"nothing chosen": {}, "the specials": {Seasons: []int{0}}, "a season that does not exist": {Seasons: []int{7}}} {
		if _, _, err := e.askShow(e.sam, want); refused(err) == "" {
			t.Errorf("%s = %v; want a refusal", name, err)
		}
	}
	if got := len(e.list(e.olive)); got != 0 {
		t.Errorf("%d requests stored by refused attempts", got)
	}
}

func TestShow_ASecondPersonAddsSeasonsWhileItWaits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	first, _, err := e.askShow(e.sam, Want{Seasons: []int{1}})
	if err != nil {
		t.Fatal(err)
	}
	second, joined, err := e.askShow(e.bo, Want{Seasons: []int{2}})
	if err != nil || !joined || second.ID != first.ID || len(second.Seasons) != 2 {
		t.Fatalf("Bo adding season 2 = %+v, joined %v, %v", second, joined, err)
	}
	// Asking for what is already covered joins and changes nothing.
	if again, _, err := e.askShow(e.bo, Want{Seasons: []int{1}}); err != nil || len(again.Seasons) != 2 {
		t.Errorf("asking for a covered season = %+v, %v", again, err)
	}

	if _, err := e.svc.Approve(ctx, e.olive, first.ID); err != nil {
		t.Fatal(err)
	}
	show, _ := e.pilot.Show(slowHorses.TMDBID)
	if !show.Monitored[1] || !show.Monitored[2] || show.Monitored[3] {
		t.Errorf("Pilot monitors %v; want 1 and 2", show.Monitored)
	}
	// Once approved, nobody widens it without the admin: season 3 waits.
	if _, _, err := e.askShow(e.bo, Want{Seasons: []int{3}}); !strings.Contains(refused(err), "being dealt with") {
		t.Errorf("adding a season to an approved request = %v", err)
	}
	show, _ = e.pilot.Show(slowHorses.TMDBID)
	if show.Monitored[3] {
		t.Error("season 3 was fetched without approval")
	}
}

func TestShow_PilotFailingIsSaidToTheAdminAndTrackWaits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	req, _, _ := e.askShow(e.sam, Want{Seasons: []int{1}})
	e.pilot.FailAdd("root folder /data/tv is not writable")
	got, err := e.svc.Approve(ctx, e.olive, req.ID)
	if err != nil || got.Status != StatusFailed || !strings.Contains(got.Error, "Pilot refused") {
		t.Fatalf("approve with Pilot failing = %+v, %v", got, err)
	}
	if list := e.list(e.sam); list[0].Error != "" {
		t.Errorf("the requester was told why: %q", list[0].Error)
	}
	e.pilot.FailAdd("")
	if got, err := e.svc.Retry(ctx, e.olive, req.ID); err != nil || got.Status != StatusProcessing {
		t.Fatalf("retry = %+v, %v", got, err)
	}

	// A movie request is tracked even while Pilot cannot be read, and
	// the show stays as it was.
	movie := e.ask(e.olive, dune)
	e.svc.Wait()
	e.prism.Download(dune.TMDBID)
	e.pilot.Import(slowHorses.TMDBID, 1, 6)
	e.pilot.SetDown(true)
	if err := e.svc.Track(ctx); err == nil {
		t.Error("Track said nothing about Pilot being unreadable")
	}
	for _, r := range e.list(e.olive) {
		if r.ID == movie.ID && r.Status != StatusAvailable {
			t.Errorf("the movie = %s; want available", r.Status)
		}
		if r.ID == req.ID && r.Status != StatusProcessing {
			t.Errorf("the show with Pilot down = %s; want processing", r.Status)
		}
	}
	e.pilot.SetDown(false)
	if err := e.svc.Track(ctx); err != nil {
		t.Fatal(err)
	}
	for _, r := range e.list(e.olive) {
		if r.ID == req.ID && r.Status != StatusAvailable {
			t.Errorf("the show once Pilot is back = %s", r.Status)
		}
	}
}
