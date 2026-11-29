# Development

Run these in the repository root.

```sh
make build        # bin/garmin-mcp
make test         # go test ./...
make lint         # gofmt and go vet
make vuln         # govulncheck: known vulnerabilities the code reaches
make docs         # regenerate docs/tools.md after changing tools
make docs-check   # CI's check that docs/tools.md matches the code
```

## Layout

| Path | What's there |
|---|---|
| `cmd/garmin-mcp/` | The binary: `serve`, `status`, `healthcheck`, `version` |
| `cmd/gen-tool-docs/` | Generates `docs/tools.md` from the registered tools |
| `cmd/live-check/` | Calls every endpoint with your own key and prints the shape of each response |
| `internal/config/` | Environment variables to a `Config` |
| `internal/garmin/` | The API client: key and token (`auth.go`), requests, retries and downloads (`client.go`) |
| `internal/garmin/garmintest/` | A mock Personal API for tests |
| `internal/tools/` | The MCP tools, one file per area, plus dates and ranges (`dates.go`), output shaping (`shape.go`) and prompts (`prompts.go`) |
| `internal/update/` | The daily check for a newer release, reported by the connection status tool and `status` |
| `internal/httpserver/` | Streamable HTTP with bearer auth and a Host/Origin allow-list |

## How a tool call flows

1. The MCP SDK validates the arguments against the schema inferred from the tool's input struct (`jsonschema` tags become descriptions; `omitempty` makes an argument optional).
2. The handler resolves dates: `DayArgs` to one day (default today), `RangeArgs` to an inclusive range (default the last 7 days). "Today" is the server's local date, so `TZ` matters.
3. The client gets a bearer token (cached, or exchanged from the key), sends a GET, retries once on 401 with a new token and a couple of times on 429 or a brief server error.
4. A range longer than the endpoint accepts is fetched in pieces by `fetchRange`, oldest first, and the lists are joined.
5. `ShapeArgs.shape` tidies the result (drops empty fields and account identifiers), thins long time series for one-day tools, applies `fields`, and wraps it with the dates it covers. `raw: true` skips the tidying and thinning.
6. The result is written as compact JSON. One over `GARMIN_MAX_RESULT_CHARS` is refused with the field names to choose from.

## Adding a tool

Most tools are one of two shapes, with helpers for each:

```go
addDay(c, Def{
	Toolset: "health", Name: "garmin_get_respiration", Title: "Get a day's respiration",
	Description: "…what it returns, in which units, and when to use another tool instead…",
}, true, func(ctx context.Context, date string) (any, error) {
	return c.Client.GetAny(ctx, "/wellness-service/wellness/daily/respiration/"+date, nil)
})

addRange(c, Def{
	Toolset: "health", Name: "garmin_get_steps", Title: "Get daily steps",
	Description: "…",
}, month28, func(ctx context.Context, start, end string) (any, error) {
	return c.Client.GetAny(ctx, fmt.Sprintf("/usersummary-service/stats/steps/daily/%s/%s", start, end), nil)
})
```

- `addDay`'s boolean says whether the response holds time series worth thinning.
- `addRange` takes the endpoint's `limits`: how many days Garmin accepts in one request (`chunk`) and how many one call may cover (`total`). **Measure it** with `make live-check-ranges`; Garmin doesn't document these and they differ (28 days for steps, 31 for Body Battery, a year for HRV).
- A tool with extra arguments uses `add` directly with `c.ranged` or `ShapeArgs.shape`; see `garmin_get_body_battery`.
- Return Garmin's JSON with its own field names. If the response wraps its list in an object (`{"data": [...]}`), unwrap it so pieces join and `count` is right.
- Mention other tools with `c.ifTool` when they may not be registered, so descriptions never point the model at a tool it can't call (`TestDescriptionsMentionOnlyRealTools` checks this). A prompt lists the tools it `needs` and is left out when one is missing.
- Add the endpoint to `cmd/live-check`, add a test against the mock in `internal/tools/tools_test.go`, run `make docs`, and add a line to the root `CHANGELOG.md`.

Garmin's reference for the Personal API is its [Swagger page](https://developer.garmin.com/gc-developer-program/personal/swagger-docs/); its [Python client](https://github.com/garmin/connect-personal-api-python) lists the endpoints it wraps.

## Testing against the live API

The unit tests use a mock. To check the server against the real thing, use your own key (there is no sandbox):

1. Create a key and save it to `~/.config/garmin/connect-personal-api-key`, or export `GARMIN_PERSONAL_API_KEY`.
2. `./bin/garmin-mcp status` confirms the key works.
3. `make live-check` calls every endpoint and prints the HTTP status and the shape of each response: field names, types and list lengths, never the values, so the output is safe to paste into an issue. `go run ./cmd/live-check -only sleep -depth 5` looks closer at one.
4. `make live-check-ranges` also asks each range endpoint for longer and longer ranges, to find where it starts refusing.

What comes back depends on your devices and what you track: an endpoint that is empty for you (hydration, weight, cycle tracking) can't be checked this way.
