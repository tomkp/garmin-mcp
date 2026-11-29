# Installing

The [README](../README.md) covers the two quickest routes: the bundle for Claude Desktop, and Homebrew with `garmin-mcp setup` for Claude Code. This page has the rest.

Every route needs a Personal API key: sign in to Garmin Connect, open [Settings → Personal API key](https://connect.garmin.com/app/settings/personalApiToken), choose **Create Key**, accept the terms and pick how long it should last (30, 90 or 180 days, or a year). Garmin shows the key once.

## Claude Desktop

Download [garmin-mcp.mcpb](https://github.com/tomkp/garmin-mcp/releases/latest/download/garmin-mcp.mcpb) and open it, or drag it into **Settings → Extensions**. Choose **Install**, paste your key when Claude asks for it (it is kept in your system's keychain), and switch the extension on if it is still shown as disabled. Then start a new chat. The one file works on macOS (Apple silicon and Intel) and Windows.

If Claude says it can't see your Garmin data, or suggests a different connector, the extension is switched off. Open **Settings → Extensions**, switch Garmin Connect on and start a new chat.

## Homebrew

```sh
brew install tomkp/tap/garmin-mcp
garmin-mcp setup
```

`setup` checks the key you paste in with Garmin, saves it where only you can read it, and offers to add the server to Claude Code. For other clients it prints the line to add to their settings.

## Without Homebrew

Download the archive for your platform from the [latest release](https://github.com/tomkp/garmin-mcp/releases/latest) and unpack it, or install it with Go 1.26+:

```sh
go install github.com/tomkp/garmin-mcp/cmd/garmin-mcp@latest
```

Then run `./garmin-mcp setup` (or `garmin-mcp setup` after `go install`). On macOS a downloaded binary is quarantined because it isn't signed: clear that first with `xattr -d com.apple.quarantine ./garmin-mcp`. To build from a clone instead, run `make build`, which writes `bin/garmin-mcp`.

## By hand

Everything `setup` does can be done yourself. Save the key where Garmin's own client keeps it, check it, and add the server:

```sh
mkdir -p ~/.config/garmin
pbpaste > ~/.config/garmin/connect-personal-api-key     # or paste it in with an editor
chmod 600 ~/.config/garmin/connect-personal-api-key
garmin-mcp status                                       # fetches a token and your profile
claude mcp add garmin -- /path/to/garmin-mcp
```

If you'd rather not keep the key in a file, pass it in the environment instead: `claude mcp add garmin -e GARMIN_PERSONAL_API_KEY=... -- /path/to/garmin-mcp`.

## With Docker

Each release publishes an image for amd64 and arm64 at `ghcr.io/tomkp/garmin-mcp`. It serves Streamable HTTP on port 8080 and needs a bearer token of your choosing:

```sh
docker run -d --name garmin-mcp -p 127.0.0.1:8080:8080 \
  -e GARMIN_PERSONAL_API_KEY=... -e MCP_AUTH_TOKEN=$(openssl rand -hex 32) -e TZ=Europe/London \
  -v garmin-data:/data ghcr.io/tomkp/garmin-mcp:latest
```

Or with Compose, from a clone, which keeps the settings in a file and locks the container down further:

```sh
cp example.env .env
# Edit .env: GARMIN_PERSONAL_API_KEY, TZ, and a random MCP_AUTH_TOKEN (openssl rand -hex 32)
docker compose run --rm garmin-mcp status
docker compose up -d
```

Then connect:

```sh
claude mcp add --transport http garmin http://<docker-host>:8080/mcp \
  --header "Authorization: Bearer <MCP_AUTH_TOKEN>"
```

## Updating

Nothing updates itself. The server checks once a day whether a newer release exists, and `garmin-mcp status` and the connection status the assistant can ask for then say so. ([Configuration](configuration.md) has the setting that turns the check off.)

| Installed with | To update |
|---|---|
| Claude Desktop | Download [garmin-mcp.mcpb](https://github.com/tomkp/garmin-mcp/releases/latest/download/garmin-mcp.mcpb) again, open it and install it as you did the first time. |
| Homebrew | `brew upgrade garmin-mcp` |
| A downloaded binary | Download the new archive from the [latest release](https://github.com/tomkp/garmin-mcp/releases/latest) and replace the old binary. |
| `go install` | Run the same `go install ...@latest` command again. |
| Docker | `docker pull ghcr.io/tomkp/garmin-mcp:latest` and start the container again, or, from a clone, `git pull` and `docker compose up -d --build`. |

The [changelog](../CHANGELOG.md) says what changed, with anything that needs action marked **Breaking:**.

## Toolsets

| Toolset | What's covered |
|---|---|
| `account` | Whether the key is working, profile settings (units, time zone), heart rate zones, and a one-call overview of a day: daily summary, last night's sleep, overnight HRV and the week's activities |
| `activities` | Recorded activities: list and filter by date and type, one activity's summary, how it unfolded from start to finish (pace, heart rate, elevation, power), the workout it followed, activity types, and the original FIT file |
| `health` | Daily summaries, steps, stress, hydration, Body Battery, heart rate through the day, HRV (one night or a trend), blood oxygen, VO2 max, fitness age and wellness activities |
| `sleep` | One night in detail (stages, score, sleep need), or a summary of each night in a range |
| `body` | Weight and body composition, weight goals, and the food log |
| `womens_health` | Menstrual cycle summary and day view. On by default; leave it out with `GARMIN_TOOLSETS` |
| `raw` | An escape hatch that GETs any Personal API endpoint. Off unless listed by name in `GARMIN_TOOLSETS` |

See the **[tool reference](tools.md)** for every tool and argument. Ready-made prompts (`daily_briefing`, `weekly_training_review`, `sleep_review`, `recovery_check`, `analyse_activity`) chain the tools together for common questions.

## Settings

The most useful ones; [Configuration](configuration.md) has them all.

```sh
GARMIN_TOOLSETS=account,activities,health,sleep   # optional: expose fewer tools
GARMIN_FILES_DIR=~/garmin-files                   # optional: where garmin_download_activity may save files
TZ=Europe/London                                  # which day "today" is (matters in Docker, which defaults to UTC)
```
