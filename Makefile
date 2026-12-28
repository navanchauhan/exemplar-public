.PHONY: build ui test check
VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)

build: ui
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/exemplar ./cmd/exemplar

ui: ui/node_modules/.package-lock.json
	cd ui && node build.mjs

ui/node_modules/.package-lock.json: ui/package.json ui/package-lock.json
	cd ui && npm ci --no-audit --no-fund
	touch $@

test:
	go vet ./... && go test ./...

check: test build
	python3 .spec/conformance/run.py

# Rebuild after changing only the app, not the figure libraries.
app:
	cd ui && npx tsc --noEmit && node build.mjs --app
	go build -trimpath -o bin/exemplar ./cmd/exemplar
.PHONY: app
