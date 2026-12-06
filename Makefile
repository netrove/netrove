# Common development tasks. CI runs the same targets.

VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
PKG        := github.com/netrove/netrove/internal/buildinfo
LDFLAGS    := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT) -X $(PKG).BuildDate=$(BUILD_DATE)
IMAGE      ?= netrove/netrove:dev

.PHONY: all build test lint generate check-generate ui check-ui run image clean

all: generate lint test build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/netrove ./cmd/netrove

test:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run

generate:
	go generate ./...

# Fails when generated code is out of date with api/openapi.yaml.
check-generate: generate
	@git diff --exit-code -- internal/apigen pkg/client || \
	  (echo "generated code is stale: run 'make generate' and commit the result" >&2; exit 1)

# Rebuilds the web UI into web/dist, which is committed and embedded.
ui:
	cd web/ui && npm ci && npm run generate && npm test && npm run build

# Fails when the committed UI bundle or its API types are out of date.
check-ui: ui
	@git diff --exit-code -- web/dist web/ui/src/api/schema.d.ts && test -z "$$(git ls-files --others --exclude-standard -- web/dist)" || \
	  (echo "web UI build is stale: run 'make ui' and commit the result" >&2; exit 1)

# Runs the control plane locally over plain HTTP with state in ./data.
run:
	go run ./cmd/netrove controller --insecure-http --listen 127.0.0.1:8080 --data-dir ./data --log-format text --log-level debug

image:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --build-arg BUILD_DATE=$(BUILD_DATE) -t $(IMAGE) .

clean:
	rm -rf bin data
