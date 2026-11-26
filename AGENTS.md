# AGENTS.md

Notes for AI coding agents working on garmin-mcp, an MCP server for Garmin Connect built on Garmin's official [Personal API](https://developer.garmin.com/gc-developer-program/personal/personal-api). The server is written in Go ([docs/development.md](docs/development.md) explains the architecture).

## Commands

```sh
make lint         # gofmt and go vet
make vuln         # govulncheck: known vulnerabilities the code reaches
make test         # go test ./...
make docs         # regenerate docs/tools.md after changing tools
make docs-check   # CI's check that docs/tools.md matches the code
make live-check   # call every endpoint with your own key and print response shapes (no values)
```

## Rules

- The Personal API is read-only and so is the server: every request is a GET (plus the POST that exchanges the key for a token). Don't add anything that writes to Garmin, and don't add the unofficial Garmin Connect login (email and password): Garmin blocks it and it breaks without warning.
- Garmin publishes no response schemas outside its Swagger page. Find out what an endpoint returns, and how many days it accepts, with `make live-check` and `make live-check-ranges` rather than guessing, and keep the limits in `internal/tools/health.go` in step.
- Tools return Garmin's JSON with its own field names. Shape it generically (`tidy`, `thin`, `fields`); don't rename fields.
- This is personal health data. Never put real data, keys, tokens, names or activity IDs in code, tests, fixtures, docs or commit messages. `live-check` prints shapes, never values, for that reason.
- Don't add dependencies without asking.
- Add a line under **Unreleased** in CHANGELOG.md for anything users will notice. Tool names, arguments, prompts and configuration variables are the public API, so mark changes to them **Breaking:**.
