# Contributing

Thanks for wanting to help. Bug reports, endpoints that behave differently on your account, and pull requests are all welcome.

## Never share real data

This project handles personal health and location data. Don't put real values, keys, tokens, names or activity IDs in issues, pull requests, tests or commit messages. To show what Garmin returned, use `make live-check`: it prints field names and types, never values.

Security problems go through [private reporting](SECURITY.md), not public issues.

## Reporting a bug

Include the version (`garmin-mcp version`), how you run it (binary or Docker, stdio or http), the tool and arguments, and the error text. If an endpoint returns something unexpected, the shape from `go run ./cmd/live-check -only <name>` helps most: Garmin publishes no response schemas, and what comes back depends on your devices.

## Making a change

You need Go 1.26 or later. [docs/development.md](docs/development.md) explains the layout and how to add a tool.

```sh
make lint         # gofmt and go vet
make test         # go test ./...
make docs         # regenerate docs/tools.md after changing tools
```

Before opening a pull request:

- Add a test against the mock API for anything a tool does differently.
- Run `make docs` if you changed a tool, argument or prompt; CI fails when `docs/tools.md` is out of date.
- Add a line under **Unreleased** in `CHANGELOG.md` for anything users will notice. Tool names, arguments, prompts and configuration variables are the public API: mark changes to them **Breaking:**.

A few things won't be merged:

- Anything that writes to Garmin, or the unofficial email-and-password login. The server is read-only and uses only the official Personal API.
- Renamed fields. Tools return Garmin's JSON with its own names.
- New dependencies without discussing them in an issue first.

## Releasing (maintainers)

Rename **Unreleased** in `CHANGELOG.md` to the version and date, commit, then tag and push: `git tag v1.2.3 && git push origin v1.2.3`. The release workflow publishes the binaries and the image, and writes the Homebrew formula (from `packaging/homebrew-formula.sh`) to [tomkp/homebrew-tap](https://github.com/tomkp/homebrew-tap). It pushes there with a deploy key for the tap, held in this repository's `HOMEBREW_TAP_DEPLOY_KEY` secret.
