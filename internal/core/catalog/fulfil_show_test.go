package catalog_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/beacon-stack/requests/internal/core/catalog"
	"github.com/beacon-stack/requests/internal/core/catalogtest"
)

// A show with three seasons; the last two episodes of season 3 have not
// aired. Season 0 is specials.
var slowHorses = catalogtest.Title{
	TMDBID: 95480, Title: "Slow Horses", Year: 2022,
	Seasons: map[int]int{0: 1, 1: 6, 2: 6, 3: 6}, Unaired: map[int]int{3: 2},
}

func pilotOnly(t *testing.T) (*catalog.Service, *catalogtest.App) {
	t.Helper()
	pilot := catalogtest.Pilot(t, slowHorses)
	return catalog.New(catalogtest.Locator(nil, pilot), nil, slog.New(slog.NewTextHandler(io.Discard, nil))), pilot
}

func TestAddShow_ChosenSeasonsOnly(t *testing.T) {
	svc, pilot := pilotOnly(t)
	ctx := context.Background()

	id, err := svc.AddShow(ctx, slowHorses.TMDBID, false, []int{2})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := pilot.Show(slowHorses.TMDBID)
	if !ok || id == "" {
		t.Fatal("the show is not in Pilot")
	}
	if !got.Monitored[2] || got.Monitored[1] || got.Monitored[3] || got.Monitored[0] {
		t.Errorf("monitored seasons = %v; want only 2", got.Monitored)
	}
	if n := pilot.Count("POST /api/v1/series/lib-95480/search-missing"); n != 1 {
		t.Errorf("searches = %d; want one, for season 2", n)
	}

	// Asking again, and asking for one more season, adds the show once.
	if _, err := svc.AddShow(ctx, slowHorses.TMDBID, false, []int{2, 3}); err != nil {
		t.Fatal(err)
	}
	if n := pilot.Count("POST /api/v1/series"); n != 1 {
		t.Errorf("the show was added %d times", n)
	}
	got, _ = pilot.Show(slowHorses.TMDBID)
	if !got.Monitored[2] || !got.Monitored[3] || got.Monitored[1] {
		t.Errorf("monitored seasons = %v; want 2 and 3", got.Monitored)
	}

	if _, err := svc.AddShow(ctx, slowHorses.TMDBID, false, []int{9}); !errors.Is(err, catalog.ErrUnavailable) {
		t.Errorf("a season that does not exist = %v", err)
	}
}

func TestAddShow_Everything(t *testing.T) {
	svc, pilot := pilotOnly(t)
	if _, err := svc.AddShow(context.Background(), slowHorses.TMDBID, true, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := pilot.Show(slowHorses.TMDBID)
	if !got.Monitored[1] || !got.Monitored[2] || !got.Monitored[3] {
		t.Errorf("monitored seasons = %v; want all", got.Monitored)
	}
	// Pilot searches by itself when a show is added in full.
	if n := pilot.Count("POST /api/v1/series/lib-95480/search-missing"); n != 0 {
		t.Errorf("extra searches = %d", n)
	}
}

func TestAddShow_AShowPilotHasSwitchedOff(t *testing.T) {
	svc, pilot := pilotOnly(t)
	pilot.Have(catalogtest.InLibrary{TMDBID: slowHorses.TMDBID, Files: map[int]int{1: 6}, Monitored: map[int]bool{1: true}, Unmonitored: true})

	if _, err := svc.AddShow(context.Background(), slowHorses.TMDBID, true, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := pilot.Show(slowHorses.TMDBID)
	if got.Unmonitored {
		t.Error("the show was left switched off, so Pilot would fetch nothing")
	}
	if !got.Monitored[2] || !got.Monitored[3] || got.Monitored[0] {
		t.Errorf("monitored seasons = %v; want 1 to 3, not the specials", got.Monitored)
	}
	if n := pilot.Count("POST /api/v1/series"); n != 0 {
		t.Errorf("tried to add a show Pilot has (%d times)", n)
	}
}

func TestAddShow_PilotNeedsSettingUp(t *testing.T) {
	svc, pilot := pilotOnly(t)
	pilot.SetLibraries("tv", "p1", "anime", "p2")
	_, err := svc.AddShow(context.Background(), slowHorses.TMDBID, true, nil)
	var setup catalog.SetupError
	if !errors.As(err, &setup) || !strings.Contains(setup.Reason, "Pilot has several libraries (anime, tv)") {
		t.Errorf("with two libraries = %v", err)
	}
}

func TestShowReady(t *testing.T) {
	svc, pilot := pilotOnly(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	id, err := svc.AddShow(ctx, slowHorses.TMDBID, false, []int{3})
	if err != nil {
		t.Fatal(err)
	}
	ready := func(all bool, seasons ...int) bool {
		t.Helper()
		ok, err := svc.ShowReady(ctx, id, all, seasons, now)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	if ready(false, 3) {
		t.Error("ready with nothing downloaded")
	}
	pilot.Import(slowHorses.TMDBID, 3, 3)
	if ready(false, 3) {
		t.Error("ready with an aired episode missing")
	}
	// Four of six have aired, and all four are here: the two to come do
	// not hold the request open.
	pilot.Import(slowHorses.TMDBID, 3, 4)
	if !ready(false, 3) {
		t.Error("not ready though every aired episode of season 3 is here")
	}
	// The whole show is another matter: seasons 1 and 2 are missing.
	if ready(true) {
		t.Error("the whole show reads ready with two seasons missing")
	}
	pilot.Import(slowHorses.TMDBID, 1, 6)
	pilot.Import(slowHorses.TMDBID, 2, 6)
	if !ready(true) {
		t.Error("the whole show is not ready though every aired episode is here")
	}
}

func TestTitle_SaysWhichSeasonsCanBeAskedFor(t *testing.T) {
	svc, pilot := pilotOnly(t)
	ctx := context.Background()
	d, err := svc.Title(ctx, catalog.Show, slowHorses.TMDBID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sn := range d.Seasons {
		if !sn.Requestable {
			t.Errorf("season %d of a show nobody has cannot be asked for", sn.Number)
		}
	}

	// Season 1 complete, season 2 being fetched, season 3 switched off.
	pilot.Have(catalogtest.InLibrary{TMDBID: slowHorses.TMDBID, Files: map[int]int{1: 6, 2: 1}, Monitored: map[int]bool{1: true, 2: true}})
	fresh := catalog.New(catalogtest.Locator(nil, pilot), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d, err = fresh.Title(ctx, catalog.Show, slowHorses.TMDBID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]bool{1: false, 2: false, 3: true}
	for _, sn := range d.Seasons {
		if sn.Requestable != want[sn.Number] {
			t.Errorf("season %d requestable = %v; want %v", sn.Number, sn.Requestable, want[sn.Number])
		}
	}
}
