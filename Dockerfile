FROM oven/bun:1.3.9 AS web-build
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/tsconfig.json ./
COPY web/src/ ./src/
RUN bun run build

# ── Build stage ──────────────────────────────────────────────
FROM golang:1.26.11-alpine AS go-build
WORKDIR /src
RUN apk add --no-cache git
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal/ ./internal/
COPY --from=web-build /src/internal/hub/static/react/app.js ./internal/hub/static/react/app.js
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/muxd .

# ── Hub image ────────────────────────────────────────────────
FROM alpine:3.21 AS hub
RUN apk add --no-cache ca-certificates
COPY --from=go-build /out/muxd /usr/local/bin/muxd
EXPOSE 4097
ENTRYPOINT ["muxd", "hub"]

# ── Daemon image ─────────────────────────────────────────────
FROM alpine:3.21 AS daemon
RUN apk add --no-cache ca-certificates git
COPY --from=go-build /out/muxd /usr/local/bin/muxd
EXPOSE 4096
ENTRYPOINT ["muxd", "worker"]

# ── CLI image (TUI client) ──────────────────────────────────
FROM alpine:3.21 AS cli
RUN apk add --no-cache ca-certificates
COPY --from=go-build /out/muxd /usr/local/bin/muxd
ENTRYPOINT ["muxd"]
