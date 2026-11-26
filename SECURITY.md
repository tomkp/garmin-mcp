# Security policy

garmin-mcp handles personal health and location data and a Garmin Personal API key, so reports are taken seriously. [docs/security.md](docs/security.md) describes the threat model and what the server does and doesn't protect.

## Reporting a vulnerability

Please report it privately, not in a public issue: open the repository's **Security** tab and choose **Report a vulnerability** ([direct link](https://github.com/tomkp/garmin-mcp/security/advisories/new)).

Say what you found, how to reproduce it and which version or commit you used. **Don't include real data**: no keys, tokens, activity IDs or health values. `make live-check` prints the shape of each response without its values and is safe to paste.

This is a project maintained in spare time. Expect a reply within a week, and a fix or a plan for one as soon as is practical after that.

## What counts

- The key or a token being logged, returned by a tool, or sent anywhere other than the configured Garmin host.
- Getting past the HTTP server's bearer token or its Host and Origin checks.
- A tool reading or writing files outside `GARMIN_FILES_DIR`.
- A request other than a GET reaching Garmin (apart from the key-for-token exchange), or a tool reaching an endpoint its toolset or `GARMIN_RAW_ALLOWED_PATHS` should exclude.

A model being misled by text in an activity name or note is a limit of the approach, described in the threat model, rather than a vulnerability here. Problems in Garmin's own API or services should go to Garmin.

## Supported versions

Fixes go into the latest release only.
