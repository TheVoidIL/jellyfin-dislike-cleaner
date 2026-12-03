FROM golang:1.24-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal

ARG VERSION=1.0.0
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/jellyfin-dislike-cleaner ./cmd/jellyfin-dislike-cleaner

FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /out/jellyfin-dislike-cleaner /jellyfin-dislike-cleaner

USER 1000:1000
ENTRYPOINT ["/jellyfin-dislike-cleaner"]
