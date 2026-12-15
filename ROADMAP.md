# Roadmap

## Where things stand: v0.13.x, early testing

CasaDash works, but it has only been tested in one homelab. Expect rough edges and breaking changes before v1.0.

**Done so far:** apps and groups edited in the GUI with drag & drop, icon picker, wallpaper and theme, health checks, host stats, a Pulse widget (resources and alerts), Docker control through the token-protected CasaDash agent (several hosts), time zone and date/time formats, video wallpapers, homepage YAML import, JSON backup, admin login, Docker image, LXC install script and Proxmox one-command LXC creation; then plugins (v0.4 to v0.8), pages with visitor visibility (v0.7), a media library and weather (v0.8.1), detected apps and LAN access for plugins (v0.9), a read-only MCP server for AI assistants (v0.10), MCP actions you approve on the dashboard (v0.11), AI-assisted setup with a network scan (v0.12), and MCP tools for pages, appearance, plugins and widgets (v0.13). Details per release are below and in the GitHub releases.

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
- **notification center:** a bell in the header (admin only, never shown to visitors) that collects what needs attention, with read/unread and a short history. It replaces the separate "down/up notifications" idea. Possible sources, each switched on or off on its own:
  - a new CasaDash release (from the About page's update check) and plugin updates;
  - apps going down or coming back (from health checks), per app or per group;
  - MCP actions waiting for approval (v0.11);
  - new detected apps (Docker, plugins such as the PS5);
  - plugin errors, API tokens about to expire, a finished update or backup.
  Settings are scoped: per source, per destination (the bell only, or also ntfy, Gotify, Discord), per app/group for health, and quiet hours. External destinations hold their URLs and tokens as secrets (masked, left out of backups and diagnostics).
- **update from the dashboard (LXC / script installs):** an *Update* button next to the update check, for installs made with `install.sh`. Docker installs keep updating by pulling the image, and the button shows that command instead. The CasaDash service is sandboxed (`ProtectSystem=strict`, its own user) and can't replace its own binary, so the update runs in a separate root `casadash-update` unit, started through a systemd path unit when the dashboard asks for it. Things to settle:
  - the admin confirms first; the release notes are shown before updating; no automatic updates unless switched on;
  - the download is checked against the release checksum before anything is replaced;
  - a backup of the database is made first, and the old binary is kept, so a failed start rolls back by itself;
  - progress and the result show in the dashboard (and in the notification center), including after the restart;
  - the Docker agent (`casadash agent`) on other hosts is updated separately, and the dashboard says when its version differs.
- **change history and undo:** a *History* list (admin only) of every change to the dashboard, so a mistake, or something an AI assistant did through MCP, can be taken back. Today approved MCP actions are kept only in memory for an hour, and the only way back is a JSON backup you made earlier. Ideas to settle:
  - **change sets:** changes are grouped into one entry per "thing that happened": one edit-mode session when you press Done, one approved MCP request, one AI setup proposal, an import, adding detected apps in one go. Each entry says who made it (you in the browser, an API token by its name, a plugin, an update) and lists what changed in plain words ("added 3 apps to Media, renamed group Tools");
  - **undo a set:** each entry stores the before and after of what it touched, and *Undo* puts back the before. If a later change touched the same apps, CasaDash says so and lets you undo both together or cancel, never silently overwriting newer work;
  - **restore points:** an automatic snapshot of the whole layout before risky changes (an MCP setup proposal, an import, an update), so you can go back to "how it was this morning" in one step. This sits alongside JSON backups;
  - **what can't be undone:** things outside CasaDash, such as starting, stopping or restarting a container, are listed in the history but marked as not undoable. Where an opposite action exists (start after stop), the entry offers it;
  - **secrets never go into history:** plugin secrets, passwords and tokens are left out of the stored before/after, like backups do;
  - **keeping it small:** a retention limit (for example the last 200 sets or 90 days) set in Settings, with restore points kept longer;
  - **MCP:** an assistant can read the history (`list_history`) so it knows what changed and can explain it. An undo it asks for goes through the same approval as other actions;
  - it ties in with the notification center: "an assistant made 5 changes" can link straight to that entry.
- **per-page appearance:** Settings → Appearance stays the default for every page, and each page can override the settings that make sense per page. Each override is a switch per setting: "same as default" or the page's own value, so a later change to the default still reaches every page that didn't override it.
  - **per page:** wallpaper (image, video or gradient) with its blur, dim, fallback and "first frame only"; theme (dark/light) and accent colour; tile size and descriptions; clock, greeting, logo/title and weather shown or hidden; search bar shown or hidden; the host and Docker widgets shown or hidden (the side column already is per page).
  - **global only:** time zone and date/time formats, the dashboard title and logo image, the search provider, the weather place, and everything outside Appearance.
  - **things to settle:** switching pages (tabs or swipe) fades between different wallpapers and loads the next page's wallpaper early; only the current page's video wallpaper plays, so many video pages don't use more memory; visitors see a public page with its own look; *Duplicate page* copies its overrides; *Reset to default* per setting and per page; maybe "copy the look from another page"; backups, import, the change history and MCP tools include the overrides.
- **hide apps that are down:** a per-app switch (and a default in Settings for new apps, such as detected links) that hides a tile from the normal dashboard while its health check reports it down. Edit mode still shows it. Only for apps with a health check. Example: the PS5's homebrew links show only while the PS5 is on. Edge cases to settle:
  - right after the page loads, an app that was down last time stays hidden, so tiles don't appear and then vanish;
  - hide only after 2–3 failed checks in a row, and show again on the first good one, so flapping apps don't jump around;
  - the tiles after it close the gap, while the layout set in edit mode stays as it is;
  - a group whose apps are all hidden hides its heading too;
  - search still finds hidden apps, marked offline;
  - the same for visitors and the admin on the normal view;
  - a small "N offline" note shows the hidden apps when tapped;
  - health checks run from the server, which may not reach an app your device can (e.g. over Tailscale), so turn it on only where the check is reliable.
- direct Proxmox API support as an alternative to Pulse
- PWA (install to phone home screen), translations
- per-tile custom CSS and themes shareable as files
