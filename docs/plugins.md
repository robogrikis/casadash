# CasaDash plugins: design

Status: **phases 1 to 7 done.** The plugin format will change while CasaDash is 0.x. Manifests carry an `api` version so CasaDash can tell what a plugin was written for.

## Why plugins

- **Anyone can add an integration without changing CasaDash.** No pull request, no fork: write a plugin, share a link.
- **CasaDash stays small.** The core is the homepage itself: apps, groups, wallpaper, clock, search, login. Everything else is a plugin you can turn off or remove.
- **We use the same system.** Our own integrations (Pulse, RSS, ...) are plugins too, so the plugin API is exercised by real use, not just documented.

## Concepts

| Term | Meaning |
|---|---|
| **Plugin** | A package: `manifest.json`, `README.md`, optional icon, optional code. Describes *what* it can show and *what settings* it needs. |
| **Widget** | One configured use of a plugin, with its own settings and title. A plugin can have many widgets, e.g. three RSS feeds. |
| **Built-in widget** | Part of CasaDash itself (host stats, Docker). Can be switched off, not removed. |
| **Repository** | A place that publishes plugins with a `catalog.json`. The official one is [casadash-plugins](https://github.com/robogrikis/casadash-plugins); you can add others in Settings → Plugins and connections → Repositories. |
| **Verified** | The plugin was checked by the CasaDash project: Native plugins and everything from casadash-plugins. Plugins from other repositories or links are *not verified*. |
| **Catalog** | The list of plugins a repository offers, shown in Settings → Plugins and connections → Get plugins. |

The ids `links`, `notes` and `embed`, and the setting types `links` and `note`, belong to CasaDash's own widgets (stored like plugin widgets, with what they show typed by the admin); plugins can't use them.

## Kinds of plugins

Every plugin is one of three kinds. Settings → Plugins and connections shows the kind on each plugin with a one-line explanation.

1. **Light:** no code. The manifest says what to fetch, how often, and how to show it, optionally with its own layout (`ui.html`) and buttons that send one declared request. Covers most integrations: feeds, status APIs, counters. The safest and lightest kind.
2. **Sandboxed:** a WebAssembly module for plugins that need logic (a login first, several requests), run in a sandbox by [wazero](https://wazero.io) (pure Go, so CasaDash stays one binary). Any language that compiles to WASM. Safe even from strangers, but each one uses some memory (the sandbox runtime, and up to 256 MB while it runs), which adds up with many plugins on a small LXC.
3. **Native:** a Go plugin compiled into CasaDash itself, so it runs at full speed without the sandbox. Only for plugins reviewed into casadash-plugins and built into a CasaDash release; nothing downloaded ever runs natively. Its updates come with CasaDash updates.

Light and Sandboxed plugins can come from anyone. Native plugins come only with CasaDash: to get one, have it reviewed into casadash-plugins, or build your own CasaDash with it.

### Which kind, and how much you have to trust it

| Kind | Who can make one | Speed and memory | What protects you |
|---|---|---|---|
| Light | anyone, a JSON file | fast, very little memory | it has no code: it can only fetch from allowed hosts, show the result, and send the requests it declares when you press a button |
| Sandboxed | anyone, downloaded | slower: Go in WebAssembly runs roughly 20 to 30 times slower than native, and data is copied in and out; uses more memory | the sandbox: no files, no network of its own, only allowed hosts, capped memory and time |
| Native | reviewed into casadash-plugins, then built into a CasaDash release | as fast as CasaDash itself | review only: it runs with CasaDash's own access, so it is only as safe as its review |

For example the Pulse plugin parses a few MB from a large homelab. In the sandbox that took about 14 seconds on a 1-core LXC; native it takes a few hundredths of a second.

Before you install a plugin from someone else, read [Checking a plugin before you trust it](plugin-review.md).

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
- `minCasaDash` (optional, CasaDash 0.20+): the oldest CasaDash release that can run this version of the plugin, e.g. `"0.20.0"`. Set it whenever the manifest uses something an older CasaDash doesn't know (a new field, setting type or template function): CasaDash refuses manifests with fields it doesn't know. See [Minimum CasaDash version](#minimum-casadash-version).
- `settings[]`: generates the settings form. `type` is one of `text`, `url`, `urls` (several http(s) addresses, one per line, at most 9; stored as text with one address per line), `number`, `bool`, `select` (with `options`) or `secret`. Optional: `required`, `default`, `help`, `placeholder`, `pattern` (regex the value must match), `min`/`max` (numbers).
- `fetch`: `url` (template), optional `headers` (templates, e.g. `{"X-Api-Key": "{{apiKey}}"}`), `format` (`json` or `feed`), and `every` (cache time, at least `30s`; default `5m`). Feeds only: `more` (template, usually `{{more}}` from a `urls` setting) names further feeds; CasaDash fetches them at the same time, merges their items with the main feed's, newest first, and sets each item's `source` to its feed's title. Feeds that fail are named in the widget's warning (admin only); the widget fails only if every feed does.
- `widget`: `type` is `list` or `stats`.
  - `list`: `items` (path to an array in the response; `""` means the whole response is the array), `limit` (a number or a template over the settings, max 50), and `item.title` / `item.link` / `item.meta` templates, evaluated per item. Relative links are resolved against the fetched URL. Optional per item: `item.image` (a picture address; see [Pictures](#pictures-in-list-widgets)), `item.text` (a short summary, up to 300 characters) and `item.source` (a short label shown before `meta`, e.g. the feed an item came from).
  - `list` drawing, each a value or a template over the settings: `layout` is `list` (default: title and meta), `cards` (picture on top, title, source and age; one column in the side column, two or three in a wider group, one on phones) or `compact` (small thumbnail beside the title); `lines` is how many lines of `item.text` to show (0 to 3, default 0); `newTab` is `false` to open links in the same tab (default: a new tab). Items without a picture show no placeholder, in any layout.
  - `stats`: `stats: [{ "label": "Blocked today", "value": "{{ads_blocked_today | number}}" }]`, evaluated against the whole response.
  - `title`: optional default title. The user can override it per widget.
- `permissions.hosts`: extra hosts the plugin may contact (e.g. `["api.github.com"]`). See security.
- `connection` (optional, CasaDash 0.20+; requires `minCasaDash` 0.20.0 or later): which settings describe the service the plugin talks to, so widgets can share them as a **connection** (see [Connections](#connections)). `kind` names the service (`"pihole"`; plugins with the same kind share connections); `keys` lists the settings that belong to it: at most one `url` setting (the address CasaDash calls), `secret`, `text`, `bool`, `select` and `number` settings. Without `keys`: the first `url` setting, every `secret` setting and a `bool` setting called `insecure`.
- `permissions.lan`: `true` lets a **native** plugin ask CasaDash to search the local network (see [LAN access](#lan-access-native-only)). A manifest from anywhere else that asks for it is refused, and the admin confirms it when installing.

### Connections

A connection keeps a service's address and secrets once (Settings → Plugins and connections → Connections): two Pi-hole widgets, one password. It has a name, a kind, an internal address (what CasaDash calls), an external address (what browsers open), write-only secrets, other options of the service, a *Test* button and optionally a linked app tile.

- Every plugin with a `secret` setting uses connections, with no manifest change: kind = the plugin's id (the *GitHub releases* plugin and CasaDash's own *Releases* widget share kind `github`), settings as for `connection` without `keys`. Plugins without a secret (a news feed) keep their address in each widget, unless they declare `connection`.
- A widget either uses a connection or keeps its own settings. With a connection it stores only the other settings; when it runs, CasaDash puts the connection's settings back under the plugin's own keys, so templates, code and native plugins see exactly the same settings as before. A connection's address counts as typed by the user (the plugin may contact it).
- Links the plugin renders that start with the internal address are rewritten to the external address (or the linked app's), so they open in the browser.
- *Test* runs the first plugin of the kind with its defaults and the connection's settings (for `github`: GitHub's rate-limit endpoint with the token).
- Upgrading to 0.20 turns existing widget settings into connections once; widgets with the same kind, address (ignoring a trailing `/`), secrets and options share one.

### Templates

`{{path}}` or `{{path | filter}}`. A path is dot-separated, with numbers for array indexes (`data.0.name`). In `fetch`, paths refer to the widget's settings; in `widget`, they refer to the response (or the current item), and `settings.<key>` reads a non-secret setting. Filters: `ago`, `date`, `number`, `percent`, `bytes`, `lower`, `upper`, and `trimslash` (drops trailing `/`, so `{{url | trimslash}}/api` works whether the user typed the address with a slash or not).

A header whose placeholders are all empty is not sent, so an optional token can stay blank.

## Sandboxed plugins (phase 3)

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

- Input: `{"settings": {...}, "now": "2026-12-08T12:00:00Z", "action": "pause", "state": {...}, "dismissed": ["port:6969"]}`. Settings include secrets: the plugin needs them to log in. `action` is set only when the admin runs one of the plugin's actions; otherwise it is absent. `state` is what the plugin returned as `state` last time for this widget (absent the first time). `dismissed` lists the keys of this widget's suggestions the admin dismissed (`in.IsDismissed(key)` in Go), so the plugin can leave them out of the widget too; CasaDash runs the widget again when it changes.
- Output: `{"title", "link", "stats": [{"label", "value"}], "meters": [{"label", "value", "percent"}], "items": [{"title", "link", "meta"}], "data", "suggestions": [{"key", "name", "url", "icon", "description"}], "state", "error"}`. `data` is any JSON (at most 1 MB) for the plugin's own UI; it is dropped when the manifest has no `ui`.
- `suggestions` (at most 32) are links the plugin proposes as app tiles, e.g. the web pages it found. Only the logged-in admin sees them, in the *Detected apps* panel together with Docker's (the widget shows a *N found apps to add* link that opens it, and the header gets its button, also without Docker). **+** opens the app editor with the link filled in (rename it there), **×** dismisses it. `key` must stay the same across runs (e.g. `port:6969`) so a dismissed suggestion stays hidden; *Show N dismissed again* in the panel, or the widget's settings, bring dismissed ones back. A widget switched off the dashboard still offers its apps there, and its actions (e.g. *Scan*) can be pressed in its settings, next to *Test*: a plugin can be used only to find apps. Links must be http(s); suggestions already on the dashboard (same URL or name) are left out.
- `found` (code plugins) maps the plugin's own `text` or `url` setting keys to values it found, e.g. `{"ip": "192.168.1.x"}` for a device it discovered. The widget editor shows them after *Test* or an action, with *Copy* and *Use it* (fills the field; the admin still saves). Never sent to visitors; other keys and secret settings are ignored.
- `state` is any JSON, at most 64 KB, that CasaDash saves with the widget and gives back on the next run, refresh or action (`in.GetState(&v)` in Go). Returning no `state` keeps the old one. It is never sent to browsers. It is in backups, so don't put secrets in it.
- Fetch request: `{"method", "url", "headers", "body", "insecure"}`. Methods: GET, HEAD, POST, PUT, PATCH, DELETE. `insecure` skips TLS certificate checks; plugins set it only from a setting the user ticked.
- Fetch response: `{"status", "headers", "body", "error"}`. HTTP error statuses are not errors; refused hosts and network failures are.

Each run uses a fresh instance of the module, so nothing is kept between runs except `state`.

When a run fails, CasaDash shows the error and tries again after 30 seconds, then waits twice as long after each further failure, up to 5 minutes. A plugin that ran out of time waits 5 minutes straight away. Keep runs light: decode only the fields you need (Go's `encoding/json` into a small struct is much faster than into `map[string]any` inside WebAssembly).

## Custom UI and actions (phase 4)

Any plugin can add two optional manifest fields:

```json
{
  "ui": "ui.html",
  "actions": [
    { "id": "pause", "label": "Pause 5 min", "confirm": "Pause ad blocking for 5 minutes?" },
    { "id": "resume", "label": "Resume" }
  ]
}
```

**`ui`** is an HTML file next to `manifest.json` (at most 512 KB). CasaDash downloads it with the plugin and shows it in place of the standard widget, inside an `<iframe sandbox="allow-scripts">`. The page is served with this policy:

```
Content-Security-Policy: default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline';
  img-src data:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none';
  frame-ancestors 'self'; sandbox allow-scripts
```

So the UI runs in an opaque origin: no cookies, no storage, no network, no access to the CasaDash page. Everything must be inline. It gets its data by message and can ask for exactly three things back:

| Direction | Message | Meaning |
|---|---|---|
| CasaDash → UI | `{type: "casadash:update", result, data, theme, actions}` | after load and every refresh (30 s). `data` is the plugin's `data` output (Light plugins: the fetched response, at most 1 MB), scrubbed of secrets; `theme` has the dashboard colours |
| UI → CasaDash | `{type: "casadash:ready"}` | ask for the latest update |
| | `{type: "casadash:height", height}` | resize the frame (40 to 1500 px) |
| | `{type: "casadash:open", url}` | open an `http(s)` link in a new tab |
| | `{type: "casadash:action", action}` | run a declared action (logged-in admin only, after a confirm dialog) |

The casadash-plugins repository has a small helper, `sdk/ui/casadash.js`, that does the messaging, applies the theme as CSS variables and reports the height; its build inlines it into `ui.html`. Keep the page background transparent and don't set `color-scheme` in `ui.html`: the frame expects the default (light), and a mismatch makes browsers paint the frame white. Take colours from the theme variables instead.

**`actions`** (up to 8) appear as buttons under a widget without its own UI, or are triggered from the UI. Only a logged-in admin can run them, always after a confirm dialog (with the `confirm` text, if given), and at most 10 times a minute per widget. Sandboxed and Native plugins are called with `input.action` set; CasaDash never caches that result and refreshes the widget afterwards. Visitors never see the buttons.

A Light plugin's action declares the one request it sends:

```json
"actions": [{
  "id": "pause", "label": "Pause 5 min", "confirm": "Pause for 5 minutes?",
  "request": {
    "method": "POST",
    "url": "{{url | trimslash}}/api/pause",
    "headers": { "X-Api-Key": "{{key}}" },
    "body": "{\"minutes\": 5, \"note\": \"{{note | json}}\"}"
  }
}]
```

`method` is GET, POST, PUT, PATCH or DELETE. `url`, `headers` and `body` (at most 4 KB; `Content-Type` defaults to `application/json`) are filled from the widget's settings only, never from fetched data. The URL must be a host the plugin may contact, like its fetch, and redirects to other hosts are refused. Use the `json` filter for a value inside a JSON string and `query` for a value in a URL query. CasaDash only reports whether the request worked; the answer is not shown.

## Native plugins (phase 5)

A plugin written with the casadash-plugins Go SDK can be built two ways from the same source: as WebAssembly (sandboxed, for CasaDash 0.7 and older) and compiled into CasaDash. Native plugins are listed in `internal/builtin/builtin.go`:

```go
var natives = []native{
	{pulse.Files, sdk.Native(pulse.Run)},
	{pihole.Files, sdk.Native(pihole.Run)},
	{ps5.Files, sdk.Native(ps5.Run)},
	{karakeep.Files, sdk.Native(karakeep.Run)},
}
```

- The plugin is a normal Go package (`plugins/<id>` in casadash-plugins) that exports `Run(sdk.Input) (sdk.Output, error)` and embeds its `manifest.json`, `README.md` (and `ui.html`, if it has one) as `Files`. Its WebAssembly entry point is a small `plugins/<id>/wasm/main.go`.
- It must use `in.Fetch`, `in.GetJSON`, `in.LAN` and `in.Log`, not the package functions: native runs can overlap, and these go through CasaDash for that one run.
- CasaDash gives it the same input and checks its output exactly like a sandboxed plugin's: fetches only reach allowed hosts (same limits, at most 16 per run), secrets are scrubbed from output and logs, links must be http(s), output and UI data are size-capped, and a run stops waiting after 30 seconds.
- What the sandbox adds and native plugins don't have: a hard memory cap, and the guarantee that the code can't touch files or the network directly. That is why only reviewed code becomes native.
- A native plugin is listed under casadash-plugins in Settings → Plugins and installed and removed like any other, but without a download (it works offline). It does nothing until installed. It can't be replaced by a download with the same id. If the same plugin was installed earlier from the repository as WebAssembly, CasaDash switches it to the native one on start and keeps its widgets.
- Its version is the one compiled into your CasaDash, so its updates come with CasaDash updates.
- To make a plugin native: review its code (see [plugin-review.md](plugin-review.md)), make it an importable package as above, add it to `internal/builtin`, and bump casadash-plugins in `go.mod`.

The old built-in Pulse widget (CasaDash 0.5 and older) is moved to a widget of the native Pulse plugin on the first start: same address, token and self-signed setting, same place on the grid.

### LAN access (native only)

Some homelab devices have no address to type in, or serve their web pages on ports nobody knows in advance: a jailbroken PS5 is the first example. A native plugin whose manifest has `"permissions": {"lan": true}` can ask CasaDash to search the local network for it with `in.LAN(sdk.LANRequest{...})`. The plugin never gets a socket: CasaDash does the work, under these rules:

| Operation | Request | What CasaDash does |
|---|---|---|
| `ddp` | `{"op": "ddp", "host": ""}` | Sony's device discovery: sends `SRCH * HTTP/1.1` with `device-discovery-protocol-version:00030010` to UDP port 9302 (PS5), as a broadcast or, with `host`, to that address only; collects answers for 1.5 s. Returns `devices: [{ip, status, fields}]`: `status` 200 is on, 620 is rest mode; `fields` has `host-name`, `host-type`, `system-version`, `running-app-name`, `running-app-titleid`, … |
| `scan` | `{"op": "scan", "host", "from", "to"}` or `"ports": [...]` | TCP connect (then close, nothing sent) to at most 9000 ports of one address, 200 at a time, 300 ms each, at most 18 s. Returns `open: [...]`, and `partial: true` if it hit the time cap. |
| `sniff` | `{"op": "sniff", "host", "ports": [...]}` | `GET /` on at most 32 ports of one address, in parallel, 2 s each, http then https (certificate not checked, redirects not followed, 64 KB read). Returns `pages: [{port, url, status, title, server}]` for the ports that answered HTTP; the body itself is not returned. |

- Only native plugins: `permissions.lan` in a downloaded manifest is refused, and in WebAssembly `in.LAN` always fails. No new host function, so the ABI stays at version 1.
- Only after the admin allowed it: installing such a plugin asks first (*searches your local network*) and the answer is stored with the install (`grants: ["lan"]`). Without it every call is refused.
- Only private addresses (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7); never loopback, link-local, multicast or public addresses.
- `scan` and `sniff` only reach an address the admin typed into one of the widget's text or url settings, or one that answered a `ddp` search for that widget since CasaDash started. `ddp` to a single address needs it typed in too.
- At most 8 LAN operations and 9000 port checks per run, and everything ends inside the run's 30 s limit. Actions (where a plugin would do a full scan) stay limited to 10 a minute per widget.

The Go SDK has the types (`sdk.LANRequest`, `sdk.LANResponse`, `sdk.Device`, `sdk.Page`) and `sdk.LANFunc` to fake the network in tests. `plugins/ps5` in casadash-plugins is the example.

If CasaDash runs in Docker on a bridge network, broadcasts don't reach the LAN; set the device's address in the widget, which sends the search straight to it. The systemd unit already allows IPv4/IPv6 sockets (`RestrictAddressFamilies`), so nothing changes there.

### `feed` format

CasaDash parses RSS 2.0, RSS 1.0 (RDF) and Atom itself and gives the plugin:
`{ "feed": { "title", "link" }, "items": [ { "title", "link", "published", "summary", "image" } ] }`.

`summary` is plain text from the description (or `content:encoded`), at most 280 characters. `image` is only there when the item has a picture, taken from the first of: an `<enclosure>` with an `image/*` type, `media:thumbnail`, `media:content` with `medium="image"` (or an image type), an Atom `<link rel="enclosure">` with an image type, then the first `<img src>` in the content or description (tracking pixels of 1×1 are skipped). Media RSS inside `media:group` counts too (YouTube feeds). Relative addresses are resolved against the item's link, then the feed's address; anything but http(s) (`javascript:`, `data:`) is dropped.

### Pictures in list widgets

Browsers never load a widget's pictures from the sites themselves. The widget data sends `/api/widgets/plugin/{id}/img/{hash}` instead; CasaDash downloads the picture the first time someone who may see the widget asks for it, keeps it in `data/images` (up to 200 MB, oldest dropped first, each kept 30 days), and serves it from there, so cards still show when the site is down. Only pictures the widget's latest result holds are served.

The download is limited: http(s) only, no user name or password in the address, 10 seconds, 3 redirects, 3 MB; only JPEG, PNG, GIF, WebP and AVIF, checked from the file's bytes (never SVG). Hosts the plugin may contact (rule 3 below) may be on the LAN; any other host must resolve to public internet addresses only, checked on the address actually connected to, so a feed can't make CasaDash read a device on your network. Pictures from other hosts are only fetched for `feed` plugins (news sites often keep pictures on a separate server); a `json` plugin reads services that may hold private data, so its pictures must come from hosts it may contact. Code plugins can't return pictures yet.

## Security model

Plugins come from strangers. The rules (native plugins follow 1 to 5 and 7 as well; see [Native plugins](#native-plugins-phase-5) for what they don't get from the sandbox):

1. **Plugins never run in the main page.** All fetching happens on the server; the browser only receives the rendered result (titles, links, numbers). A plugin's own UI runs in a sandboxed iframe with no network and an opaque origin, and only sees data its server side returned (with secrets scrubbed).
2. **Secrets stay on the server.** `secret` settings are masked in the admin API (like the Pulse token), never sent to visitors, and left out of backups. A plugin can only place a secret into its fetch request.
3. **Plugins only reach allowed hosts.** The rendered fetch URL must point to a host from the plugin's `permissions.hosts` or to a host the user typed into one of its `url` or `urls` settings. Pictures in list widgets are the one exception, with their own limits (see [Pictures](#pictures-in-list-widgets)). Anything else is refused, so a plugin can't send your API key somewhere else.
4. **Output is data, not markup.** Text is shown as text. Links must be `http(s)`. Responses are limited in size (2 MB) and time (10 s).
5. **Only the admin installs and configures plugins.** Visitors see a widget only if it isn't private and is shown on a page that is visible without login. Installing from a repository other than casadash-plugins, or from a link, asks first and warns that the plugin is not verified.
6. **Sandboxed plugins** get no file system, no environment and no network of their own: only the host's `fetch`, under the same host rules (also after redirects), at most 16 requests per run, 16 MB per response. A run may use 256 MB of memory and 30 seconds; then it is stopped. Only one run per widget happens at a time (everyone viewing the dashboard shares it), at most half the CPU cores' worth of code plugins run at once, and their memory is handed back to the system after each run, so a small LXC stays usable. Every secret setting value is replaced by `••••` in what the plugin returns or logs, so a plugin can't show your password on the dashboard. The downloaded module must match the checksum in its manifest.
7. **Actions change things, so only the admin runs them, and only after confirming.** A plugin can only offer the actions it declares; a UI asking for anything else is ignored. Each widget's actions run at most 10 times a minute, so a stuck button or script can't hammer your app. A Light plugin's action request is built from settings only and follows rule 3.
8. **Searching the LAN is native-only and opt-in.** Only a native plugin that declares `permissions.lan`, after the admin allowed it at install, may ask CasaDash for LAN operations (device discovery, port checks, page titles), and only on private addresses it found or the admin typed, with the limits in [LAN access](#lan-access-native-only). No plugin gets a socket of its own. Suggested apps a plugin returns are shown to the admin only, who adds each one as a tile or dismisses it.

## Packaging and distribution

```
casadash-plugins/            separate repository: every plugin lives here
  sdk/                       Go SDK (sdk.Handle, in.Fetch, in.GetJSON, sdk.Native, test helpers)
  sdk/ui/                    casadash.js, the helper for a plugin's ui.html, and Inline()
  plugins/
    rss/       manifest.json  README.md                                (Light)
    jellyfin/  ...                                                     (Light: also github-releases, immich, overseerr, radarr, sabnzbd, sonarr)
    pulse/     manifest.json  README.md  ui.html  pulse.go  parse.go   (Native: package pulse)
      wasm/    main.go                                                 (its WebAssembly build, for older CasaDash)
    pihole/    manifest.json  README.md  pihole.go                     (Native: package pihole)
      wasm/    main.go
    ps5/       manifest.json  README.md  ps5.go                        (Native only: uses LAN access, no WebAssembly build)
    karakeep/  manifest.json  README.md  karakeep.go                   (Native: package karakeep)
      wasm/    main.go
  templates/
    go-wasm/                 starting point for a Sandboxed plugin
  tools/dist/                builds dist/<id>/{manifest.json, README.md, <id>.wasm, ui.html} and dist/catalog.json
```

Its CI publishes `dist/` to the `dist` branch, so a plugin's install link is `https://raw.githubusercontent.com/robogrikis/casadash-plugins/dist/<id>/manifest.json`. Each plugin's `README.md` is shown in CasaDash before you install it, and from its *README* button afterwards. A plugin can also be installed from the link of its `manifest.json` (the README and `ui.html` are fetched from the same folder).

CasaDash itself ships with no plugin installed. On a fresh install it adds one RSS widget with CasaDash's own release notes (from GitHub, every 15 minutes; delete the widget to stop it). `plugins/` in this repository keeps copies of the Light plugins that shipped inside CasaDash up to 0.7, only so that existing installs keep working without a download, and for that first RSS widget.

Settings → Plugins and connections lists, per repository, the plugins in its `catalog.json` (fetched when you open the tab, cached for 10 minutes) with an *Install* or *Update to x* button. Native plugins are listed under casadash-plugins without a download.

A repository's `catalog.json`:

```json
{
  "api": 1,
  "name": "My plugins",
  "plugins": [
    { "id": "weather", "name": "Weather", "version": "1.0.0", "kind": "light",
      "description": "...", "icon": "mdi-weather-partly-cloudy", "homepage": "https://...",
      "manifest": "weather/manifest.json" }
  ]
}
```

`manifest` is relative to the catalog. `kind` is `light` or `sandboxed`; entries that claim `native` are ignored for repositories other than casadash-plugins (native code can't be downloaded). To publish your own repository, put your plugins' folders and a `catalog.json` on any web server (a GitHub branch works, like casadash-plugins does); `go run ./tools/dist` in a copy of casadash-plugins builds both. Users add the catalog's link in **Settings → Plugins and connections → Plugin repositories**; your plugins are then shown as *not verified*.

Updates: CasaDash offers *Update to x* only when the repository the plugin was installed from lists a **newer** version (semantic version compare, the same as for CasaDash releases: `1.10.0` is newer than `1.9.0`), and only one that runs on this CasaDash. It never offers an older or merely different version. Release notifications follow the same rules.

### Minimum CasaDash version

A plugin version can need a newer CasaDash, for example RSS 1.1.0 uses manifest fields that CasaDash 0.20 added. CasaDash 0.19 and older don't know `minCasaDash` and refuse manifests with unknown fields, so a catalog has to keep such versions out of what they read. The catalog format stays `api: 1` and only gains fields that 0.19 ignores (it reads `id`, `name`, `version`, `description`, `icon`, `homepage`, `kind` and `manifest` of each entry in `plugins` and nothing else):

```json
{
  "api": 1,
  "name": "casadash-plugins",
  "plugins": [
    { "id": "rss", "name": "RSS feed", "version": "1.0.0", "kind": "light", "manifest": "rss/manifest.json",
      "releases": [
        { "version": "1.1.0", "manifest": "rss/1.1.0/manifest.json", "kind": "light", "minCasaDash": "0.20.0" },
        { "version": "1.0.0", "manifest": "rss/1.0.0/manifest.json", "kind": "light" }
      ] }
  ],
  "newerPlugins": [
    { "id": "fresh", "name": "Fresh", "version": "1.0.0", "kind": "light", "manifest": "fresh/manifest.json", "minCasaDash": "0.20.0" }
  ]
}
```

- An entry's own `version`, `manifest` and `kind` are what CasaDash 0.19 and older see: the newest version **without** a `minCasaDash`.
- `releases` (optional) lists every version a CasaDash may pick, with its own `manifest`, `kind` and `minCasaDash`. CasaDash 0.20 and newer install and offer the newest release whose `minCasaDash` is at most its own version. Without `releases`, the entry itself is the only release, with the entry's `minCasaDash` if it has one.
- `newerPlugins` holds plugins that have no version for CasaDash before 0.20. 0.19 never reads it; 0.20+ reads it like `plugins` (an id already in `plugins` wins).
- When no release of a plugin runs on this CasaDash, Settings → Plugins and connections still lists it, as *Needs CasaDash x or newer*, without an Install button. When a newer release exists than the one this CasaDash can run, the installed plugin says which CasaDash it needs.
- CasaDash also checks the manifest's own `minCasaDash` when installing from any link, and names the version it needs instead of the unknown field when an older-style parse fails, so a plugin for a newer CasaDash is never half-installed.
- A development build (`dev`) counts as new enough for everything.

Keep the version older CasaDash installs at the same `manifest` path it always had (`<id>/manifest.json` for casadash-plugins), since installed plugins and install links point there. casadash-plugins does this in `tools/dist`: a plugin's folder holds its newest version, earlier versions that older CasaDash still needs live in `plugins/<id>/older/<version>/` (Light plugins only), every version is published at `dist/<id>/<version>/`, and `dist/<id>/` holds the newest version without a `minCasaDash`.

## Phases

1. **Foundation** (done): plugin manager in Settings, no-code plugins (`json` and `feed`), `list` and `stats` widgets in the sidebar, install from the bundled catalog or a URL, built-ins with on/off switches. Bundled examples: **RSS** (simplest) and **GitHub releases** (JSON, optional token).
2. **Layout** (done): app tiles and widgets are resized on the grid in whole cells, up to 4×4 (drag the corner in edit mode, or focus the corner and use the arrow keys). A widget lives in the sidebar until you add it to a group; removing it from the group puts it back. New tiles are 1×1 and widgets start in the sidebar, so the simple homepage stays the default. Bundled plugins for common homelab apps: Jellyfin, Radarr, Sonarr, Overseerr/Jellyseerr, Immich, SABnzbd.
3. **Code plugins** (done): wazero runtime with the sandbox above, install from a URL with checksum, stats + meters + list output, Go SDK and template in `casadash-plugins`. **Pulse** is available there as a code plugin with its own README, plus **Pi-hole v6** (login, read, logout).
4. **Custom UI and actions** (done): `ui.html` in a sandboxed iframe, declared actions that the admin confirms, and the casadash-plugins catalog inside Settings → Plugins and connections. Pulse 1.1 has its own UI with tabs (VMs & LXC, Docker, Storage) like the built-in widget; Pi-hole 1.1 can pause and resume blocking.
5. **Native plugins** (done): trusted plugins compiled into CasaDash from the same source as their WebAssembly build. Pulse is the first; it replaces the old built-in Pulse widget, whose settings move over automatically. A guide for checking a plugin before you trust it: [plugin-review.md](plugin-review.md).
6. **Diagnostics** (done): *Settings → Import and backup → Download diagnostics* shows each widget's runs, average and longest run time, output size, errors and next retry, with addresses and secrets replaced by placeholders. **Later:** hooks for the AI/MCP ideas in the roadmap.
7. **Repositories and three kinds** (done, 0.8): every plugin lives in casadash-plugins and CasaDash ships with none installed; Light, Sandboxed and Native kinds shown in the plugin list; Pi-hole becomes Native; your own plugin repositories, marked *not verified*; Light plugins get their own layout and action buttons; actions are limited to 10 a minute per widget; a fresh install starts with CasaDash's release notes.
8. **Suggested apps, plugin state and LAN access** (v0.9): plugins can suggest links as app tiles (shown with Docker's in the *Detected apps* panel, which replaces the Docker panel; Docker now suggests every published port) and keep a little state per widget; native plugins can search the LAN with the admin's permission. First user: the **PS5** plugin (finds a jailbroken PS5, shows whether it is on or in rest mode, suggests its homebrew web pages).

## Not planned

- **Go's native `plugin` package:** it requires the exact same Go version and build flags and breaks on every update. Native plugins are compiled in instead.
- **Downloading native code:** a downloaded program that runs outside the sandbox could do anything CasaDash can. Downloads are always WebAssembly.
- **Plugin JavaScript in the main page:** one bad plugin could take over the admin session. Custom UI is iframe-only.
- **Running other dashboards' widgets directly** (homepage, Homarr, Dashy): they are built into those apps, not plugins. Their API knowledge is reusable (by reading docs, not copying code). Importing homepage's `customapi` widgets is not planned either: with the SDK, anyone who needs one can write a plugin for it.
