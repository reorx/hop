GO ?= mise exec -- go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo unknown)
BUILD = CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X github.com/reorx/hop/internal/version.Version=$(VERSION)"

# The documentation is built with exactly these versions, here and on GitHub. The
# date also holds back the packages that Zensical needs. To upgrade, change both, see
# kb/docs/docs-site.md.
ZENSICAL ?= uvx --exclude-newer 2026-12-23T00:00:00Z --from zensical==0.1.7 zensical

.PHONY: test build dist dist-amd64 dist-arm64 docs docs-site docs-serve docs-shots
test:
	$(GO) vet ./...
	$(GO) test ./...
build:
	$(BUILD) -o dist/hop ./cmd/hop
# make -j2 dist builds both at once.
dist: dist-amd64 dist-arm64
dist-amd64 dist-arm64: dist-%:
	GOOS=linux GOARCH=$* $(BUILD) -o dist/hop-linux-$* ./cmd/hop

# docs checks the documentation and builds the site into dist/docs/.
docs:
	$(GO) test ./internal/docs
	$(GO) test ./internal/cli -run CommandsPage
	$(MAKE) docs-site
# docs-site only builds. It fails if a link, an anchor or a picture leads nowhere.
docs-site:
	@$(ZENSICAL) build --clean --strict || { echo; \
	  echo "The site was not built. Every Warning above names a file in docs/, the line and the column."; \
	  echo "  page does not exist:   write the path of the .md file as seen from this page, such as ../login/setup.md"; \
	  echo "  anchor does not exist: what follows # is the heading in lower case, with - for spaces and without punctuation"; \
	  echo "  image does not exist:  make docs-shots takes the screenshots, their names are in scripts/docs-shots.sh"; \
	  exit 1; } >&2
# docs-serve shows the site at http://localhost:8000/hop/ and follows every change.
docs-serve:
	$(ZENSICAL) serve
# make docs-shots SHOTS="log edit" takes only these screenshots.
docs-shots:
	scripts/docs-shots.sh $(SHOTS)
