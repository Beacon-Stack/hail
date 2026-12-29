# Hail

Where the people who watch your library ask for movies and shows: they
hail it, the owner approves, and it arrives. Part of the Beacon media
stack.

> **Status: early development.** Signing in, searching and asking for
> movies and shows work. Telling people when something is ready is not
> built yet.

## What it does today

- **Sign in with Plex.** Nobody gets an account or a password here. A
  person signs in with their Plex account and is let in when that account
  owns, or has been given access to, your Plex server.
- **The owner runs it.** The Plex server's owner is the admin. Everyone
  else can (soon) ask for things, and nothing more.
- **Search** movies and shows in one box, with what your library already
  has of each: nothing, added, some episodes, or ready to watch. Movies
  come from Prism and shows from Pilot, both found through Pulse; if one
  is down the other half still works.
- **Title pages** with the overview, cast and, for a show, each season's
  state. The home page lists what is trending and coming soon.
- **Ask for a movie** from its page, with an optional note. A second
  person asking for the same movie joins the first request.
- **Ask for a show** by ticking the seasons you want, or every season
  (which also brings new ones as they come out). Seasons already here
  or already being fetched cannot be ticked. While a request waits,
  another person can add seasons to it; once approved it stays as it is.
- **The owner decides.** Requests wait on the Requests page until an
  admin approves or declines them (with a reason the person sees). An
  admin's own requests go straight through.
- **Approved movies are handed to Prism**: added to its library, kept
  monitored, and searched for at once. The request reads "being fetched"
  until Prism has the file, then "ready to watch". If Prism will not
  take it, the admin sees why and can try again.
- **Approved shows are handed to Pilot**: added if new, the chosen
  seasons switched on and searched for. The request is ready when every
  episode that has aired, in the seasons asked for, has a file.
- **People page** for admins: who has signed in, make someone an admin,
  block someone.

Unlike the other Beacon apps, nobody is let in for being on your network:
this app is meant for people who are not you.

## Running it

```sh
docker compose -f docker/docker-compose.yml up -d
```

Then, **from a device on the same network as the app**, open
`http://<host>:8686` and sign in with the Plex account that owns your
server. That first sign-in sets the app up: it becomes yours and learns
which Plex server it serves. Until then nobody else can sign in, and the
first sign-in is refused from outside your network.

Requests go to the library in Prism (movies) or Pilot (shows) and that
library's default quality profile. Each must have exactly one library
for now.

If your Plex account owns more than one server, set `HAIL_PLEX_SERVER`
to the name of the one to use before signing in.

After that, anyone you have shared the server with in Plex can sign in,
from anywhere the app is reachable. To put it on the internet, put it
behind a reverse proxy with HTTPS and set `HAIL_SERVER_TRUSTED_PROXIES`
to the proxy's address.

Settings can come from `config.yaml` (see `config.example.yaml`) or from
`HAIL_*` environment variables.

## What it keeps

Each person's Plex account number and name, and their sessions. It asks
plex.tv who is signing in and which servers they can use, then forgets the
Plex token: none is stored. It never touches media files. Posters and
cast photos are loaded by the browser straight from TMDB.

## API

Interactive docs are at `/api/docs` (admins). Scripts send the API key
(`auth.api_key` in `config.yaml`) as `X-Api-Key`; it acts as an admin.

| Endpoint | What it does |
|---|---|
| `GET /api/v1/auth/me` | Who is signed in, and whether the app is set up |
| `POST /api/v1/auth/plex/start`, `/check` | Sign in with Plex |
| `POST /api/v1/auth/logout` | Sign out |
| `GET /api/v1/search?q=` | Movies and shows matching a title |
| `GET /api/v1/browse?kind=&category=` | Trending, popular or coming soon |
| `GET /api/v1/movies/{tmdbId}`, `/shows/{tmdbId}` | A title's page |
| `POST /api/v1/requests` | Ask for a title (`kind`, `tmdb_id`, `note`; for a show `seasons` or `all_seasons`) |
| `GET /api/v1/requests` | Your requests; every request for an admin |
| `POST /api/v1/requests/{id}/approve`, `/decline`, `/retry` | Decide (admin) |
| `GET /api/v1/people` | Everyone who has signed in (admin) |
| `PATCH /api/v1/people/{id}` | Change a role, block or unblock (admin) |
| `GET /metrics` | Metrics for Prometheus (admin) |

## Metrics

`GET /metrics` gives Prometheus the app's internal counts and timings:
people, sessions, sign-ins, requests and how long the oldest has waited,
calls to Prism, Pilot and plex.tv, plus HTTP, database, log and memory
figures. It names no person and no title. It is for admins only, so
Prometheus (2.55 or later) needs the API key:

```yaml
scrape_configs:
  - job_name: hail
    static_configs:
      - targets: ["hail:8686"]
    http_headers:
      X-Api-Key:
        secrets: ["<auth.api_key from config.yaml>"]
```

## Development

```sh
make web      # build the frontend into web/static
make build    # bin/hail
make check    # lint, Go tests, frontend type-check and tests
```

Go 1.25, SQLite (no cgo), React 19 + Vite. See `CLAUDE.md` for the layout
and the rules the tests guard.

## License

MIT
