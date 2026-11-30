# Stage 1: Build Go backend (cross-compiles natively on BUILDPLATFORM)
FROM --platform=$BUILDPLATFORM golang:1.27.0-alpine AS backend-build

WORKDIR /src

COPY fbs-core/go.mod fbs-core/go.sum ./
RUN go mod download

COPY fbs-core/ ./

ARG TARGETOS
ARG TARGETARCH

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/fbs ./cmd/server

# Stage 2: Build SvelteKit web dashboard (only runs for --target fbs)
FROM --platform=$BUILDPLATFORM oven/bun:1-alpine AS frontend-build

WORKDIR /app

COPY fbs-web/package.json fbs-web/bun.lock ./
RUN bun install --frozen-lockfile

COPY fbs-web/ ./
RUN bun run build

# Stage 3: Backend-only image (ghcr.io/i-got-this-faa/fbs-core)
FROM alpine:3.22 AS fbs-core

RUN addgroup -S fbs \
	&& adduser -S -G fbs fbs \
	&& mkdir -p /var/lib/fbs/data \
	&& chown -R fbs:fbs /var/lib/fbs

COPY --from=backend-build /out/fbs /usr/local/bin/fbs

ENV FBS_HTTP_ADDR=0.0.0.0:9000 \
	FBS_DB_PATH=/var/lib/fbs/fbs.db \
	FBS_DATA_DIR=/var/lib/fbs/data

USER fbs
VOLUME ["/var/lib/fbs"]
EXPOSE 9000

ENTRYPOINT ["fbs"]

# Stage 4: Full image with fbs-web console on :9001 (ghcr.io/i-got-this-faa/fbs)
FROM fbs-core AS fbs

COPY --from=frontend-build /app/build /srv/fbs-web

ENV FBS_WEB_ADDR=0.0.0.0:9001 \
	FBS_WEB_DIR=/srv/fbs-web

EXPOSE 9000 9001
