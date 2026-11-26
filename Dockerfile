# syntax=docker/dockerfile:1
# The binary is static Go, so the build stage runs on the build machine's own
# platform and cross-compiles: multi-arch builds don't need emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go test ./...
# Release builds pass the version from the Git tag (e.g. 1.2.3).
ARG VERSION=0.0.0-dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/tomkp/garmin-mcp/internal/tools.Version=${VERSION}" \
      -o /out/garmin-mcp ./cmd/garmin-mcp \
 && mkdir -p /out/data

# Distroless: no shell, no package manager, just CA certificates, tzdata and a
# non-root user (65532).
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="garmin-mcp" \
      org.opencontainers.image.description="MCP server for Garmin Connect, on Garmin's Personal API" \
      org.opencontainers.image.source="https://github.com/tomkp/garmin-mcp" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/garmin-mcp /garmin-mcp
# The bearer token is cached here. It can always be fetched again with the key, so the
# volume is a convenience, not a requirement.
COPY --from=build --chown=65532:65532 /out/data /data
# Inside the container the server must listen on all interfaces for a published port to
# reach it (the binary itself defaults to 127.0.0.1). MCP_AUTH_TOKEN is still required.
ENV MCP_TRANSPORT=http \
    MCP_HTTP_HOST=0.0.0.0 \
    MCP_HTTP_PORT=8080 \
    GARMIN_TOKEN_FILE=/data/token.json
USER nonroot:nonroot
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/garmin-mcp", "healthcheck"]
ENTRYPOINT ["/garmin-mcp"]
