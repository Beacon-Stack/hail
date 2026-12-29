package catalog_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/beacon-stack/hail/internal/core/catalog"
	"github.com/beacon-stack/hail/internal/core/catalogtest"
)

var (
	dune      = catalogtest.Title{TMDBID: 438631, Title: "Dune", Year: 2021}
	dunePart2 = catalogtest.Title{TMDBID: 693134, Title: "Dune: Part Two", Year: 2024}
	heat      = catalogtest.Title{TMDBID: 949, Title: "Heat", Year: 1995}
	duneShow  = catalogtest.Title{TMDBID: 90228, Title: "Dune: Prophecy", Year: 2024, Seasons: map[int]int{0: 2, 1: 6, 2: 6}}
	severance = catalogtest.Title{TMDBID: 95396, Title: "Severance", Year: 2022, Seasons: map[int]int{1: 9, 2: 10}}
)

func setup(t *testing.T) (*catalog.Service, *catalogtest.App, *catalogtest.App) {
	t.Helper()
	prism := catalogtest.Prism(t, dunePart2, dune, heat)
	pilot := catalogtest.Pilot(t, duneShow, severance)
	svc := catalog.New(catalogtest.Locator(prism, pilot), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return svc, prism, pilot
}

func byTitle(items []catalog.Item) map[string]catalog.Item {
	out := map[string]catalog.Item{}
	for _, it := range items {
		out[it.Title] = it
	}
	return out
}

func TestSearch_MergesMoviesAndShowsAndMarksWhatWeHave(t *testing.T) {
	svc, prism, pilot := setup(t)
	prism.Have(
		catalogtest.InLibrary{TMDBID: dune.TMDBID, Status: "downloaded"},
		catalogtest.InLibrary{TMDBID: dunePart2.TMDBID, Status: "released"},
	)
	pilot.Have(catalogtest.InLibrary{TMDBID: duneShow.TMDBID, Files: map[int]int{1: 6}})

	res := svc.Search(context.Background(), " dune ")
	if len(res.Missing) != 0 {
		t.Fatalf("missing = %v", res.Missing)
	}
	got := byTitle(res.Items)
	if len(res.Items) != 3 {
		t.Fatalf("%d results; want the two movies and the show: %+v", len(res.Items), res.Items)
	}
	for title, want := range map[string]struct {
		kind catalog.Kind
		a    catalog.Availability
	}{
		"Dune":           {catalog.Movie, catalog.Available},
		"Dune: Part Two": {catalog.Movie, catalog.Added},
		"Dune: Prophecy": {catalog.Show, catalog.Partial},
	} {
		if got[title].Kind != want.kind || got[title].Availability != want.a {
			t.Errorf("%s = %s %s; want %s %s", title, got[title].Kind, got[title].Availability, want.kind, want.a)
		}
	}
	// The exact title leads, though Prism listed it second.
	if res.Items[0].Title != "Dune" {
		t.Errorf("first result = %q; want the exact match", res.Items[0].Title)
	}
	if res.Items[0].PosterPath == "" || res.Items[0].Year != 2021 {
		t.Errorf("first result lost its details: %+v", res.Items[0])
	}
}

func TestSearch_NothingToAskForAnEmptyQuery(t *testing.T) {
	svc, prism, _ := setup(t)
	if res := svc.Search(context.Background(), "   "); len(res.Items) != 0 || len(res.Missing) != 0 {
		t.Errorf("empty search = %+v", res)
	}
	if n := prism.Count("/api/v1/discover/search"); n != 0 {
		t.Errorf("Prism was asked %d times for an empty search", n)
	}
}

func TestSearch_OneAppDownLeavesTheOtherHalf(t *testing.T) {
	svc, prism, _ := setup(t)
	prism.SetDown(true)
	res := svc.Search(context.Background(), "dune")
	if len(res.Missing) != 1 || res.Missing[0] != catalog.Movie {
		t.Errorf("missing = %v; want movies", res.Missing)
	}
	if len(res.Items) != 1 || res.Items[0].Kind != catalog.Show {
		t.Errorf("items = %+v; want the show alone", res.Items)
	}

	// An app that is not installed at all reads the same way.
	pilotOnly := catalog.New(catalogtest.Locator(nil, catalogtest.Pilot(t, severance)), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	res = pilotOnly.Search(context.Background(), "severance")
	if len(res.Missing) != 1 || res.Missing[0] != catalog.Movie || len(res.Items) != 1 {
		t.Errorf("with no Prism = %+v", res)
	}
}

// The library is read once a minute, not once per search.
func TestLibrary_IsReadOncePerMinute(t *testing.T) {
	svc, prism, _ := setup(t)
	for i := 0; i < 5; i++ {
		svc.Search(context.Background(), "dune")
	}
	if n := prism.Count("/api/v1/movies"); n != 1 {
		t.Errorf("Prism's movie list was read %d times for 5 searches; want 1", n)
	}
	if n := prism.Count("/api/v1/discover/search"); n != 5 {
		t.Errorf("Prism was searched %d times; want 5", n)
	}
}

func TestBrowse(t *testing.T) {
	svc, _, pilot := setup(t)
	pilot.Have(catalogtest.InLibrary{TMDBID: severance.TMDBID, Files: map[int]int{1: 9, 2: 10}})
	page, err := svc.Browse(context.Background(), catalog.Show, catalog.BrowseFilter{Category: "trending"})
	if err != nil {
		t.Fatal(err)
	}
	items := page.Items
	got := byTitle(items)
	if page.Page != 1 || page.TotalPages != 3 {
		t.Errorf("page %d of %d; want 1 of 3", page.Page, page.TotalPages)
	}
	if len(items) != 2 || got["Severance"].Availability != catalog.Available || got["Dune: Prophecy"].Availability != catalog.NotInLibrary {
		t.Errorf("browse = %+v", items)
	}
	pilot.SetDown(true)
	if _, err := svc.Browse(context.Background(), catalog.Show, catalog.BrowseFilter{Category: "trending"}); !errors.Is(err, catalog.ErrUnavailable) {
		t.Errorf("browse with Pilot down = %v", err)
	}
}

// Each app is sent the filters it takes and no others: Prism takes them
// all; Pilot takes one genre and none of the movie-only ones.
func TestBrowse_SendsEachAppTheFiltersItTakes(t *testing.T) {
	svc, prism, pilot := setup(t)
	filter := catalog.BrowseFilter{
		Category: "top-rated", Page: 2, Genres: []int{28, 35}, Provider: 8, MinRating: 7.5, Region: "GB",
		Sort: "newest", Decade: 1990, Runtime: "long", Language: "fr",
	}
	page, err := svc.Browse(context.Background(), catalog.Movie, filter)
	if err != nil {
		t.Fatal(err)
	}
	if page.Page != 2 || page.TotalPages != 3 {
		t.Errorf("movies: page %d of %d; want 2 of 3", page.Page, page.TotalPages)
	}
	want := "category=top-rated&decade=1990&genre=28%2C35&language=fr&min_rating=7.5&page=2&provider=8&region=GB&runtime=long&sort=newest"
	if got := prism.LastBrowse(); got != want {
		t.Errorf("Prism was asked\n  %s\nwant\n  %s", got, want)
	}

	if _, err := svc.Browse(context.Background(), catalog.Show, filter); err != nil {
		t.Fatal(err)
	}
	want = "category=top-rated&genre=28&min_rating=7.5&page=2&provider=8&region=GB"
	if got := pilot.LastBrowse(); got != want {
		t.Errorf("Pilot was asked\n  %s\nwant\n  %s", got, want)
	}

	// Nothing set: only the list is named.
	if _, err := svc.Browse(context.Background(), catalog.Movie, catalog.BrowseFilter{Category: "popular"}); err != nil {
		t.Fatal(err)
	}
	if got := prism.LastBrowse(); got != "category=popular" {
		t.Errorf("an empty filter asked Prism %q", got)
	}
}

func TestGenresAndProviders(t *testing.T) {
	svc, _, pilot := setup(t)
	genres, err := svc.Genres(context.Background(), catalog.Movie)
	if err != nil || len(genres) != 2 || genres[0] != (catalog.Named{ID: 28, Name: "Action"}) {
		t.Errorf("movie genres = %+v, %v", genres, err)
	}
	if shows, err := svc.Genres(context.Background(), catalog.Show); err != nil || len(shows) != 1 || shows[0].Name != "Drama" {
		t.Errorf("show genres = %+v, %v", shows, err)
	}
	providers, err := svc.Providers(context.Background(), catalog.Show, "GB")
	if err != nil || len(providers) != 1 || providers[0] != (catalog.Named{ID: 8, Name: "Netflix GB"}) {
		t.Errorf("providers = %+v, %v", providers, err)
	}
	pilot.SetDown(true)
	if _, err := svc.Genres(context.Background(), catalog.Show); !errors.Is(err, catalog.ErrUnavailable) {
		t.Errorf("genres with Pilot down = %v", err)
	}
}

func TestTitle_Movie(t *testing.T) {
	svc, prism, _ := setup(t)
	prism.Have(catalogtest.InLibrary{TMDBID: heat.TMDBID, Status: "downloaded"})

	d, err := svc.Title(context.Background(), catalog.Movie, heat.TMDBID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Heat" || d.Availability != catalog.Available || d.RuntimeMinutes != 120 || d.ReleaseDate != "1995-05-01" || len(d.Genres) != 1 {
		t.Errorf("detail = %+v", d)
	}
	if len(d.Cast) != 12 || d.Cast[0].Name != "Actor 0" {
		t.Errorf("cast = %d people; want the first 12", len(d.Cast))
	}
	if d, _ := svc.Title(context.Background(), catalog.Movie, dune.TMDBID); d.Availability != catalog.NotInLibrary {
		t.Errorf("a movie not in the library = %s", d.Availability)
	}
	if _, err := svc.Title(context.Background(), catalog.Movie, 1); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("unknown movie = %v", err)
	}
}

func TestTitle_ShowSeasons(t *testing.T) {
	svc, _, _ := setup(t)

	// Not in Pilot: every season is there to ask for, specials left out.
	d, err := svc.Title(context.Background(), catalog.Show, duneShow.TMDBID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Seasons) != 2 || d.Seasons[0].Number != 1 || d.Seasons[0].Episodes != 6 || d.Seasons[0].Availability != catalog.NotInLibrary {
		t.Errorf("seasons = %+v", d.Seasons)
	}
	if d.Network != "HBO" || d.Availability != catalog.NotInLibrary {
		t.Errorf("detail = %+v", d.Item)
	}

	// In Pilot with season 1 complete and season 2 started. A new service,
	// because the first one has already read the library for this minute.
	fresh, _, pilot2 := setup(t)
	pilot2.Have(catalogtest.InLibrary{TMDBID: severance.TMDBID, Files: map[int]int{1: 9, 2: 3}})
	d, err = fresh.Title(context.Background(), catalog.Show, severance.TMDBID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Availability != catalog.Partial || len(d.Seasons) != 2 ||
		d.Seasons[0].Availability != catalog.Available || d.Seasons[1].Availability != catalog.Partial {
		t.Errorf("Severance = %s, seasons %+v", d.Availability, d.Seasons)
	}

	pilot2.Have(catalogtest.InLibrary{TMDBID: duneShow.TMDBID})
	fresh2 := catalog.New(catalogtest.Locator(nil, pilot2), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	d, _ = fresh2.Title(context.Background(), catalog.Show, duneShow.TMDBID)
	if d.Availability != catalog.Added || d.Seasons[0].Availability != catalog.Added {
		t.Errorf("a show added with nothing downloaded = %s, %+v", d.Availability, d.Seasons)
	}
}
