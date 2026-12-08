# CasaDash plugins: design

Status: **phase 1 done.** The plugin format will change while CasaDash is 0.x. Manifests carry an `api` version so CasaDash can tell what a plugin was written for.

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
| **Bundled plugin** | Ships with CasaDash as a ready-to-install package (RSS, GitHub releases). Install, use, remove like any other. |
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

`{{path}}` or `{{path | filter}}`. A path is dot-separated, with numbers for array indexes (`data.0.name`). In `fetch`, paths refer to the widget's settings; in `widget`, they refer to the response (or the current item), and `settings.<key>` reads a non-secret setting. Filters: `ago`, `date`, `number`, `percent`, `bytes`, `lower`, `upper`.

A header whose placeholders are all empty is not sent, so an optional token can stay blank.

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
6. **Code plugins (phase 3)** get no file system, no network of their own (only the host's fetch, under the same host rules), and memory/time limits.

## Packaging and distribution

```
casadash-plugins/            (separate repo, later)
  catalog.json               list CasaDash reads to show "available plugins"
  plugins/
    rss/       manifest.json  README.md          simple example
    pulse/     manifest.json  README.md  main.go advanced example (WASM)
  templates/
    no-code/   go-wasm/      starting points to copy
  docs/                      this spec
```

Phase 1 bundles the plugins inside the CasaDash repo (`plugins/`). Each plugin's `README.md` is shown in CasaDash before you install it, and from its *?* button afterwards. A plugin can also be installed from the URL of its `manifest.json` (the README is fetched from the same folder).

## Phases

1. **Foundation** (now): plugin manager in Settings, no-code plugins (`json` and `feed`), `list` and `stats` widgets in the sidebar, install from the bundled catalog or a URL, built-ins with on/off switches. Bundled examples: **RSS** (simplest) and **GitHub releases** (JSON, optional token).
2. **Layout:** a grid where widgets and app tiles can be placed and resized (1x1, 2x1, 2x2), in groups or the sidebar. The simple homepage stays the default.
3. **Code plugins:** wazero runtime, Go SDK and template. **Pulse moves out of the core** into `casadash-plugins` as the advanced example, with its own README. The catalog moves to that repo.
4. **Later:** custom UI in sandboxed iframes; plugin *actions* (e.g. "pause Pi-hole for 5 min") with a permission prompt; homepage `customapi` import; hooks for the AI/MCP ideas in the roadmap.

## Not planned

- **Go's native `plugin` package:** it requires the exact same Go version and build flags and breaks on every update.
- **Plugin JavaScript in the main page:** one bad plugin could take over the admin session. Custom UI is iframe-only.
- **Running other dashboards' widgets directly** (homepage, Homarr, Dashy): they are built into those apps, not plugins. Their API knowledge is reusable (by reading docs, not copying code), and homepage's `customapi` format can be imported later.
