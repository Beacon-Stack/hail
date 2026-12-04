# Requests

Where the people who watch your library ask for movies and shows. Part of
the Beacon media stack.

> **Status: early development.** Signing in, searching and asking for
> movies work. Asking for shows, and telling people when something is
> ready, are not built yet. "Requests" is a working
> name.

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
- **The owner decides.** Requests wait on the Requests page until an
  admin approves or declines them (with a reason the person sees). An
  admin's own requests go straight through.
- **Approved movies are handed to Prism**: added to its library, kept
  monitored, and searched for at once. The request reads "being fetched"
  until Prism has the file, then "ready to watch". If Prism will not
  take it, the admin sees why and can try again.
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

Movie requests go to Prism's library and that library's default quality
profile. Prism must have exactly one library for now.

If your Plex account owns more than one server, set `REQUESTS_PLEX_SERVER`
to the name of the one to use before signing in.

After that, anyone you have shared the server with in Plex can sign in,
from anywhere the app is reachable. To put it on the internet, put it
behind a reverse proxy with HTTPS and set `REQUESTS_SERVER_TRUSTED_PROXIES`
to the proxy's address.

Settings can come from `config.yaml` (see `config.example.yaml`) or from
`REQUESTS_*` environment variables.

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
| `POST /api/v1/requests` | Ask for a title (`kind`, `tmdb_id`, `note`) |
| `GET /api/v1/requests` | Your requests; every request for an admin |
| `POST /api/v1/requests/{id}/approve`, `/decline`, `/retry` | Decide (admin) |
| `GET /api/v1/people` | Everyone who has signed in (admin) |
| `PATCH /api/v1/people/{id}` | Change a role, block or unblock (admin) |

## Development

```sh
make web      # build the frontend into web/static
make build    # bin/requests
make check    # lint, Go tests, frontend type-check and tests
```

Go 1.25, SQLite (no cgo), React 19 + Vite. See `CLAUDE.md` for the layout
and the rules the tests guard.

## License

MIT
