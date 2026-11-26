# Changelog

All notable changes to this project are documented here. Tool names, arguments, prompts and configuration variables are the public API.

## Unreleased

### Fixed

- `garmin-mcp version` reports the real version for a binary installed with `go install`, rather than `0.0.0-dev`.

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
