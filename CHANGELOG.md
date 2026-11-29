# Changelog

All notable changes to this project are documented here. Tool names, arguments, prompts and configuration variables are the public API.

## 0.3.4 - 2026-11-29

### Added

- The server says when a newer release exists. `garmin-mcp status` and the `garmin_get_auth_status` tool now give the server's `version` and, when there is a newer one, `update_available` with how to update the way it was installed (the bundle to download for Claude Desktop, `brew upgrade` for Homebrew). It finds out by asking github.com for the latest release at most once a day, without the key or anything about you; `GARMIN_UPDATE_CHECK=false` switches that off. Nothing updates itself.

## 0.3.3 - 2026-11-28

### Changed

- The server suggests a chart for questions about trends, in assistants that can draw one.

## 0.3.2 - 2026-11-28

### Added

- The Claude Desktop bundle has an icon.
- Releases are listed in the MCP Registry as `io.github.tomkp/garmin-mcp`.

## 0.3.1 - 2026-11-28

### Added

- An MCP Bundle for Claude Desktop: download `garmin-mcp.mcpb` from the release and open it to install the server and enter your key, without a terminal. One file covers macOS (Apple silicon and Intel) and Windows.

## 0.3.0 - 2026-11-28

### Added

- `garmin-mcp setup`: sets everything up from a fresh install. It asks for a Personal API key, checks it with Garmin before saving it to the key file, and offers to add the server to Claude Code.
- Homebrew: `brew install tomkp/tap/garmin-mcp`, on macOS and Linux.

## 0.2.0 - 2026-11-27

### Added

- `garmin_get_activity_track`: how an activity unfolded, as evenly spaced samples of distance, time, pace, heart rate, elevation, power, cadence and whatever else the sport and sensors recorded. `points` sets how many rows and `metrics` which columns; positions are left out unless asked for by name. The `analyse_activity` prompt uses it for pacing.

### Changed

- A `fields` path that matches nothing is now reported in the result's `hint`, with the fields available at the point where it stopped matching (`heartRate has: maxValue, minValue, restingValue`). Before, a hint appeared only when none of the requested fields existed.
- Single timestamps that Garmin gives as milliseconds since 1970 (`sleepStartTimestampLocal`, `sleepEndTimestampGMT`, `timestampGMT` and the like) are now written as clock times such as `2026-03-10T22:51:48.0`, like Garmin's other timestamps. Time series and `raw: true` keep the numbers.
- `garmin_get_weight` adds a note when a range has no weigh-ins, saying that `previousDateWeight` is from before it.
- Empty results from `garmin_get_activity_workouts`, `garmin_get_hydration`, `garmin_get_weight_goals` and `garmin_get_wellness_activity_summaries` say what is missing, rather than suggesting the device doesn't record it.
- The prompts ask `garmin_get_daily_summaries` for the few values they need (`bodyBattery.maxValue`, not all of `bodyBattery`), which makes their results much smaller.

### Fixed

- `garmin-mcp version` reports the real version for a binary installed with `go install`, rather than `0.0.0-dev`.
- The `days` argument of `garmin_get_weight`, `garmin_get_weight_goals` and `garmin_get_vo2_max` said the default was 7 days; it is 30, as it always was.

## 0.1.0 - 2026-11-26

### Added

- First version: an MCP server for Garmin Connect on Garmin's official Personal API, with 29 read-only tools in 7 toolsets (account, activities, health, sleep, body, womens_health, raw) and 5 prompts.
- Personal API key from `GARMIN_PERSONAL_API_KEY`, `GARMIN_PERSONAL_API_KEY_FILE` or the file Garmin's own client uses (`~/.config/garmin/connect-personal-api-key`), exchanged for a 24-hour bearer token that is cached with mode 0600 and replaced before it expires or when Garmin rejects it.
- Date ranges longer than Garmin accepts in one request (28 or 31 days for some endpoints) are fetched in pieces and joined. Dates default to today or the last week, and accept `today` and `yesterday`.
- Results are Garmin's JSON with empty fields and account identifiers left out and long time series thinned; `fields` keeps chosen dot paths and `raw: true` returns everything. Results over `GARMIN_MAX_RESULT_CHARS` are refused with advice on asking for less.
- `garmin_download_activity` saves an activity's original FIT file into `GARMIN_FILES_DIR`, never overwriting.
- Retries on `429` and brief server errors, honouring `Retry-After`.
- stdio and Streamable HTTP transports with bearer auth, a Host/Origin allow-list and a health endpoint; Docker image and compose file.
- `garmin-mcp status` checks the key, and `make live-check` reports the shape of every endpoint's response for your account.
