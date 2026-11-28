VERSION ?= 0.0.0-dev
LDFLAGS := -s -w -X github.com/tomkp/garmin-mcp/internal/tools.Version=$(VERSION)
export CGO_ENABLED := 0

.PHONY: build dist bundle icon site shots test lint vuln docs docs-check image clean live-check live-check-ranges

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/garmin-mcp ./cmd/garmin-mcp

# Release archives for every platform, with checksums, in dist/. The release workflow runs
# this with VERSION set from the tag.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

dist:
	rm -rf dist && mkdir -p dist
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; name=garmin-mcp_$(VERSION)_$${os}_$${arch}; ext=; \
		[ $$os = windows ] && ext=.exe; \
		echo $$name; mkdir -p dist/$$name; \
		GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/$$name/garmin-mcp$$ext ./cmd/garmin-mcp; \
		cp LICENSE README.md CHANGELOG.md dist/$$name/; \
		if [ $$os = windows ]; then (cd dist && zip -qr $$name.zip $$name); \
		else tar -C dist -czf dist/$$name.tar.gz $$name; fi; \
		rm -r dist/$$name; \
	done
	cd dist && shasum -a 256 garmin-mcp_* > checksums.txt

# The MCP Bundle that Claude Desktop installs with a double-click: one file for macOS
# (a universal binary, ad-hoc signed) and Windows, written to dist/garmin-mcp.mcpb. The
# name carries no version so that releases/latest/download/garmin-mcp.mcpb always works.
# It needs lipo and codesign, so it is built on a Mac. Windows on Arm runs the amd64
# binary under emulation.
bundle:
	rm -rf dist/bundle && mkdir -p dist/bundle/server
	@set -e; for arch in amd64 arm64; do \
		GOOS=darwin GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/bundle/garmin-mcp-$$arch ./cmd/garmin-mcp; \
	done
	lipo -create -output dist/bundle/server/garmin-mcp dist/bundle/garmin-mcp-amd64 dist/bundle/garmin-mcp-arm64
	rm dist/bundle/garmin-mcp-amd64 dist/bundle/garmin-mcp-arm64
	codesign --sign - --force dist/bundle/server/garmin-mcp
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/bundle/server/garmin-mcp.exe ./cmd/garmin-mcp
	go run ./cmd/gen-tool-docs -manifest $(VERSION) > dist/bundle/manifest.json
	cp LICENSE packaging/icon.png dist/bundle/
	rm -f dist/garmin-mcp.mcpb
	cd dist/bundle && zip -qr -X -9 ../garmin-mcp.mcpb .
	rm -r dist/bundle

# Renders the bundle's icon from its SVG source (needs rsvg-convert, from librsvg).
icon:
	rsvg-convert -w 512 -h 512 packaging/icon.svg -o packaging/icon.png

# Renders the README's pictures of the website's examples into site/shots/ (needs Chrome
# and Python's Pillow). The examples themselves are in site/index.html; their figures are
# made up.
shots:
	python3 packaging/screenshots/render.py

# Serves the website in site/ at http://127.0.0.1:8791 for a look before it is published.
site:
	cp packaging/icon.svg packaging/icon.png site/
	cd site && python3 -m http.server 8791 --bind 127.0.0.1

test:
	go test ./...

lint:
	gofmt -l . | (! grep .) || (echo "Run gofmt -w ." && exit 1)
	go vet ./...

# Known vulnerabilities in the Go version and dependencies that this code actually reaches.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

docs:
	go run ./cmd/gen-tool-docs

docs-check:
	go run ./cmd/gen-tool-docs -check

image:
	docker build --build-arg VERSION=$(VERSION) -t garmin-mcp:$(VERSION) .

# Call every endpoint with your own Personal API key and print the shape of each response
# (field names and types, never values). live-check-ranges also finds each endpoint's date limit.
live-check:
	go run ./cmd/live-check

live-check-ranges:
	go run ./cmd/live-check -ranges

clean:
	rm -rf bin dist
