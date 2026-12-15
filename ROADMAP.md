# Roadmap

## Where things stand: v0.15.x, early testing

CasaDash works, but it has only been tested in one homelab. Expect rough edges and breaking changes before v1.0.

**Done so far:** apps and groups edited in the GUI with drag & drop, icon picker, wallpaper and theme, health checks, host stats, a Pulse widget (resources and alerts), Docker control through the token-protected CasaDash agent (several hosts), time zone and date/time formats, video wallpapers, homepage YAML import, JSON backup, admin login, Docker image, LXC install script and Proxmox one-command LXC creation; then plugins (v0.4 to v0.8), pages with visitor visibility (v0.7), a media library and weather (v0.8.1), detected apps and LAN access for plugins (v0.9), a read-only MCP server for AI assistants (v0.10), MCP actions you approve on the dashboard (v0.11), AI-assisted setup with a network scan (v0.12), MCP tools for pages, appearance, plugins and widgets (v0.13), change history with undo (v0.14), and a notification center (v0.15). Details per release are below and in the GitHub releases.

**Needs testing on real hardware**, so please report what breaks:

- [ ] `proxmox-lxc.sh` on a real Proxmox VE 8 host (only tested against mocked `pct`/`pveam`)
- [ ] the systemd sandbox inside an unprivileged LXC (look for `226/NAMESPACE`)
- [x] the Pulse widget against a real Pulse instance (checked on one homelab with ~340 resources)
- [ ] the CasaDash agent on real Docker hosts (compose and `install.sh --agent`)
- [ ] the Docker image (`ghcr.io/robogrikis/casadash`) running as a compose stack (e.g. in Dockge or Portainer)
- [ ] behind Nginx Proxy Manager over HTTPS (`CASADASH_SECURE_COOKIE=1`)
- [ ] mobile layout and Safari

## Planned / ideas

These are directions, not promises. The order is a rough priority.

### 1. Plugins

Let anyone add integrations without changing CasaDash: Pi-hole, Jellyfin, Sonarr/Radarr, Immich, Uptime Kuma, Syncthing and more. The full design is in [docs/plugins.md](docs/plugins.md).

- [x] **Phase 1, foundation:** plugin manager in Settings, no-code plugins (JSON and RSS/Atom), list and stats widgets, install from the bundled catalog or a URL, secrets kept on the server. Bundled: RSS feed, GitHub releases.
- [x] **Phase 2, layout:** resize app tiles and widgets on the grid (drag a corner or use the arrow keys), place widgets in groups or the sidebar. Plugins for Jellyfin, Radarr, Sonarr, Overseerr, Immich and SABnzbd.
- [x] **Phase 3, code plugins:** sandboxed WebAssembly (wazero), Go SDK and template in [casadash-plugins](https://github.com/robogrikis/casadash-plugins), Pulse and Pi-hole v6 as code plugins.
- [x] **Phase 4, custom UI and actions:** plugin UI in sandboxed iframes, plugin actions the admin confirms (Pi-hole: pause/resume), browse the casadash-plugins catalog inside CasaDash.
- [x] **Phase 5, native plugins:** trusted plugins compiled into CasaDash from the same source as their WebAssembly build; Pulse is the first and replaces the old built-in widget (settings move over automatically). A [guide for checking a plugin](docs/plugin-review.md), with a prompt for AI review.
- [x] **Plugin repositories and three kinds (v0.8):** all plugins live in casadash-plugins and CasaDash ships with none installed (a fresh install shows CasaDash's release notes); Light, Sandboxed and Native kinds explained in the plugin list; Pi-hole becomes Native; add your own plugin repositories (marked *not verified*); Light plugins get their own layout and action buttons; actions limited to 10 a minute per widget.
- [x] **Suggested apps and LAN access (v0.9):** one *Detected apps* panel for Docker's and plugins' suggestions, one per published port (add with one click, dismiss, bring back); plugins can suggest links as app tiles and keep a little state per widget; native plugins can search the local network after you allow it (device discovery, port checks, page titles, private addresses only). First user: the PS5 plugin (finds a jailbroken PS5, shows whether it is on or in rest mode, suggests its homebrew web pages).
- [x] About page with versions, links and a gentle update check (v0.7).
- [x] Diagnostics export (Settings → Import / Backup): run times, sizes and errors per plugin, system and memory info, health checks and recent log lines, with names, addresses and secrets left out, to attach to a bug report.

### 2. AI and MCP

- [x] **Read-only MCP server built into CasaDash (v0.10).** AI assistants (Claude Code, Claude Desktop and other MCP clients) can read the homelab at `/mcp` with tools such as `list_apps`, `app_status`, `docker_containers`, `widget_data` and `detected_apps`, using per-client API tokens made in **Settings → API tokens**. See [docs/mcp.md](docs/mcp.md). An assistant panel inside the dashboard is not planned: an MCP client does that job, with the model you choose (Claude, or a local model).
- [x] **MCP actions with confirmation (v0.11).** A token can be allowed to ask for changes: add, edit or remove apps, add or dismiss detected apps, and start, stop or restart containers. Each request waits as a card on the dashboard until the admin approves or rejects it (it expires after 10 minutes); a token can instead be trusted to skip that, leaving the AI client's own prompt as the only check. Settings, plugins and tokens stay out of reach.
- [x] **AI-assisted setup (v0.12).** Your own assistant (through MCP) looks at the apps CasaDash found in Docker, plugins and a network scan, sorts them into groups with names, icons and health checks, and files one proposal that you tick off on the dashboard. Comes with a ready-made `setup_dashboard` prompt and an icon search. The network scan (common web ports on CasaDash's own private network) also has a button in *Detected apps*.
- [x] API tokens can be edited (permission, expiry, name) without connecting the AI app again (v0.12).
- [x] **More MCP tools (v0.13).** Pages (create, rename, public or private, side column, delete, order), groups (rename, move, delete, order), app order, appearance (theme, accent, wallpaper, blur, dim, tile size, clock, logo), image uploads, and plugins: install from the official catalog (always with approval), add, configure, show, hide, place and remove widgets. Secret plugin settings stay out of reach. Change requests answer at once instead of waiting for approval. Fixed: a widget placed in a group made `propose_setup` think every app was on the dashboard already.

### 3. Everything else

- [x] API tokens for automation, used by the MCP server: read-only (v0.10), or allowed to ask for changes (v0.11)
- SSO through OIDC (Authentik, Authelia), and several users with viewer and editor roles
- [x] several pages, with per-page, per-app and per-widget visibility for visitors (v0.7)
- [x] media library for uploads, weather next to the date, per-device video wallpaper switch with a fallback, logo/title/greeting switches (v0.8.1)
- [x] tidy-up (v0.8.2): shorter Settings texts, widget errors hidden from visitors and written in plain words, no polling in hidden tabs, icons kept on the server, foldable groups and full app names on phones, keyboard focus ring
- a compact links (bookmarks) widget, notes, an embed (iframe) widget and a calendar (iCal, upcoming *arr releases)
- login through a reverse proxy (Authelia, Authentik forward auth)
- per-group layouts (list or compact)
- uptime history and response-time sparklines on tiles
- [x] **notification center (v0.15):** a bell in the header (admin only, never shown to visitors) with read/unread and the last 200 notifications (30 days). Sources, each with its own *Bell* and *Push* switch in *Settings → Notifications*: apps down for 5 minutes and back up (groups can be left out), AI requests waiting for approval, changes an AI made without approval (linked to History), new detected apps (checked every 10 minutes), API tokens expiring within a week, and new CasaDash and plugin versions (off by default: it makes CasaDash ask GitHub every 12 hours). Push to Discord webhooks and generic JSON webhooks, with a test button and quiet hours. Webhook addresses and tokens are secrets: masked, left out of backups, state and diagnostics. Still open: ntfy and Gotify (a generic webhook reaches both through e.g. Apprise), plugin errors, per-app (not only per-group) health switches, a finished update or backup.
- [x] **update from the dashboard (v0.16, installs made with `install.sh`):** *Settings → About* shows the release notes of a newer release and an *Update* button. After the admin confirms, the sandboxed dashboard only writes a request file; a systemd path unit starts the separate root `casadash-update` service (`casadash update-run`), which accepts only a newer version, downloads it from the official release, checks it against `SHA256SUMS`, stops CasaDash, backs up the database (the last 3 are kept in `/var/lib/casadash-update/backups`), keeps the old binary, installs the new one and waits for it to answer, and otherwise puts the old binary and database back by itself. Progress shows on the About page through the restart, and the result lands in the bell. Docker installs see the `docker compose pull` command instead; older script installs are told to run `install.sh` once more. Still open: the Docker agent on other hosts is updated separately, and the dashboard doesn't yet say when its version differs; no automatic updates.
- [x] **per-page appearance (v0.16):** *Settings → Appearance* stays the default for every page, and its *Settings for* picker edits one page instead: wallpaper (with blur, dim, the video fallback and "first frame only"), theme and accent, tile size and descriptions, clock, greeting and logo/title shown or hidden, and whether the weather, search bar and host stats show on that page (a page can hide these, not turn on what's off for the dashboard). A page stores only what differs from the default, so a later change to the default still reaches it; each own setting has a *reset*, and the page a *Reset this page to the default*. Time zone and formats, the title, logo, greeting text, search engine and weather place stay global. Switching pages fades between wallpapers and loads the neighbouring pages' wallpaper early; only the current page's video plays. Visitors see each public page's own look; *Duplicate page* copies it; backups, the change history and MCP (`set_appearance` with `page` and `reset`, `get_appearance` lists pages with their own settings) include it.
- [x] **change history and undo (v0.14):** *Settings → History* lists every change to pages, groups, apps, widgets and the appearance, made in the browser (one entry per edit-mode session), by an AI assistant (one per approved request, under the token's name), by an import or by an undo, in plain words. *Undo* puts back what one change touched; if a later change touched the same things, CasaDash names it and offers to undo both. Restore points (before the first change of each day, before risky changes such as deleting a page, an import, an AI setup proposal or an undo, or saved by hand) bring back the whole dashboard. Container actions by an assistant are listed but can't be undone. Secrets never go into the history, and it is not in backups. Kept 7 to 365 days (default 90), at most 500 changes; restore points 30 days. MCP: `list_history` and `undo_change` (with approval). Still open: offering the opposite container action.
- [x] **hide apps that are down (v0.16):** a per-app *Hide while it's down* switch in the app editor (only with the online status check), and a default for new apps in *Settings → Appearance* that detected apps and AI assistants (`add_app`, `add_detected_app`, `propose_setup`) use too. An app hides after 2 failed checks in a row and comes back on the first good one; right after the page loads, apps whose check hasn't answered yet stay hidden, so they don't appear and vanish. The tiles after it close the gap; edit mode shows everything; a group whose apps are all hidden hides its heading; search still finds them (with the red dot); a small "N offline apps hidden · show" note brings them back on request. The same for visitors. Kept in the history, backups and MCP (`hideWhenDown`). Still open: the check runs from the server, so it can't see apps only your device reaches (e.g. over Tailscale).
- direct Proxmox API support as an alternative to Pulse
- PWA (install to phone home screen), translations
- per-tile custom CSS and themes shareable as files
