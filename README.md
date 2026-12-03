# jellyfin-dislike-cleaner

A lightweight, low-resource Go background daemon that monitors Jellyfin user ratings/likes for disliked (`Likes = false`) media items, safely removes the associated media files and sidecars strictly within allowlisted media roots, and triggers a Jellyfin library refresh.

## Features

- **Zero external Go dependencies:** Built entirely on the Go standard library (`~7 MB` static binary / `scratch` container, `< 15 MB` RAM).
- **Explicit dislike verification:** Queries Jellyfin `/Items` with `Fields=Path` and inspects `UserData.Likes == false` directly in Go (plus optional `MAX_RATING_THRESHOLD` and `SKIP_FAVORITES` safety guard).
  - *Note on Jellyfin API behavior:* In Jellyfin 12.x, `Filters=Dislikes` can return items whose `Likes` value is `null` (unrated). This service **never** trusts `Filters=Dislikes` alone and always verifies `UserData.Likes == false` explicitly.
- **Strict path mapping & allowlisting:**
  - Maps Jellyfin container paths to local/container paths using longest-prefix matching (`PATH_MAPPINGS`).
  - Validates every deletion target against `ALLOWED_ROOTS` with lexical, depth, and symlink-resolution checks (`filepath.EvalSymlinks`), refusing `/` or allowed roots themselves.
- **Safe deletion semantics (`Movie`, `Episode`, `Series`):**
  - **Movies in dedicated folders** (only 1 primary video file inside): removes the movie folder (video, subtitles, `Subs/`, `.nfo`, artwork).
  - **Loose movies directly in a media root** (or shared multi-video folders): deletes only the movie video file and matched sidecar files (`<stem>.*`, `.<file>.*`, `-poster`, `.trickplay`, etc.) without touching other movies or the root directory.
  - **Episodes:** deletes only the episode video file and matched sidecars. Optionally prunes empty `Season` subdirectories (`DELETE_EMPTY_SEASON_DIRS=true`), while preventing accidental deletion of an entire TV series folder (`DELETE_EMPTY_SERIES_DIRS=false` by default).
  - **Series:** disabled by default (`ALLOW_SERIES_DELETE=false`); when enabled, only deletes depth-1 show folders directly under an allowed TV root when the `Series` item itself is disliked.
- **Grace period & dry-run protection:** Queues newly disliked items for `GRACE_PERIOD` (default `60s`) before deletion and persists pending state atomically to JSON so accidental clicks can be undone. `DRY_RUN=true` is the safe default.
- **Loopback-only HTTP API:** Optional `/healthz`, `/status`, and `/webhook` (`/trigger`) endpoints bound strictly to `127.0.0.1` by default (with optional `WEBHOOK_SECRET`).
- **Library refresh & optional notification:** Calls `POST /Library/Refresh` after real deletions (once per poll batch) and supports an optional JSON webhook (`NOTIFY_URL`).

## Visual Dislike Button for Jellyfin Web

Jellyfin Web's default `emby-ratingbutton` only toggles Favorites (`IsFavorite`) in the browser UI. This repository includes a lightweight client-side Dislike toggle (`thumb_down`) that sits directly beside Jellyfin's Favorite button on item detail pages, card hover overlays, and the video player OSD:

- Reads the active browser session from `window.connectionManager` / `localStorage.jellyfin_credentials` (no hardcoded API keys or tokens).
- Calls `POST /UserItems/{itemId}/Rating?userId={userId}&likes=false` to mark an item as disliked, or `DELETE /UserItems/{itemId}/Rating?userId={userId}` to clear the rating.
- Highlights active dislikes in red (`#ff4d4f`) and displays a brief toast confirmation so accidental clicks can be undone within `GRACE_PERIOD`.

Two installation options are provided:

1. **Browser Userscript (no container changes):**
   Install [`userscripts/jellyfin-dislike-button.user.js`](userscripts/jellyfin-dislike-button.user.js) in Tampermonkey or Violentmonkey and narrow its `@match` rule to your Jellyfin origin.
2. **Jellyfin Web Injection (all browsers/devices on your LAN):**
   ```bash
   ./scripts/install-jellyfin-web.sh
   ```
   The script backs up the original `/jellyfin/jellyfin-web/index.html` to `$HOME/backups/jellyfin-dislike-ui-<timestamp>/index.html.orig`, copies `web/dislike-button.js`, and appends a deferred `<script>` tag. Re-run it after updating the Jellyfin container image.

## Project Layout

```text
.
├── cmd/jellyfin-dislike-cleaner/   # CLI & service entrypoint
├── internal/
│   ├── app/                        # Polling & grace-period reconciliation loop
│   ├── cleaner/                    # Safe deletion planning & sidecar matching
│   ├── config/                     # .env / JSON config & validation
│   ├── jellyfin/                   # Minimal Jellyfin REST client
│   ├── safety/                     # Path mapping, allowlist & symlink checks
│   ├── server/                     # Local /healthz, /status & /webhook server
│   └── state/                      # Atomic JSON pending-queue state store
├── deploy/systemd/                 # Sample systemd service unit
├── compose.yaml                    # Docker Compose / Dockge stack definition
├── scripts/install-jellyfin-web.sh   # Idempotent Jellyfin Web UI injector (with backup)
├── userscripts/                      # Tampermonkey/Violentmonkey userscript
├── web/                              # Client-side Jellyfin Web dislike button JS
├── Dockerfile                      # Multi-stage static Go -> scratch image
└── .env.example                    # Documented configuration template
```

## Quick Start (Docker / Dockge)

1. Copy `.env.example` to `.env` and fill in your Jellyfin URL, API key, target username(s), and local media paths:
   ```bash
   cp .env.example .env
   chmod 600 .env
   ```
2. Keep `DRY_RUN=true` on your first run, build, and start:
   ```bash
   docker compose build
   docker compose up -d
   docker compose logs -f
   ```
3. Verify `/healthz` locally:
   ```bash
   curl -s http://127.0.0.1:8098/healthz
   ```
4. Once satisfied with dry-run logs, set `DRY_RUN=false` in `.env` and recreate the container:
   ```bash
   docker compose up -d
   ```

## Quick Start (Native Binary / systemd)

1. Build and run unit tests:
   ```bash
   go test ./...
   make build
   ```
2. Run a one-shot dry-run test from CLI:
   ```bash
   ./bin/jellyfin-dislike-cleaner -env-file .env -once -dry-run
   ```
3. To run as a systemd service, adapt [`deploy/systemd/jellyfin-dislike-cleaner.service`](deploy/systemd/jellyfin-dislike-cleaner.service).

## Configuration Reference

All settings can be configured via environment variables, `.env`, or a JSON file (`-config path/to/config.json`). Environment variables take precedence over `.env` and JSON values.

| Variable | Default | Description |
|---|---|---|
| `JELLYFIN_URL` | *(required)* | Jellyfin base URL (e.g. `http://127.0.0.1:8096`) |
| `JELLYFIN_API_KEY` | *(required)* | Jellyfin API key (`X-Emby-Token`) |
| `JELLYFIN_USERS` | *(required)* | Comma-separated Jellyfin usernames or user UUIDs |
| `ITEM_TYPES` | `Movie,Episode,Series` | Comma-separated item types to monitor |
| `PATH_MAPPINGS` | *(required)* | Comma-separated `jellyfin_prefix=local_prefix` pairs |
| `ALLOWED_ROOTS` | *(required)* | Comma-separated absolute paths eligible for deletions |
| `DRY_RUN` | `true` | Log planned deletions without modifying files |
| `GRACE_PERIOD` | `60s` | Wait duration after first observing a dislike before deletion |
| `POLL_INTERVAL` | `60s` | Polling interval |
| `REQUEST_TIMEOUT` | `15s` | HTTP timeout for Jellyfin API calls |
| `MATCH_LIKES_FALSE` | `true` | Match items where `UserData.Likes == false` |
| `MAX_RATING_THRESHOLD` | `0` | Optional numeric `UserData.Rating` threshold (`> 0` to enable) |
| `SKIP_FAVORITES` | `true` | Never delete items marked `IsFavorite = true` |
| `ALLOW_SERIES_DELETE` | `false` | Allow deleting an entire show folder when a `Series` item is disliked |
| `DELETE_EMPTY_SEASON_DIRS` | `true` | Remove empty `Season` folders left behind after episode deletion |
| `DELETE_EMPTY_SERIES_DIRS` | `false` | Remove empty top-level show folders after deleting their last episode |
| `REFRESH_LIBRARY` | `true` | Trigger `POST /Library/Refresh` after real deletions |
| `STATE_FILE` | `./data/state.json` | Path for atomic pending-queue persistence |
| `HTTP_ADDR` | `127.0.0.1:8098` | Local HTTP bind address (`""` disables HTTP server) |
| `ALLOW_NON_LOOPBACK_HTTP` | `false` | Must be `true` to bind non-loopback inside a container with host-port `127.0.0.1` |
| `WEBHOOK_SECRET` | `""` | Optional secret required via `X-Webhook-Secret` or `Authorization: Bearer` |
| `NOTIFY_URL` | `""` | Optional webhook URL receiving `{title, body}` JSON on deletions |
| `LOG_FORMAT` | `text` | `text` or `json` |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |

## HTTP Endpoints

- `GET /healthz` — Compact JSON health summary (`status`, `dry_run`, `uptime_sec`, `last_poll_at`, `pending_count`, `total_deleted`)
- `GET /status` — Detailed pending grace-period items and recent action history
- `POST /webhook` / `POST /trigger` — Wakes the poller immediately for an out-of-band check
