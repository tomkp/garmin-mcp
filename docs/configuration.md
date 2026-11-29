# Configuration

garmin-mcp is configured entirely through environment variables. With Docker Compose, put them in `.env`; copy [`example.env`](../example.env) to get started. Any variable except `GARMIN_PERSONAL_API_KEY` can also be read from a file by adding `_FILE` to its name (`MCP_AUTH_TOKEN_FILE=/run/secrets/mcp_token`), which suits Docker secrets; the key has its own `GARMIN_PERSONAL_API_KEY_FILE`, described below.

The server checks the configuration at startup and exits with a clear message if something is wrong. It starts without a key, though: tools then explain how to create one.

## Garmin Personal API

| Variable | Default | Description |
|---|---|---|
| `GARMIN_PERSONAL_API_KEY` | | Your Personal API key, from [Garmin Connect → Settings → Personal API key](https://connect.garmin.com/app/settings/personalApiToken). |
| `GARMIN_PERSONAL_API_KEY_FILE` | `~/.config/garmin/connect-personal-api-key` | A file holding only the key. It is read each time a token is needed, so you can replace an expired key without restarting. The default is where Garmin's own `gc-personal` client keeps it; a missing default file just means "no key", while a missing file you named is an error. Set this or `GARMIN_PERSONAL_API_KEY`, not both. |
| `GARMIN_TOKEN_FILE` | `~/.config/garmin-mcp/token.json` (`/data/token.json` in the image) | Where the bearer token is cached, readable only by the server's user. `none` keeps it in memory only. If `XDG_CONFIG_HOME` is set, the default is under it. |
| `GARMIN_PERSONAL_API_BASE_URL` | `https://personal.connectapi.garmin.com` | The API root (the same variable Garmin's client reads). Must be `https://`; plain `http://` only for a loopback host such as a local mock. |
| `GARMIN_TIMEOUT_MS` | `30000` | Timeout for each request to Garmin. |
| `TZ` | the machine's time zone (UTC in the image) | Which day `today` is. Set it to your own zone, such as `Europe/London`, when the server runs somewhere else. |

### How the key and token work

1. You create a key in Garmin Connect and choose when it expires: 30, 90 or 180 days, or a year. Garmin shows it once and emails you about a week before it expires. Deleting the key there cuts off the server at once.
2. The key isn't sent with data requests. The server exchanges it for a bearer token (`POST /personalapitoken-service/personal-api/personal-api-key/token`), which lasts 24 hours or until the key expires, whichever is sooner. There are no refresh tokens: the server exchanges the key again.
3. The token is cached in `GARMIN_TOKEN_FILE`, tied to the key it came from, so restarting the server (which stdio clients do often) doesn't ask Garmin for a new one each time. It is replaced an hour before it expires, and straight away if Garmin rejects it.

`garmin-mcp setup` asks for a key, checks that Garmin accepts it and only then saves it to the key file (mode 600), so a mistyped key never replaces one that was there. It then offers to add the server to Claude Code for every project (`claude mcp add --scope user`), and changes nothing there without a yes. If a working key is already configured it leaves it alone.

`garmin-mcp status` exchanges the key, fetches your profile and reports what it found; the `garmin_get_auth_status` tool reports the same without calling Garmin. Neither reveals the key or the token.

## What the assistant may see

| Variable | Default | Description |
|---|---|---|
| `GARMIN_TOOLSETS` | `all` | Comma-separated toolsets to expose: `account`, `activities`, `health`, `sleep`, `body`, `womens_health`, `raw`. `all` means every toolset except `raw`; add it by name (`all,raw`). Fewer tools means less context for the model. |
| `GARMIN_FILES_DIR` | | A directory `garmin_download_activity` may save files to. Unset, that tool isn't offered. |
| `GARMIN_RAW_ALLOWED_PATHS` | | Limit the raw API tool to these path prefixes, such as `/usersummary-service,/sleep-service`. |
| `GARMIN_MAX_RESULT_CHARS` | `80000` | The largest result a tool returns. A larger one is refused with advice on asking for less (fewer days, or `fields`), rather than being cut off by the client. `0` removes the limit. |
| `GARMIN_UPDATE_CHECK` | `true` | Ask github.com, at most once a day, whether a newer release exists, and say so in `garmin-mcp status` and the `garmin_get_auth_status` tool. The request carries no key or token and nothing about you or your data, and nothing is installed. The answer is kept in `update-check.json` beside the token file. Development builds and pre-releases never ask. |

## MCP transport

| Variable | Default | Description |
|---|---|---|
| `MCP_TRANSPORT` | `stdio` (`http` in the image) | `stdio` for clients that start the server themselves, or `http` for Streamable HTTP at `/mcp`. |
| `MCP_HTTP_HOST` | `127.0.0.1` (`0.0.0.0` in the image) | Address to listen on. |
| `MCP_HTTP_PORT` | `8080` | Port to listen on. |
| `MCP_AUTH_TOKEN` | **required for http** | Clients must send `Authorization: Bearer <token>`. At least 16 characters; generate one with `openssl rand -hex 32`. |
| `MCP_ALLOWED_HOSTS` | | Comma-separated `host` or `host:port` entries allowed in the `Host` header (and, for browsers, `Origin`), as DNS rebinding protection. |
| `MCP_ALLOW_UNAUTHENTICATED` | `false` | Serve http without a bearer token. Only behind something that authenticates every request, and only with `MCP_ALLOWED_HOSTS`. |

`/health` answers `{"status":"ok"}` without authentication, for health checks.

## Connecting MCP clients

**Claude Desktop:** open the `garmin-mcp.mcpb` bundle from the [latest release](https://github.com/tomkp/garmin-mcp/releases/latest). Its settings are the Personal API key (`GARMIN_PERSONAL_API_KEY`, kept in the system keychain), the toolsets (`GARMIN_TOOLSETS`) and a folder for downloaded activities (`GARMIN_FILES_DIR`); change them later under **Settings → Extensions**. Other variables keep their defaults.

`garmin-mcp setup` adds the server to Claude Code for you. To do it yourself:

**Claude Code (stdio)**, with the key in its default file:

```sh
claude mcp add garmin -- /path/to/garmin-mcp
```

or in the environment:

```sh
claude mcp add garmin -e GARMIN_PERSONAL_API_KEY=... -- /path/to/garmin-mcp
```

**Claude Code (http):**

```sh
claude mcp add --transport http garmin http://localhost:8080/mcp --header "Authorization: Bearer <MCP_AUTH_TOKEN>"
```

**Claude Desktop** (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "garmin": {
      "command": "/path/to/garmin-mcp",
      "env": {
        "GARMIN_PERSONAL_API_KEY": "..."
      }
    }
  }
}
```

**Docker in stdio mode**, for clients that start the server themselves:

```sh
docker run -i --rm -e MCP_TRANSPORT=stdio --env-file .env -v garmin-data:/data garmin-mcp
```

## Example configurations

A training assistant that sees activities and recovery data but not weight, food or women's health:

```sh
GARMIN_TOOLSETS=account,activities,health,sleep
```

The same, able to save FIT files for another tool to analyse:

```sh
GARMIN_TOOLSETS=account,activities,health,sleep
GARMIN_FILES_DIR=/Users/me/garmin-files
```

A shared home server, with the key as a Docker secret:

```sh
GARMIN_PERSONAL_API_KEY_FILE=/run/secrets/garmin_personal_api_key
MCP_AUTH_TOKEN_FILE=/run/secrets/mcp_auth_token
MCP_ALLOWED_HOSTS=garmin.home.example
TZ=Europe/London
```
