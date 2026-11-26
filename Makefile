VERSION ?= 0.0.0-dev
LDFLAGS := -s -w -X github.com/tomkp/garmin-mcp/internal/tools.Version=$(VERSION)
export CGO_ENABLED := 0

.PHONY: build dist test lint vuln docs docs-check image clean live-check live-check-ranges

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
