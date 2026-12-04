# ── Frontend build stage ──────────────────────────────────────────────────────
FROM node:22-alpine AS frontend

WORKDIR /app

# Copy the package files first so the dependency layer caches until they change.
COPY web/ui/package.json web/ui/package-lock.json ./web/ui/
RUN cd web/ui && npm ci

COPY web/ui/ ./web/ui/
RUN cd web/ui && npm run build
# Output lands in /app/web/static/

# ── Go build stage ───────────────────────────────────────────────────────────
FROM golang:1.25-alpine AS builder

ARG VERSION=dev
ARG BUILD_TIME=unknown

WORKDIR /app

# Download dependencies first so the layer caches until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Replace web/static/ with the freshly built frontend.
COPY --from=frontend /app/web/static/ ./web/static/

# No cgo dependencies (modernc.org/sqlite is pure Go), so the binary is static.
RUN CGO_ENABLED=0 GOOS=linux go build \
      -ldflags "-X github.com/beacon-stack/requests/internal/version.Version=${VERSION} \
                -X github.com/beacon-stack/requests/internal/version.BuildTime=${BUILD_TIME} \
                -s -w" \
      -o /requests ./cmd/requests

# ── Final stage ───────────────────────────────────────────────────────────────
FROM alpine:3.21

# ca-certificates: HTTPS to a media server reached over TLS.
# tzdata: correct local times in the UI.
RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 1000 requests

COPY --from=builder /requests /usr/local/bin/requests

# Beacon-stack-shaped defaults: the published image expects to land in a
# compose with a service named `pulse`. For standalone use, override these
# in the container's `environment:` block (see docker/docker-compose.yml).
ENV REQUESTS_DATABASE_PATH=/config/requests.db \
    REQUESTS_PULSE_URL=http://pulse:9696 \
    REQUESTS_LOG_LEVEL=info \
    TZ=UTC

# /config holds the database and settings.
VOLUME ["/config"]

EXPOSE 8686

USER requests

ENTRYPOINT ["/usr/local/bin/requests"]
