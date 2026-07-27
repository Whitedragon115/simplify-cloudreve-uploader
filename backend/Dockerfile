# syntax=docker/dockerfile:1

# ---- build ----------------------------------------------------------------
FROM golang:1.24-alpine AS build

WORKDIR /src

# Dependencies are their own layer, so editing source does not re-download them.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

ARG VERSION=docker

# CGO stays off so the result is a static binary: the SQLite driver is pure Go,
# which is what lets the runtime image be this small.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/server ./cmd/server

# ---- runtime --------------------------------------------------------------
FROM alpine:3.21

# ca-certificates for the HTTPS calls to Cloudreve; wget backs the healthcheck.
RUN apk add --no-cache ca-certificates tzdata wget \
    && adduser -D -H -u 10001 uploader

COPY --from=build /out/server /usr/local/bin/server

# The SQLite file lives here. Mount a volume over it or the grant and the
# gallery are lost on every redeploy.
RUN mkdir -p /data && chown uploader:uploader /data
VOLUME ["/data"]

USER uploader
WORKDIR /data

ENV APP_ENV=production \
    APP_ADDR=:8080 \
    DATABASE_PATH=/data/uploader.db

EXPOSE 8080

# Liveness, deliberately not readiness: a fresh deployment has no Cloudreve
# grant yet, and marking the container unhealthy for that would stop the web
# tier from ever starting and leave nowhere to authorise from.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/v1/health || exit 1

ENTRYPOINT ["/usr/local/bin/server"]
