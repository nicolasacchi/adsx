VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test lint tidy clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/adsx ./cmd/adsx

# Always install through make: plain `go install` stamps version "dev".
install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/adsx

test:
	go test -race -cover ./...

lint:
	golangci-lint run ./...

tidy:
	go mod tidy

clean:
	rm -rf bin/
