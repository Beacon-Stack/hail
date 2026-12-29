# Hail: notes for Claude Code

Hail is where the people who watch a Beacon library ask for movies and
shows. It is the only Beacon app meant for people who are not its owner,
and the one most likely to be reachable from the internet. Registered with
Pulse as type `request-manager`. Port 8686. The plan is
`../plans/requests-app.md`; sign-in, search, movie and show requests are built;
notifications are not.

The app was called "requests" while it was being built; the plan file
and the Pulse capability (`requests`) keep that word, and so does
anything about the things people ask for (`internal/core/requests`, the
Requests page). The app's own name is in `internal/version/version.go`,
the module path, the `HAIL_` env prefix and the image name.

## Working here

- Work on a branch and merge through a pull request. Never commit to `main`.
- `gh` commands target `Beacon-Stack/hail`.
- `make check` before pushing: lint, Go tests, frontend type-check and tests.
- Comments say what the code does and why, not how it got that way;
  history belongs in the commit message.
- SQL lives in `internal/db/migrations/` and `internal/db/queries/sqlite/`;
  run `make generate` after changing either and commit
  `internal/db/generated/` with it. Don't edit generated code by hand.
- `web/ui/src/shared/` is a copy of the `web-shared` repo. Change it
  there, not here.
- IDs are UUID strings; timestamps are RFC3339 UTC strings.
- huma ignores embedded structs, in inputs and in answers: repeat the
  fields. A title page once came back with no title because of this.
- The parent folder may hold a `go.work` that does not list this module:
  run Go with `GOWORK=off` there.

## Layout

```
cmd/hail/             entry point and wiring
internal/appmetrics/      Hail's own figures on /metrics
internal/api/             router, middleware (who is asking), v1 handlers, ws hub
internal/config/          Viper config (HAIL_* env vars)
internal/db/              SQLite open, goose migrations, sqlc queries
internal/pulse/           Pulse registration
internal/events/          in-process event bus
internal/core/plexid/     plex.tv: sign-in pin, account, the servers it can use
internal/core/plexidtest/ a stand-in plex.tv for tests
internal/core/users/      who is let in and as what; sessions
internal/core/catalog/    search, lists and title pages, asked of Prism and Pilot
internal/core/catalogtest/ stand-ins for Prism and Pilot in tests
internal/core/requests/   asking, deciding, handing to Prism or Pilot, tracking
web/ui/                   React + Vite; phone first, no sidebar
```

## Regression guard: who gets in

**Run `make test` before touching** `internal/api/middleware/`,
`internal/api/router.go`, `internal/core/users/` or
`web/ui/src/lib/auth.ts`. If one of these tests fails, fix the code, not
the test.

- **No local-network rule.** The other Beacon apps let a browser on the
  LAN in without a login. Here that would make every visitor an admin.
  The only use of "is this browser local" is first setup (below).
- Every `/api` route goes on `protected` (or the huma API mounted on it),
  never on `r`. The only open routes are `/health`,
  `/api/v1/auth/{me,plex/start,plex/check,logout}` and the static page.
- **A huma operation is admin-only unless registered with
  `v1.ForEveryone(...)`.** List every new operation in `adminEndpoints` or
  `everyoneEndpoints` in `internal/api/router_auth_test.go`;
  `TestAuth_EveryOperationIsListed` fails until you do. A route put on
  chi directly needs `middleware.RequireAdmin` if it is the admin's.
- An endpoint open to everyone must check ownership itself: a requester
  reads and changes their own things only. Take the person from
  `middleware.IdentityFrom(ctx)`, never from the request body.
- Who is let in (`users.signIn`): the account must own or be shared the
  configured Plex server, checked at plex.tv at every sign-in. The owner
  is always admin; others keep the role an admin gave them; blocked
  people are refused and their sessions end at once.
- **First setup** (`users.claim`): while no server is configured, only an
  account that owns a Plex server, signing in from a local address under
  a local host name, can claim the app. Without this the first stranger
  to find a fresh install would own it.
- A sign-in in progress belongs to the browser that started it (the
  `hail_signin` cookie holds its secret); knowing the pin is not
  enough.
- **No Plex token is stored or returned**, and the session cookie's value
  is stored only as a hash (`TestNothingSecretIsStored`,
  `TestNoAnswerCarriesAPlexToken`). Later features that call Prism or
  Pilot must keep their API keys out of every answer too.
- Capabilities sent to Pulse must not include `content:movies` or
  `content:tv`: that is how this app will find Prism and Pilot.

plex.tv's answers were checked against the real service on 2026-12-04;
`plexidtest` copies their shape. The whole sign-in has not yet been done
by hand with a second Plex account.

## Prism and Pilot

- No TMDB client here. Movies are asked of Prism and shows of Pilot
  (`/api/v1/discover/...`), found through Pulse by type `media-manager`
  plus `content:movies` or `content:tv`. Tracker and Morse declare those
  capabilities too, so the capability alone is not enough.
- "In the library" is not "ready to watch". Availability is worked out
  from each app's own list (`catalog.readMovies`, `readShows`), read at
  most once a minute, not from the discover results' `in_library` (which
  Pilot's lists do not carry at all).
- A failure reaching either app is logged in full and answered with
  "Movies/Shows cannot be looked up right now" and nothing else: the
  reason can hold internal addresses, and the caller may be any
  requester. Their API keys stay inside `catalog`.
- The home page's list buttons and filters are the Discover controls
  Prism and Pilot use (`shared/Discover.tsx`, `discoverState.ts`), with
  this app's own search box. `/api/v1/browse` passes the filters on:
  Prism takes them all, Pilot takes one genre, a service and a rating,
  so `catalog.BrowseFilter.query` sends a show's list nothing else
  (`TestBrowse_SendsEachAppTheFiltersItTakes`). Every value is checked
  here before it is passed along (`TestCatalog_BrowseWithFilters`).
- One app being down must leave the other half working
  (`TestSearch_OneAppDownLeavesTheOtherHalf`).

## Requests

- **This app adds things to the library and starts downloads.** Only
  `requests.fulfil` does it, only after an admin's approval (or for an
  admin's own request). Nothing a requester can call reaches
  `catalog.AddMovie`.
- A request is the caller's own: the person comes from the session,
  the title's name from Prism. Neither is read from the request body.
- One request in progress per title, held by a unique index
  (`requests_one_open`), not by a look-then-insert. A second person
  joins as a follower (`TestCreate_AtTheSameMoment`).
- Status moves with `DecideRequest ... WHERE status = from`, so two
  admins acting at once cannot both win, and approving twice adds the
  movie once (`TestApprove_AddsTheMovieOnceAndTracksIt`).
- A requester sees their own and joined requests only, never the reason
  Prism refused (it can name folders), and learns of someone else's
  request only that the title has been asked for.
- A show request names seasons or all of them. Seasons can be added
  only while it is pending (`WidenRequest ... WHERE status = 'pending'`);
  after approval, more seasons need a new request and a new approval
  (`TestShow_ASecondPersonAddsSeasonsWhileItWaits`).
- A season is requestable when Pilot lacks the show, or has the season
  unmonitored and incomplete. Specials (season 0) never are.
- A show is ready when every aired episode of the seasons asked for has
  a file; unaired episodes do not hold it open, and no files at all is
  not ready (`TestShowReady`).
- The first search runs in the background and its failure does not fail
  the request: the movie is monitored, so Prism keeps looking.
- `Track` changes nothing when Prism cannot be read. Unreadable is not
  "not downloaded" and not "gone".
- `apiFetch` (shared) shows `errors[0].message` before `detail`, and huma
  puts a wrapped Go error there. Do not pass `err` to `huma.NewError` on
  an endpoint a requester can call.

## Metrics

- `GET /metrics` serves Prometheus text. The core (`beacon_*`, `go_*`,
  `process_*`) comes from `pulse/pkg/metrics`; Hail's own figures are
  `hail_*`.
- **Admins only**: an admin's session, or the API key in `X-Api-Key`
  (Prometheus 2.55 and later send it with `http_headers`). A requester
  gets 403, anyone else 401, on the local network too. The other Beacon
  apps let a local scraper in without a key; that rule must not come
  here. How many people use the app and what state their requests are in
  is not a requester's business. The route is on chi, so
  `middleware.RequireAdmin` guards it, and it is in `adminEndpoints`
  (`TestMetrics_AreTheAdminsOnly`).
- **Nothing about a person or a title goes out**: no names, ids, emails,
  Plex ids, addresses, keys, notes or reasons
  (`TestMetrics_SayNothingAboutAnyone`). A scrape is copied to another
  system and kept there.
- Labels take a fixed handful of values: kind, role, status, outcome,
  and `target` for Prism or Pilot (`app` is already on every metric).
  Never a path, a query or an id. A new label value has to be added to
  the list in that test.
- Counted from the database or memory at scrape time:
  `internal/appmetrics`. Counted as it happens: `metrics.go` in
  `core/users` (sign-ins), `core/plexid` (calls to plex.tv),
  `core/catalog` (calls to Prism and Pilot, all through `Service.do`)
  and `core/requests`. Each has an `Instrument` that
  `appmetrics.Register` calls before the service is used; without it
  they count nothing.

## Regression guard: config from environment

Viper's `AutomaticEnv` silently ignores an env var whose key has neither a
`SetDefault` nor a `BindEnv` in `internal/config/load.go`. When you add a
setting, add it to `Load` **and** to `TestLoadFromEnv_Critical`.
