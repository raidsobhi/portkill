.PHONY: build test install

# Tagged builds report the tag; other builds fall back to the commit (or dev).
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
VERSION := $(VERSION:v%=%)
LDFLAGS = -s -w -X main.version=$(VERSION)

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/portkill ./cmd/portkill
test:
	go test ./...
install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/portkill
