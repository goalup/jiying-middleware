.PHONY: build test race vet fmt-check frontend frontend-check hygiene clean version

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell git show -s --format=%cI HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BUILD_TIME)

build:
	mkdir -p dist
	go build -ldflags "$(LDFLAGS)" -o dist/jymw .

frontend:
	python3 scripts/build_frontend.py

frontend-check:
	python3 scripts/build_frontend.py --check

hygiene:
	python3 scripts/check_hygiene.py

test:
	go test ./... -count=1

race:
	go test -race ./... -count=1

vet:
	go vet ./...

fmt-check:
	test -z "$$(gofmt -l .)"

clean:
	rm -rf dist

version:
	@printf 'jymw %s commit %s built %s\n' '$(VERSION)' '$(COMMIT)' '$(BUILD_TIME)'
