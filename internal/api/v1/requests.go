package v1

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/beacon-stack/requests/internal/api/middleware"
	"github.com/beacon-stack/requests/internal/core/catalog"
	"github.com/beacon-stack/requests/internal/core/requests"
	"github.com/beacon-stack/requests/internal/core/users"
)

type requestBody struct {
	ID            string `json:"id"`
	Kind          string `json:"kind" enum:"movie,show"`
	TMDBID        int    `json:"tmdb_id"`
	Title         string `json:"title"`
	Year          int    `json:"year,omitempty"`
	PosterPath    string `json:"poster_path,omitempty" doc:"TMDB image path"`
	Status        string `json:"status" enum:"pending,processing,available,declined,failed" doc:"pending: waiting for an admin. processing: being fetched. failed: could not be handed to Prism; an admin can retry"`
	Note          string `json:"note,omitempty" doc:"From the person who asked"`
	AllSeasons    bool   `json:"all_seasons,omitempty" doc:"Shows: every season was asked for, including ones announced later"`
	Seasons       []int  `json:"seasons,omitempty" doc:"Shows: the seasons asked for, when not all"`
	DeclineReason string `json:"decline_reason,omitempty"`
	Error         string `json:"error,omitempty" doc:"Why it failed. Admins only"`
	RequestedBy   string `json:"requested_by,omitempty" doc:"Name of the person who asked first"`
	Mine          bool   `json:"mine" doc:"The caller asked for it first"`
	Followers     int    `json:"followers" doc:"How many others asked for it too"`
	DecidedBy     string `json:"decided_by,omitempty"`
	CreatedAt     string `json:"created_at" doc:"RFC3339 UTC"`
	DecidedAt     string `json:"decided_at,omitempty" doc:"RFC3339 UTC"`
	AvailableAt   string `json:"available_at,omitempty" doc:"RFC3339 UTC"`
}

func toRequest(r requests.Request, viewer users.User) requestBody {
	b := requestBody{
		ID: r.ID, Kind: string(r.Kind), TMDBID: r.TMDBID, Title: r.Title, Year: r.Year, PosterPath: r.PosterPath,
		Status: r.Status, Note: r.Note, AllSeasons: r.AllSeasons, Seasons: r.Seasons, DeclineReason: r.DeclineReason, RequestedBy: r.UserName,
		Mine: r.UserID == viewer.ID, Followers: r.Followers, DecidedBy: r.DecidedBy,
		CreatedAt: rfc3339(r.CreatedAt), DecidedAt: rfc3339(r.DecidedAt), AvailableAt: rfc3339(r.AvailableAt),
	}
	if viewer.IsAdmin() {
		b.Error = r.Error
	}
	return b
}

type createRequestInput struct {
	Body struct {
		Kind       string `json:"kind" enum:"movie,show"`
		TMDBID     int    `json:"tmdb_id" minimum:"1"`
		Note       string `json:"note,omitempty" maxLength:"500" doc:"Anything the admin should know"`
		AllSeasons bool   `json:"all_seasons,omitempty" doc:"Shows: ask for every season, including ones announced later"`
		Seasons    []int  `json:"seasons,omitempty" maxItems:"200" doc:"Shows: the seasons to ask for, when not all"`
	}
}

type createRequestOutput struct {
	Body struct {
		Request requestBody `json:"request"`
		Joined  bool        `json:"joined" doc:"Someone had already asked; the caller was added to their request"`
	}
}

type listRequestsOutput struct {
	Body struct {
		Requests []requestBody `json:"requests"`
	}
}

type requestIDInput struct {
	ID string `path:"id" maxLength:"64"`
}

type declineInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		Reason string `json:"reason,omitempty" maxLength:"500" doc:"Shown to the people who asked"`
	}
}

type requestOutput struct {
	Body requestBody
}

// requestError turns a failure into an answer. A requester may be the
// caller, so nothing about Prism beyond "not reachable" is said here.
func requestError(err error) error {
	var refused requests.RefusedError
	switch {
	case errors.As(err, &refused):
		return huma.NewError(http.StatusConflict, refused.Reason)
	case errors.Is(err, requests.ErrNotFound):
		return huma.NewError(http.StatusNotFound, "No such request.")
	case errors.Is(err, catalog.ErrNotFound):
		return huma.NewError(http.StatusNotFound, "No such title.")
	case errors.Is(err, catalog.ErrUnavailable):
		return huma.NewError(http.StatusBadGateway, "The library cannot be reached right now. Try again in a minute.")
	default:
		// The cause is in the server's log; it is not sent, because
		// the caller may be anyone who can sign in.
		return huma.NewError(http.StatusInternalServerError, "Something went wrong. Try again.")
	}
}

// RegisterRequestRoutes registers asking for titles and deciding on them.
func RegisterRequestRoutes(api huma.API, svc *requests.Service) {
	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "create-request",
		Method:      http.MethodPost,
		Path:        "/api/v1/requests",
		Summary:     "Ask for a title",
		Description: "The request is the caller's own; there is no way to ask on someone else's behalf. If the title has already been asked for, the caller joins that request. A show needs all_seasons or seasons; seasons added to a request nobody has decided on widen it. An admin's own request is approved as it is made.",
		Tags:        []string{"Requests"},
	}), func(ctx context.Context, in *createRequestInput) (*createRequestOutput, error) {
		id, _ := middleware.IdentityFrom(ctx)
		if id.ViaAPIKey {
			return nil, huma.NewError(http.StatusForbidden, "A request belongs to a person. Sign in to ask for something.")
		}
		req, joined, err := svc.Create(ctx, id.User, catalog.Kind(in.Body.Kind), in.Body.TMDBID, in.Body.Note, requests.Want{All: in.Body.AllSeasons, Seasons: in.Body.Seasons})
		if err != nil {
			return nil, requestError(err)
		}
		out := &createRequestOutput{}
		out.Body.Request = toRequest(req, id.User)
		out.Body.Request.RequestedBy = ""
		out.Body.Joined = joined
		return out, nil
	})

	huma.Register(api, ForEveryone(huma.Operation{
		OperationID: "list-requests",
		Method:      http.MethodGet,
		Path:        "/api/v1/requests",
		Summary:     "List requests",
		Description: "An admin gets every request. Anyone else gets the ones they made or joined. Waiting ones come first.",
		Tags:        []string{"Requests"},
	}), func(ctx context.Context, _ *struct{}) (*listRequestsOutput, error) {
		id, _ := middleware.IdentityFrom(ctx)
		list, err := svc.List(ctx, id.User)
		if err != nil {
			return nil, requestError(err)
		}
		out := &listRequestsOutput{}
		out.Body.Requests = make([]requestBody, 0, len(list))
		for _, r := range list {
			out.Body.Requests = append(out.Body.Requests, toRequest(r, id.User))
		}
		return out, nil
	})

	decide := func(act func(ctx context.Context, admin users.User, id string) (requests.Request, error)) func(ctx context.Context, in *requestIDInput) (*requestOutput, error) {
		return func(ctx context.Context, in *requestIDInput) (*requestOutput, error) {
			id, _ := middleware.IdentityFrom(ctx)
			req, err := act(ctx, id.User, in.ID)
			if err != nil {
				return nil, requestError(err)
			}
			return &requestOutput{Body: toRequest(req, id.User)}, nil
		}
	}
	huma.Register(api, huma.Operation{
		OperationID: "approve-request",
		Method:      http.MethodPost,
		Path:        "/api/v1/requests/{id}/approve",
		Summary:     "Approve a request and hand it to Prism",
		Description: "Answers with the request as processing, or as failed with the reason when Prism would not take it.",
		Tags:        []string{"Requests"},
	}, decide(svc.Approve))
	huma.Register(api, huma.Operation{
		OperationID: "retry-request",
		Method:      http.MethodPost,
		Path:        "/api/v1/requests/{id}/retry",
		Summary:     "Try a failed request again",
		Tags:        []string{"Requests"},
	}, decide(svc.Retry))

	huma.Register(api, huma.Operation{
		OperationID: "decline-request",
		Method:      http.MethodPost,
		Path:        "/api/v1/requests/{id}/decline",
		Summary:     "Decline a request",
		Tags:        []string{"Requests"},
	}, func(ctx context.Context, in *declineInput) (*requestOutput, error) {
		id, _ := middleware.IdentityFrom(ctx)
		req, err := svc.Decline(ctx, id.User, in.ID, in.Body.Reason)
		if err != nil {
			return nil, requestError(err)
		}
		return &requestOutput{Body: toRequest(req, id.User)}, nil
	})
}
