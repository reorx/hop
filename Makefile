GO ?= mise exec -- go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo unknown)
BUILD = CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X github.com/reorx/hop/internal/version.Version=$(VERSION)"

.PHONY: test build dist dist-amd64 dist-arm64
test:
	$(GO) vet ./...
	$(GO) test ./...
build:
	$(BUILD) -o dist/hop ./cmd/hop
# make -j2 dist builds both at once.
dist: dist-amd64 dist-arm64
dist-amd64 dist-arm64: dist-%:
	GOOS=linux GOARCH=$* $(BUILD) -o dist/hop-linux-$* ./cmd/hop
