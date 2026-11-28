# garmin-mcp

**Talk to your training.**

An open-source [Model Context Protocol](https://modelcontextprotocol.io) server for **[Garmin Connect](https://connect.garmin.com)**. It lets Claude and other AI assistants read your own activities, sleep, HRV, heart rate, stress, Body Battery, VO2 max, weight and more, from one small binary or Docker container.

It is built on Garmin's official **[Personal API](https://developer.garmin.com/gc-developer-program/personal/personal-api)**: you create a key in Garmin Connect and the server uses that. It never sees your Garmin password, and the API is read-only, so nothing here can change anything in your account.

> **"Am I recovered enough for intervals today?"**
> *Probably not today. You slept 6h 05m against the 7h 50m Garmin says you needed, your overnight HRV was 41 ms, below your 48–62 ms baseline for the second night running, and your resting heart rate is 4 bpm above its two-week average. You've also done three hard sessions in five days. I'd keep today easy and move the intervals to Thursday. Want me to look at how last week's load compares with the month before?*

Ask about your data in plain English. The assistant picks from **30 tools** to look things up. For example:

- 🌅 *"Give me my morning briefing."*
- 🏃 *"How did yesterday's run compare with my other long runs this month?"*
- 😴 *"How have I been sleeping over the last two weeks, and what do the bad nights have in common?"*
- 📈 *"Is my resting heart rate trending up? Show me the last 90 days."*
- 🚴 *"Summarise my training by week since January: time, distance and time in zone 4 and above."*
- ⚖️ *"What's happened to my weight and VO2 max this year?"*

## Highlights

- **🔑 Official API, no password.** Uses Garmin's Personal API with a key you create and can delete at any time, not the unofficial login that Garmin has been blocking. A key saved for Garmin's own `gc-personal` client is picked up automatically.
- **🛡️ Read-only by construction.** The Personal API has no way to change anything, and the server only ever sends GETs. Requests never follow redirects, so the key and token can't be sent anywhere but Garmin.
- **📅 Dates that just work.** Tools default to today or the last week and accept `today` and `yesterday`, and every result says which dates it covers. Ranges longer than Garmin accepts in one request (28 days for steps and stress, for example) are fetched in pieces and joined.
- **🪶 Sized for a model.** Garmin's JSON comes back with its own field names but without the empty fields and account identifiers, and with long time series thinned to evenly spaced points. `fields` keeps only the dot paths you name, `raw: true` returns everything, and a result too big for the client is refused with advice on asking for less.
- **🔄 Stays connected.** The key is exchanged for a 24-hour token that is cached, replaced before it expires and fetched again if Garmin rejects it. Replace an expired key file and the server picks it up without a restart.
- **⏱️ Inside an activity.** Pace, heart rate, elevation, power and cadence sampled from start to finish, for questions about pacing, splits and drift. The original FIT file can be saved too, for tools that want every reading.
- **🎛️ Tunable.** Expose only the toolsets you need; women's health tools can be left out with one setting.
- **🧪 Tested.** The test suite runs against a mock Personal API, and `make live-check` verifies every endpoint against your own account without printing a single value.
- **🖱️ One click in Claude Desktop.** Open the `.mcpb` bundle, paste your key, done.
- **🍺 Two commands to install.** `brew install tomkp/tap/garmin-mcp`, then `garmin-mcp setup` asks for your key, checks it and connects Claude Code.
- **🐳 Docker or a single binary.** Streamable HTTP for a long-running service (with a required bearer token), or stdio for desktop clients.

## Quick start

You need a Garmin Connect account and an MCP client such as [Claude Code](https://claude.com/claude-code).

**1. Install it.** With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install tomkp/tap/garmin-mcp
```

**2. Set it up.**

```sh
garmin-mcp setup
```

`setup` sends you to [Garmin Connect](https://connect.garmin.com/app/settings/personalApiToken) to create a Personal API key (choose **Create Key**, accept the terms and pick how long it should last), checks the key you paste in with Garmin, saves it where only you can read it, and offers to add the server to Claude Code. For other clients it prints the line to add to their settings.

Now ask *"How did I sleep last night?"*.

### Claude Desktop, without a terminal

Download **[garmin-mcp.mcpb](https://github.com/tomkp/garmin-mcp/releases/latest/download/garmin-mcp.mcpb)** and open it (or drag it into **Settings → Extensions** in Claude Desktop). Choose **Install**, paste your Personal API key when Claude asks for it (it is kept in your system's keychain), and switch the extension on if it is still shown as disabled. Then start a new chat. Create the key in Garmin Connect under [Settings → Personal API key](https://connect.garmin.com/app/settings/personalApiToken). The one file works on macOS (Apple silicon and Intel) and Windows.

### Without Homebrew

Download the archive for your platform from the [latest release](https://github.com/tomkp/garmin-mcp/releases/latest) and unpack it, or install it with Go 1.26+:

```sh
go install github.com/tomkp/garmin-mcp/cmd/garmin-mcp@latest
```

Then run `./garmin-mcp setup` (or `garmin-mcp setup` after `go install`). On macOS a downloaded binary is quarantined because it isn't signed: clear that first with `xattr -d com.apple.quarantine ./garmin-mcp`. To build from a clone instead, run `make build`, which writes `bin/garmin-mcp`.

### By hand

Everything `setup` does can be done yourself. Save the key where Garmin's own client keeps it, check it, and add the server:

```sh
mkdir -p ~/.config/garmin
pbpaste > ~/.config/garmin/connect-personal-api-key     # or paste it in with an editor
chmod 600 ~/.config/garmin/connect-personal-api-key
garmin-mcp status                                       # fetches a token and your profile
claude mcp add garmin -- /path/to/garmin-mcp
```

If you'd rather not keep the key in a file, pass it in the environment instead: `claude mcp add garmin -e GARMIN_PERSONAL_API_KEY=... -- /path/to/garmin-mcp`.

### With Docker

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

## What it can do

| Toolset | What's covered |
|---|---|
| `account` | Whether the key is working, profile settings (units, time zone), heart rate zones, and a one-call overview of a day: daily summary, last night's sleep, overnight HRV and the week's activities |
| `activities` | Recorded activities: list and filter by date and type, one activity's summary, how it unfolded from start to finish (pace, heart rate, elevation, power), the workout it followed, activity types, and the original FIT file |
| `health` | Daily summaries, steps, stress, hydration, Body Battery, heart rate through the day, HRV (one night or a trend), blood oxygen, VO2 max, fitness age and wellness activities |
| `sleep` | One night in detail (stages, score, sleep need), or a summary of each night in a range |
| `body` | Weight and body composition, weight goals, and the food log |
| `womens_health` | Menstrual cycle summary and day view. On by default; leave it out with `GARMIN_TOOLSETS` |
| `raw` | An escape hatch that GETs any Personal API endpoint. Off unless listed by name in `GARMIN_TOOLSETS` |

See the **[tool reference](docs/tools.md)** for every tool and argument. Ready-made prompts (`daily_briefing`, `weekly_training_review`, `sleep_review`, `recovery_check`, `analyse_activity`) chain the tools together for common questions.

## Settings

```sh
GARMIN_TOOLSETS=account,activities,health,sleep   # optional: expose fewer tools
GARMIN_FILES_DIR=~/garmin-files                   # optional: where garmin_download_activity may save files
TZ=Europe/London                                  # which day "today" is (matters in Docker, which defaults to UTC)
```

## Documentation

| | |
|---|---|
| ⚙️ [Configuration](docs/configuration.md) | Every environment variable, the key and token, Docker, MCP clients |
| 🧰 [Tool reference](docs/tools.md) | Every tool and prompt, generated from the code |
| 🛡️ [Security](docs/security.md) | What protects your data and what doesn't |
| 🛠️ [Development](docs/development.md) | Architecture, adding a tool, testing against the live API |
| 🚨 [Reporting a vulnerability](SECURITY.md) | How to report a security problem privately |
| 🤝 [Contributing](CONTRIBUTING.md) | Reporting bugs and making changes without sharing real data |

## Known gaps

- The Personal API doesn't offer everything the Garmin Connect app shows. The endpoints Garmin's own client documents don't include Training Status, Training Readiness, race predictions, personal records, lap splits, gear, courses, training plans or golf. When Garmin adds endpoints, the `raw` toolset can reach them before this server has a tool for them.
- Nothing can be written: no uploading activities, logging weight or editing anything.
- Garmin doesn't publish rate limits for the Personal API. The server retries when it is told to slow down, but it doesn't pace itself.
- Personal API keys expire (after a year at most) and can't be renewed by the server: create a new one when Garmin's reminder email arrives.
- One key, one person. The Personal API is for your own data; it is not for apps serving other people.

## Acknowledgements

The architecture and much of the plumbing (configuration, HTTP transport, tool framework, docs generator) come from [freeagent-mcp](https://github.com/tomkp/freeagent-mcp), which in turn adapted them from [crunch-mcp](https://github.com/mattoddie/crunch-mcp) by Matt Oddie, under the MIT licence. The endpoints follow Garmin's own [Python client](https://github.com/garmin/connect-personal-api-python) for the Personal API.

## License

[MIT](LICENSE)

*garmin-mcp is an independent community project. It is not affiliated with, endorsed by or sponsored by Garmin Ltd. or its subsidiaries. "Garmin", "Garmin Connect" and "Body Battery" are trademarks of Garmin Ltd. or its subsidiaries.*
