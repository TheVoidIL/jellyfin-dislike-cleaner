BINARY := bin/jellyfin-dislike-cleaner
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: test vet build docker-build clean

test:
	go test -v -race ./...

vet:
	go vet ./...

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/jellyfin-dislike-cleaner

docker-build:
	docker compose build

clean:
	rm -rf bin coverage.out
