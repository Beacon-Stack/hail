package v1

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/beacon-stack/requests/internal/api/middleware"
	"github.com/beacon-stack/requests/internal/core/users"
)

// everyoneKey marks an operation any signed-in person may call.
const everyoneKey = "audience"

// ForEveryone opens an operation to requesters as well as admins. Without
// it an operation is for admins only.
func ForEveryone(op huma.Operation) huma.Operation {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[everyoneKey] = "everyone"
	return op
}

// AdminUnlessForEveryone refuses a requester every operation that has not
// been opened with ForEveryone. It covers operations registered by other
// packages too (the log routes), which have no check of their own.
func AdminUnlessForEveryone(api huma.API) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if op := ctx.Operation(); op != nil && op.Metadata[everyoneKey] == "everyone" {
			next(ctx)
			return
		}
		id, ok := middleware.IdentityFrom(ctx.Context())
		if !ok || !id.User.IsAdmin() {
			_ = huma.WriteErr(api, ctx, http.StatusForbidden, "Only an admin can do that.")
			return
		}
		next(ctx)
	}
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

type personBody struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AvatarURL  string `json:"avatar_url,omitempty"`
	Role       string `json:"role" enum:"admin,requester"`
	Blocked    bool   `json:"blocked" doc:"A blocked person cannot sign in"`
	CreatedAt  string `json:"created_at" doc:"First sign-in, RFC3339 UTC"`
	LastSeenAt string `json:"last_seen_at" doc:"Latest sign-in, RFC3339 UTC"`
}

func toPerson(u users.User) personBody {
	return personBody{
		ID: u.ID, Name: u.Name, AvatarURL: u.AvatarURL, Role: u.Role, Blocked: u.Blocked,
		CreatedAt: rfc3339(u.CreatedAt), LastSeenAt: rfc3339(u.LastSeenAt),
	}
}

type listPeopleOutput struct {
	Body struct {
		People []personBody `json:"people"`
	}
}

type updatePersonInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		Role    *string `json:"role,omitempty" enum:"admin,requester" doc:"Leave out to keep"`
		Blocked *bool   `json:"blocked,omitempty" doc:"Leave out to keep"`
	}
}

type personOutput struct {
	Body personBody
}

// RegisterUserRoutes registers the admin's view of who has signed in.
func RegisterUserRoutes(api huma.API, svc *users.Service) {
	huma.Register(api, huma.Operation{
		OperationID: "list-people",
		Method:      http.MethodGet,
		Path:        "/api/v1/people",
		Summary:     "List everyone who has signed in",
		Tags:        []string{"People"},
	}, func(ctx context.Context, _ *struct{}) (*listPeopleOutput, error) {
		list, err := svc.List(ctx)
		if err != nil {
			return nil, huma.NewError(http.StatusInternalServerError, "could not list people", err)
		}
		out := &listPeopleOutput{}
		out.Body.People = make([]personBody, 0, len(list))
		for _, u := range list {
			out.Body.People = append(out.Body.People, toPerson(u))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-person",
		Method:      http.MethodPatch,
		Path:        "/api/v1/people/{id}",
		Summary:     "Change a person's role or block them",
		Description: "Blocking ends the person's sessions at once. Nobody can change their own access.",
		Tags:        []string{"People"},
	}, func(ctx context.Context, in *updatePersonInput) (*personOutput, error) {
		id, _ := middleware.IdentityFrom(ctx)
		u, err := svc.SetAccess(ctx, id.User.ID, in.ID, in.Body.Role, in.Body.Blocked)
		var invalid users.InvalidChangeError
		switch {
		case errors.As(err, &invalid):
			return nil, huma.NewError(http.StatusUnprocessableEntity, invalid.Reason)
		case errors.Is(err, users.ErrNotFound):
			return nil, huma.NewError(http.StatusNotFound, "No such person.")
		case err != nil:
			return nil, huma.NewError(http.StatusInternalServerError, "could not save the change", err)
		}
		return &personOutput{Body: toPerson(u)}, nil
	})
}
