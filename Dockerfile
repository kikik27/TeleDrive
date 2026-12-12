FROM oven/bun:1-alpine AS ui-build
ARG VERSION=dev
WORKDIR /src
COPY openapi ./openapi
COPY ui/package.json ui/bun.lock ./ui/
RUN bun install --frozen-lockfile --cwd ui
COPY ui ./ui
RUN VERSION="${VERSION}" bun run --cwd ui build

FROM golang:1.26-alpine AS build
WORKDIR /src
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN apk add --no-cache ca-certificates git
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui-build /src/ui/dist ./ui/dist
RUN mkdir -p /out/cache/images/video-thumbs
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /out/teldrive ./cmd/teldrive

# Official cloudflared binary for optional 1-click Tunnel from the web UI
FROM cloudflare/cloudflared:latest AS cloudflared

# Alpine runtime with ffmpeg (video thumbs) + cloudflared (optional quick/named tunnel).
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata ffmpeg \
    && adduser -D -H -u 65532 teldrive \
    && mkdir -p /etc/teldrive \
    && chown -R 65532:65532 /etc/teldrive
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared
COPY --from=build --chown=65532:65532 /out/cache/ /var/cache/teldrive/
ENV TELDRIVE_CACHE_IMAGES_DIRECTORY=/var/cache/teldrive/images
ENV GOMEMLIMIT=1100MiB
COPY --from=build /out/teldrive /usr/bin/teldrive
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/bin/teldrive"]
CMD ["run", "--config", "/etc/teldrive/config.toml"]
