package v1

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/beacon-stack/requests/internal/api/middleware"
	"github.com/beacon-stack/requests/internal/core/catalog"
	"github.com/beacon-stack/requests/internal/core/requests"
)

type titleBody struct {
	Kind         string  `json:"kind" enum:"movie,show"`
	TMDBID       int     `json:"tmdb_id"`
	Title        string  `json:"title"`
	Year         int     `json:"year,omitempty"`
	Overview     string  `json:"overview,omitempty"`
	PosterPath   string  `json:"poster_path,omitempty" doc:"TMDB image path"`
	Rating       float64 `json:"rating,omitempty" doc:"TMDB score out of 10"`
	Availability string  `json:"availability" enum:"none,added,partial,available" doc:"none: not in the library. added: in the library, nothing to watch yet. partial: some episodes. available: ready to watch"`
	Request      string  `json:"request,omitempty" enum:"pending,processing,failed" doc:"Set when someone has asked for it and it is not here yet"`
	RequestMine  bool    `json:"request_mine,omitempty" doc:"The caller is one of the people who asked"`
}

func toTitle(it catalog.Item) titleBody {
	return titleBody{
		Kind: string(it.Kind), TMDBID: it.TMDBID, Title: it.Title, Year: it.Year, Overview: it.Overview,
		PosterPath: it.PosterPath, Rating: it.Rating, Availability: string(it.Availability),
	}
}

// asked is the requests in progress, for marking titles.
type asked map[catalog.Kind]map[int]requests.Open

// openRequests loads what has been asked for, as the caller may see it.
// Failing to load it leaves titles unmarked rather than failing a search.
func openRequests(ctx context.Context, reqs *requests.Service) asked {
	id, ok := middleware.IdentityFrom(ctx)
	if !ok || reqs == nil {
		return nil
	}
	open, err := reqs.OpenByTitle(ctx, id.User)
	if err != nil {
		return nil
	}
	return open
}

// mark says whether a title has been asked for. A requester who did not
// ask learns only that it is on its way, not that handing it over failed.
func (a asked) mark(kind catalog.Kind, tmdbID int) (status string, mine bool) {
	o, ok := a[kind][tmdbID]
	if !ok {
		return "", false
	}
	if !o.Mine && o.Status == requests.StatusFailed {
		return requests.StatusPending, false
	}
	return o.Status, o.Mine
}

func toTitles(items []catalog.Item, open asked) []titleBody {
	out := make([]titleBody, 0, len(items))
	for _, it := range items {
		b := toTitle(it)
		b.Request, b.RequestMine = open.mark(it.Kind, it.TMDBID)
		out = append(out, b)
	}
	return out
}

type searchInput struct {
	Query string `query:"q" maxLength:"200" doc:"Title to look for"`
}

type searchOutput struct {
	Body struct {
		Results []titleBody `json:"results"`
		Missing []string    `json:"missing" doc:"Kinds that could not be searched just now: movie, show"`
	}
}

type browseInput struct {
	Kind     string `query:"kind" enum:"movie,show" required:"true"`
	Category string `query:"category" enum:"trending,popular,coming-soon" default:"trending"`
}

type browseOutput struct {
	Body struct {
		Results []titleBody `json:"results"`
	}
}

type titleInput struct {
	TMDBID int `path:"tmdbId" minimum:"1"`
}

type castBody struct {
	Name        string `json:"name"`
	Character   string `json:"character,omitempty"`
	ProfilePath string `json:"profile_path,omitempty" doc:"TMDB image path"`
}

type seasonBody struct {
	Number       int    `json:"number"`
	Episodes     int    `json:"episodes"`
	AirDate      string `json:"air_date,omitempty"`
	Availability string `json:"availability" enum:"none,added,partial,available"`
	Requestable  bool   `json:"requestable" doc:"Asking for this season would fetch something: it is not here and not already being fetched"`
}

// titleDetailBody repeats titleBody's fields instead of embedding it:
// huma leaves an embedded struct's fields out of the answer.
type titleDetailBody struct {
	Kind           string       `json:"kind" enum:"movie,show"`
	TMDBID         int          `json:"tmdb_id"`
	Title          string       `json:"title"`
	Year           int          `json:"year,omitempty"`
	Overview       string       `json:"overview,omitempty"`
	PosterPath     string       `json:"poster_path,omitempty" doc:"TMDB image path"`
	Rating         float64      `json:"rating,omitempty" doc:"TMDB score out of 10"`
	Availability   string       `json:"availability" enum:"none,added,partial,available"`
	Request        string       `json:"request,omitempty" enum:"pending,processing,failed" doc:"Set when someone has asked for it and it is not here yet"`
	RequestMine    bool         `json:"request_mine,omitempty" doc:"The caller is one of the people who asked"`
	RequestAll     bool         `json:"request_all_seasons,omitempty" doc:"Shows: the request is for every season"`
	RequestSeasons []int        `json:"request_seasons,omitempty" doc:"Shows: the seasons the request is for, when not all"`
	BackdropPath   string       `json:"backdrop_path,omitempty" doc:"TMDB image path"`
	Genres         []string     `json:"genres"`
	Cast           []castBody   `json:"cast"`
	RuntimeMinutes int          `json:"runtime_minutes,omitempty" doc:"Movies"`
	ReleaseDate    string       `json:"release_date,omitempty" doc:"Movies"`
	Network        string       `json:"network,omitempty" doc:"Shows"`
	Status         string       `json:"status,omitempty" doc:"Shows: continuing, ended or upcoming"`
	FirstAirDate   string       `json:"first_air_date,omitempty" doc:"Shows"`
	Seasons        []seasonBody `json:"seasons" doc:"Shows; specials are left out"`
}

type titleOutput struct {
	Body titleDetailBody
}

// catalogError turns a lookup failure into an answer fit for anyone who
// can sign in: which half is unreachable, never why or where.
func catalogError(kind catalog.Kind, err error) error {
	what := "Movies"
	if kind == catalog.Show {
		what = "Shows"
	}
	if errors.Is(err, catalog.ErrNotFound) {
		return huma.NewError(http.StatusNotFound, "No such title.")
	}
	return huma.NewError(http.StatusBadGateway, what+" cannot be looked up right now. Try again in a minute.")
}

// RegisterCatalogRoutes registers search, browsing and title pages. They
// are open to everyone who is signed in.
func RegisterCatalogRoutes(api huma.API, svc *catalog.Service, reqs *requests.Service) {
	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "search-titles",
		Method:      http.MethodGet,
		Path:        "/api/v1/search",
		Summary:     "Search movies and shows",
		Description: "Movies come from Prism and shows from Pilot. When one of them cannot be reached the other half is still returned and `missing` names what is absent.",
		Tags:        []string{"Catalog"},
	}), func(ctx context.Context, in *searchInput) (*searchOutput, error) {
		res := svc.Search(ctx, in.Query)
		out := &searchOutput{}
		out.Body.Results = toTitles(res.Items, openRequests(ctx, reqs))
		out.Body.Missing = make([]string, 0, len(res.Missing))
		for _, k := range res.Missing {
			out.Body.Missing = append(out.Body.Missing, string(k))
		}
		return out, nil
	})

	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "browse-titles",
		Method:      http.MethodGet,
		Path:        "/api/v1/browse",
		Summary:     "Trending, popular and upcoming titles",
		Tags:        []string{"Catalog"},
	}), func(ctx context.Context, in *browseInput) (*browseOutput, error) {
		kind := catalog.Kind(in.Kind)
		items, err := svc.Browse(ctx, kind, in.Category)
		if err != nil {
			return nil, catalogError(kind, err)
		}
		out := &browseOutput{}
		out.Body.Results = toTitles(items, openRequests(ctx, reqs))
		return out, nil
	})

	detail := func(kind catalog.Kind) func(ctx context.Context, in *titleInput) (*titleOutput, error) {
		return func(ctx context.Context, in *titleInput) (*titleOutput, error) {
			d, err := svc.Title(ctx, kind, in.TMDBID)
			if err != nil {
				return nil, catalogError(kind, err)
			}
			body := titleDetailBody{
				Kind: string(d.Kind), TMDBID: d.TMDBID, Title: d.Title, Year: d.Year, Overview: d.Overview,
				PosterPath: d.PosterPath, Rating: d.Rating, Availability: string(d.Availability),
				BackdropPath: d.BackdropPath, Genres: d.Genres,
				RuntimeMinutes: d.RuntimeMinutes, ReleaseDate: d.ReleaseDate,
				Network: d.Network, Status: d.Status, FirstAirDate: d.FirstAirDate,
				Cast: make([]castBody, 0, len(d.Cast)), Seasons: make([]seasonBody, 0, len(d.Seasons)),
			}
			if body.Genres == nil {
				body.Genres = []string{}
			}
			open := openRequests(ctx, reqs)
			if body.Request, body.RequestMine = open.mark(kind, d.TMDBID); body.Request != "" {
				body.RequestAll, body.RequestSeasons = open[kind][d.TMDBID].AllSeasons, open[kind][d.TMDBID].Seasons
			}
			for _, c := range d.Cast {
				body.Cast = append(body.Cast, castBody(c))
			}
			for _, sn := range d.Seasons {
				body.Seasons = append(body.Seasons, seasonBody{Number: sn.Number, Episodes: sn.Episodes, AirDate: sn.AirDate, Availability: string(sn.Availability), Requestable: sn.Requestable})
			}
			return &titleOutput{Body: body}, nil
		}
	}
	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "get-movie",
		Method:      http.MethodGet,
		Path:        "/api/v1/movies/{tmdbId}",
		Summary:     "A movie's page",
		Tags:        []string{"Catalog"},
	}), detail(catalog.Movie))
	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "get-show",
		Method:      http.MethodGet,
		Path:        "/api/v1/shows/{tmdbId}",
		Summary:     "A show's page, with its seasons",
		Tags:        []string{"Catalog"},
	}), detail(catalog.Show))
}
