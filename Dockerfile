FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/torrent ./third_party/torrent
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath -ldflags "-s -w${VERSION:+ -X main.version=${VERSION}}" \
    -o /out/cloud-torrent ./cmd/cloud-torrent

FROM alpine:3.24.4
RUN apk add --no-cache ca-certificates ffmpeg libass font-dejavu \
    && addgroup -S -g 10001 cloud-torrent \
    && adduser -S -D -H -u 10001 -G cloud-torrent cloud-torrent \
    && mkdir -p /downloads /config /media \
    && chown cloud-torrent:cloud-torrent /downloads /config /media
COPY --from=build /out/cloud-torrent /usr/local/bin/cloud-torrent
WORKDIR /
ENV XDG_CACHE_HOME=/config/.cache
USER 10001:10001
VOLUME ["/downloads", "/config", "/media"]
EXPOSE 3000/tcp 50007/tcp 50007/udp 50008/tcp 50008/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -q -O /dev/null "http://127.0.0.1:${PORT:-3000}/readyz" || exit 1
ENTRYPOINT ["/usr/local/bin/cloud-torrent"]
CMD ["--config-path", "/config/cloud-torrent.json"]
