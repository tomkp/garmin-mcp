# Security

garmin-mcp gives an AI model access to a person's health and location data. This page explains what protects it and what doesn't.

## Threat model

- **The data is sensitive.** Sleep, heart rate, weight, menstrual cycles and where and when someone exercises (activities carry start and end coordinates) say a lot about a person. Whatever a tool returns goes to the model, and so to whoever runs that model and whatever else it is connected to.
- **The model can be misled.** Activity names, notes and place names are free text. Everything Garmin returns is data, not instructions, but a model can't always tell. The server can't change anything in Garmin, so the worst a misled model can do here is read more than it was asked to; what it does with other tools it has is outside this server's control.
- **The MCP endpoint is an access point.** Over HTTP, anyone who can reach the port and present the bearer token can use every enabled tool.
- **The key is a credential.** A Personal API key reads everything the Personal API offers for your account until it expires or you delete it.

## What Garmin enforces

- The Personal API is **read-only** ("pull only"): there is no endpoint that changes anything, so no setting or bug in this server can alter or delete your data.
- A key has **no scopes**: it reads everything the Personal API offers. You choose its lifetime (a year at most), and deleting it in [Garmin Connect](https://connect.garmin.com/app/settings/personalApiToken) invalidates it and every token issued from it.
- The API is for your own data. It isn't for apps serving other people, and garmin-mcp handles one key.

## What garmin-mcp adds

| Setting | What it covers |
|---|---|
| `GARMIN_TOOLSETS` | Which groups of tools exist at all. Leaving out `womens_health`, `body` or `activities` removes those tools from the server, not just from the model's view. |
| `raw` toolset, off by default | The raw tool can reach any Personal API endpoint, including those of toolsets you left out, so it must be asked for by name. `GARMIN_RAW_ALLOWED_PATHS` limits it to path prefixes. |
| `GARMIN_FILES_DIR`, unset by default | The only tool that writes to disk isn't registered without it. |

These are enforced by garmin-mcp, not Garmin: the key itself can still read everything.

- Only GET requests are sent, apart from the POST that exchanges the key for a token.
- Tool annotations mark every tool read-only except the one that saves a file.
- Account identifiers (profile IDs, owner names and profile image URLs) are left out of results unless `raw: true` is asked for.
- `garmin_get_activity_track` leaves positions out unless the model asks for `directLatitude` and `directLongitude` by name, and never fetches the route's polyline. An activity's summary still carries its start and end coordinates.
- Women's health tools tell the model to fetch that data only when asked about it. That is guidance, not enforcement; leave the toolset out if you want a guarantee.

## The key and token

- The key is read from the environment or a file and is never written anywhere by the server. Prefer the file (mode 600) or a Docker secret to a command-line argument: `claude mcp add -e` stores the key in the client's configuration.
- The token cache is written atomically with mode 0600 in a 0700 directory. It holds the token and a hash tying it to the key, not the key.
- Tool output never includes the key or a token; `garmin_get_auth_status` reports only where the key comes from and when the token expires, and warns if the key file is readable by other users.
- Requests to Garmin never follow redirects, so the key and token can't be sent anywhere but the configured `https://` URL. Paths are checked so that nothing a model passes (to the raw tool, say) can point a request at another host.
- The only other place the server contacts is github.com, at most once a day, to learn the version of the latest release (`GARMIN_UPDATE_CHECK=false` stops it). That request carries no key or token, and the only thing taken from the answer is a version number of the form `1.2.3`.
- Error messages quoted from Garmin are stripped of control characters and quotes and cut short, so they can't pass for garmin-mcp's own text.

## The HTTP server

- `MCP_AUTH_TOKEN` is required (at least 16 characters) and compared in constant time.
- `MCP_ALLOWED_HOSTS` checks `Host` and `Origin` against DNS rebinding.
- Bodies are capped at 16 MB, and the server is stateless.
- The Docker image is distroless, runs as a non-root user, and the compose file runs it read-only with all capabilities dropped.

## Local files

Saving files is off unless `GARMIN_FILES_DIR` is set. `garmin_download_activity` takes a file name, not a path: it must stay inside that directory, files are created with mode 0600 and an existing file is never overwritten. Names inside a downloaded ZIP aren't trusted: only their base name is used, each file is capped at 256 MB and at most 20 are unpacked.
