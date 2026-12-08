# CasaDash plugins: design

Status: **phases 1, 2 and 3 done.** The plugin format will change while CasaDash is 0.x. Manifests carry an `api` version so CasaDash can tell what a plugin was written for.

## Why plugins

- **Anyone can add an integration without changing CasaDash.** No pull request, no fork: write a plugin, share a link.
- **CasaDash stays small.** The core is the homepage itself: apps, groups, wallpaper, clock, search, login. Everything else is a plugin you can turn off or remove.
- **We use the same system.** Our own integrations (Pulse, RSS, ...) are plugins too, so the plugin API is exercised by real use, not just documented.

## Concepts

| Term | Meaning |
|---|---|
| **Plugin** | A package: `manifest.json`, `README.md`, optional icon, optional code. Describes *what* it can show and *what settings* it needs. |
| **Widget** | One configured use of a plugin, with its own settings and title. A plugin can have many widgets, e.g. three RSS feeds. |
| **Built-in plugin** | Ships inside the CasaDash binary (host stats, Docker, Pulse for now). Can be switched off, not removed. |
| **Bundled plugin** | Ships with CasaDash as a ready-to-install package (RSS, GitHub releases, Jellyfin, Radarr, ...). Install, use, remove like any other. |
| **Catalog** | A list of installable plugins. Phase 1: the bundled ones. Later: a `catalog.json` in the `casadash-plugins` repo. |

## Kinds of plugins

1. **No-code (declarative):** the manifest says what to fetch, how often, and how to show it. Covers most integrations: feeds, status APIs, counters. *Phase 1.*
2. **Code (WebAssembly):** a `.wasm` module for plugins that need logic, run in a sandbox by [wazero](https://wazero.io) (pure Go, so CasaDash stays one binary). Any language that compiles to WASM. *Phase 3.*
3. **Custom UI:** a plugin's own HTML, run in a sandboxed iframe that cannot read the CasaDash session. *Phase 4.*

## Manifest (api 1)

```json
{
  "api": 1,
  "id": "rss",
  "name": "RSS feed",
  "version": "1.0.0",
  "description": "Latest items from an RSS or Atom feed.",
  "author": "CasaDash",
  "license": "AGPL-3.0-or-later",
  "homepage": "https://github.com/robogrikis/casadash",
  "icon": "mdi-rss",
  "settings": [
    { "key": "url",   "label": "Feed URL", "type": "url", "required": true },
    { "key": "count", "label": "Items", "type": "number", "default": 8, "min": 1, "max": 50 }
  ],
  "fetch": { "url": "{{url}}", "format": "feed", "every": "15m" },
  "widget": {
    "type": "list",
    "title": "{{feed.title}}",
    "items": "items",
    "limit": "{{count}}",
    "item": { "title": "{{title}}", "link": "{{link}}", "meta": "{{published | ago}}" }
  }
}
```

### Fields

- `id`: lowercase letters, digits and `-`, unique. `version`: semver. `api`: manifest format version (1).
- `settings[]`: generates the settings form. `type` is one of `text`, `url`, `number`, `bool`, `select` (with `options`) or `secret`. Optional: `required`, `default`, `help`, `placeholder`, `pattern` (regex the value must match), `min`/`max` (numbers).
- `fetch`: `url` (template), optional `headers` (templates, e.g. `{"X-Api-Key": "{{apiKey}}"}`), `format` (`json` or `feed`), and `every` (cache time, at least `30s`; default `5m`).
- `widget`: `type` is `list` or `stats`.
  - `list`: `items` (path to an array in the response; `""` means the whole response is the array), `limit` (a number or a template over the settings, max 50), and `item.title` / `item.link` / `item.meta` templates, evaluated per item. Relative links are resolved against the fetched URL.
  - `stats`: `stats: [{ "label": "Blocked today", "value": "{{ads_blocked_today | number}}" }]`, evaluated against the whole response.
  - `title`: optional default title. The user can override it per widget.
- `permissions.hosts`: extra hosts the plugin may contact (e.g. `["api.github.com"]`). See security.

### Templates

`{{path}}` or `{{path | filter}}`. A path is dot-separated, with numbers for array indexes (`data.0.name`). In `fetch`, paths refer to the widget's settings; in `widget`, they refer to the response (or the current item), and `settings.<key>` reads a non-secret setting. Filters: `ago`, `date`, `number`, `percent`, `bytes`, `lower`, `upper`, and `trimslash` (drops trailing `/`, so `{{url | trimslash}}/api` works whether the user typed the address with a slash or not).

A header whose placeholders are all empty is not sent, so an optional token can stay blank.

## Code plugins (phase 3)

When an API needs more than one request (a login first, like Pi-hole v6), or the answer needs real logic (like Pulse), a plugin can bring code: a WebAssembly module that CasaDash runs in a sandbox with [wazero](https://wazero.io). Any language that compiles to WASM works; the [casadash-plugins](https://github.com/robogrikis/casadash-plugins) repository has a Go SDK, a template and real plugins (Pulse, Pi-hole).

The manifest has `code` instead of `fetch`, and no widget templates, because the code decides what to show:

```json
{
  "api": 1,
  "id": "pihole",
  "name": "Pi-hole",
  "version": "1.0.0",
  "settings": [
    { "key": "url", "label": "Pi-hole address", "type": "url", "required": true },
    { "key": "password", "label": "App password", "type": "secret" }
  ],
  "code": { "wasm": "pihole.wasm", "sha256": "<hex SHA-256 of pihole.wasm>", "every": "1m" }
}
```

- `code.wasm` is a file name next to `manifest.json`; CasaDash downloads it when the plugin is installed from a URL and refuses it unless its SHA-256 matches `code.sha256`. It is stored in the data folder as `plugins/<sha256>.wasm` and removed when no installed plugin uses it.
- `code.every`: cache time, as `fetch.every`.
- `widget` may be left out; if given, its `type` must be `auto`.
- The output may combine **stats**, **meters** (labelled bars with a percent) and a **list**, all optional.

### ABI (version 1)

The module talks to CasaDash through a few functions. The Go SDK wraps all of this; you only need it for other languages.

| Direction | Function | Meaning |
|---|---|---|
| module exports | `memory` | linear memory |
| | `casadash_alloc(size i32) -> i32` | returns a buffer of `size` bytes CasaDash may write into |
| | `casadash_run(ptr i32, len i32) -> i64` | input JSON at `ptr`; returns `ptr << 32 \| len` of the output JSON |
| | `_initialize()` | optional; called once before `casadash_run` (reactor modules, e.g. Go's `-buildmode=c-shared`) |
| CasaDash provides (module `casadash`) | `fetch(ptr i32, len i32) -> i32` | request JSON in; returns the length of the response JSON, or -1 |
| | `fetch_read(ptr i32)` | copies that response into the module's memory |
| | `log(ptr i32, len i32)` | writes a line to the server log |

WASI (`wasi_snapshot_preview1`) is available for clocks, random numbers and stdout/stderr (which go to the server log). There is no file system, no environment and no arguments.

- Input: `{"settings": {...}, "now": "2026-12-08T12:00:00Z"}`. Settings include secrets: the plugin needs them to log in.
- Output: `{"title", "link", "stats": [{"label", "value"}], "meters": [{"label", "value", "percent"}], "items": [{"title", "link", "meta"}], "error"}`.
- Fetch request: `{"method", "url", "headers", "body", "insecure"}`. Methods: GET, HEAD, POST, PUT, PATCH, DELETE. `insecure` skips TLS certificate checks; plugins set it only from a setting the user ticked.
- Fetch response: `{"status", "headers", "body", "error"}`. HTTP error statuses are not errors; refused hosts and network failures are.

Each run uses a fresh instance of the module, so nothing is kept between runs.

### `feed` format

CasaDash parses RSS 2.0, RSS 1.0 (RDF) and Atom itself and gives the plugin:
`{ "feed": { "title", "link" }, "items": [ { "title", "link", "published", "summary" } ] }`.

## Security model

Plugins come from strangers. The rules:

1. **Plugins never run in the browser in phase 1-3.** All fetching happens on the server; the browser only receives the rendered result (titles, links, numbers).
2. **Secrets stay on the server.** `secret` settings are masked in the admin API (like the Pulse token), never sent to visitors, and left out of backups. A plugin can only place a secret into its fetch request.
3. **Plugins only reach allowed hosts.** The rendered fetch URL must point to a host from the plugin's `permissions.hosts` or to the host the user typed into one of its `url` settings. Anything else is refused, so a plugin can't send your API key somewhere else.
4. **Output is data, not markup.** Text is shown as text. Links must be `http(s)`. Responses are limited in size (2 MB) and time (10 s).
5. **Only the admin installs and configures plugins.** Visitors see widgets only if *Show stats to visitors* is on, as with the other widgets.
6. **Code plugins** get no file system, no environment and no network of their own: only the host's `fetch`, under the same host rules (also after redirects), at most 16 requests per run, 16 MB per response. A run may use 256 MB of memory and 30 seconds; then it is stopped. Every secret setting value is replaced by `••••` in what the plugin returns or logs, so a plugin can't show your password on the dashboard. The downloaded module must match the checksum in its manifest.

## Packaging and distribution

```
casadash-plugins/            separate repository
  sdk/                       Go SDK (sdk.Handle, sdk.Fetch, sdk.GetJSON, test helpers)
  plugins/
    pulse/     manifest.json  README.md  main.go  parse.go
    pihole/    manifest.json  README.md  main.go
  templates/
    go-wasm/                 starting point to copy
  tools/dist/                builds dist/<id>/{manifest.json, README.md, <id>.wasm} and dist/catalog.json
```

The no-code plugins are bundled inside CasaDash (`plugins/` in this repository). Code plugins live in casadash-plugins; its CI builds them and publishes `dist/` to the `dist` branch, so a plugin's install URL is `https://raw.githubusercontent.com/robogrikis/casadash-plugins/dist/<id>/manifest.json`. Each plugin's `README.md` is shown in CasaDash before you install it, and from its *?* button afterwards. A plugin can also be installed from the URL of its `manifest.json` (the README is fetched from the same folder).

## Phases

1. **Foundation** (done): plugin manager in Settings, no-code plugins (`json` and `feed`), `list` and `stats` widgets in the sidebar, install from the bundled catalog or a URL, built-ins with on/off switches. Bundled examples: **RSS** (simplest) and **GitHub releases** (JSON, optional token).
2. **Layout** (done): app tiles and widgets are resized on the grid in whole cells, up to 4×4 (drag the corner in edit mode, or focus the corner and use the arrow keys). A widget lives in the sidebar until you add it to a group; removing it from the group puts it back. New tiles are 1×1 and widgets start in the sidebar, so the simple homepage stays the default. Bundled plugins for common homelab apps: Jellyfin, Radarr, Sonarr, Overseerr/Jellyseerr, Immich, SABnzbd.
3. **Code plugins** (done): wazero runtime with the sandbox above, install from a URL with checksum, stats + meters + list output, Go SDK and template in `casadash-plugins`. **Pulse** is available there as a code plugin with its own README, plus **Pi-hole v6** (login, read, logout). The built-in Pulse widget stays until the plugin can do everything it does (its tabs need custom UI, phase 4); then it moves out. Still to come: browsing the casadash-plugins catalog from inside CasaDash.
4. **Later:** custom UI in sandboxed iframes; plugin *actions* (e.g. "pause Pi-hole for 5 min") with a permission prompt; homepage `customapi` import; hooks for the AI/MCP ideas in the roadmap.

## Not planned

- **Go's native `plugin` package:** it requires the exact same Go version and build flags and breaks on every update.
- **Plugin JavaScript in the main page:** one bad plugin could take over the admin session. Custom UI is iframe-only.
- **Running other dashboards' widgets directly** (homepage, Homarr, Dashy): they are built into those apps, not plugins. Their API knowledge is reusable (by reading docs, not copying code), and homepage's `customapi` format can be imported later.
