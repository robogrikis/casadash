# CasaDash

A fast homelab dashboard you set up **entirely from the browser**.

> **Free and open source** under the [AGPL-3.0](LICENSE). Forks welcome, see [CONTRIBUTING.md](CONTRIBUTING.md).
>
> **Status: early testing (v0.x).** It works in one homelab so far. See [ROADMAP.md](ROADMAP.md) for what still needs testing and what's planned (integrations and plugins, AI and MCP).

> [!WARNING]
> **This project is AI-coded.** Read the [disclaimer](#disclaimer) before you run it, especially before exposing it to the internet.

- **Apps from the GUI.** Add, edit, drag to reorder and move apps between groups. In edit mode, drag a tile's corner to make it wide (2×1), tall or large (2×2), or show a whole group as a **list** (one row per app, with its description) or **compact** (small icons with names). Choose from 3,600+ icons in the [dashboard-icons](https://github.com/homarr-labs/dashboard-icons) catalogue, use `mdi-*` / `si-*` icons (via [Iconify](https://iconify.design)) or `sh-*` icons ([selfh.st](https://selfh.st/icons/)), or upload your own. CasaDash downloads each icon once and keeps a copy, so browsers (your visitors' too) never contact the icon sites.
- **Pages.** Split the dashboard into pages (Home, Media, ...) shown as tabs under the search bar; swipe between them on a phone. In edit mode add, rename, reorder, duplicate (to start from a copy) or delete pages; the first page is the home page. Each page has its own link (`/#media`) and can hide the side column. Each page can also have its own look: wallpaper, theme and accent, tile size, and whether the clock, weather, search bar and host stats show (everything else follows *Settings → Appearance*).
- **Phone version of a page.** In edit mode, the phone button on a page makes *Page – phone*: the same apps and widgets (change one and it changes on both), in an order of its own, where you can hide things, make apps two columns wide, hide or pre-fold groups and turn off the side column. Phones and narrow screens (600 px or less) open it by themselves; a button under the apps switches this device to the full page and back. Apps added to the page later show up last in their group, marked *New* in edit mode. It's seen by whoever sees the page, and goes when the page is deleted.
- **What visitors see.** People who aren't logged in see only the pages you mark *Visible without login*, and on them only the apps and widgets you haven't made private. Private apps and widgets are also hidden from signed-in users who can't edit the dashboard (on their own pages, users see their own private things). Give your family the address, and they see just the home page you prepared.
- **Live status.** Every app gets a background health check and a green or red dot. An app can be checked at its own address (say its LAN address or a `/health` page) when its link is a public address behind a login; only people who can edit the app see that address.
- **Customise.** Wallpaper (preset, upload or URL, including looping video wallpapers, with a guide in Settings for checking and re-encoding any video), blur and dim, accent colour, dark or light glass, tile size, greeting and search. While *Settings → Appearance* is open the dashboard behind it stays untinted, so every change shows live; **Preview** puts the drawer away for a full look (handy on phones). The search bar filters your apps and searches the web with several engines: pick a default and give each a shortcut, so `!yt cats` goes to YouTube (presets for DuckDuckGo, Google, YouTube, Wikipedia and GitHub, or add your own such as a SearXNG on your LAN). Video wallpapers lose their sound track on upload (so your computer doesn't show them as playing media), can be switched off per device, and have a fallback image for devices or browsers that can't play them. Show or hide the logo and title (or use your own logo), the clock, greeting, date, weather and search bar. A clock with your choice of time zone, 12/24-hour time, seconds, and date format (presets or a custom pattern).
- **Custom CSS and themes.** Give one app its own look (a colour, a gradient, a badge, a hover effect) under **Custom CSS** in its editor, or every tile a style under **Settings → Appearance → Tile style**. CasaDash checks the CSS: it can only style that tile, can't load files or reach other sites (no `url()`, no `@import`) and can't cover the page. **Themes** (same place) export the look as a small file you can share, and apply someone else's: CasaDash shows what it changes first, and asks before using a wallpaper from another site.
- **On your phone.** The dashboard fits phones and tablets, and installs like an app: in Safari tap *Share → Add to Home Screen*, in Chrome on Android *⋮ → Add to Home screen* (a full app with its own window only over HTTPS; on plain `http://` Android adds a shortcut that opens in the browser). Installed, it opens full-screen and shows an offline page when it can't reach your server. On a phone, apps sit in two columns and widgets take the full width at the height of what they show; the sizes you set on a computer stay for wider screens. To rearrange on a phone, turn on edit mode and use the arrows on each app and widget, or hold one for a moment and drag it. Nothing else is stored on the phone.
- **Weather.** Optional, next to the date: current weather and today's low and high from [Open-Meteo](https://open-meteo.com) (free, open source, no account). Off until you pick a place in Settings → Appearance.
- **Media library.** Settings → Media shows every uploaded image and video with its size and where it is used, lets you set it as wallpaper or logo, remove a video's sound, upload more and delete what you don't need. Uploaded images also show up in the app icon picker.
- **Host widget.** CPU, RAM, disk and network of the Docker host or LXC.
- **Links, notes and embeds.** Three widgets that are part of CasaDash, nothing to install (**Settings → Widgets → Add a widget**): **Links**, a compact list of links (name, address, optional icon) for things that don't need a whole app tile; **Notes**, your own text with simple Markdown; and **Embed**, another web page shown inside the dashboard, such as a Grafana panel. Put them in the side column or a group, as many as you like; mark one private to keep it from visitors. An embedded page loads in the viewer's browser straight from its address, in a sandbox that can't take over the dashboard; many sites refuse to be shown inside another page.
- **Releases.** One widget that answers "what should I update?" (**Settings → Widgets → Add a widget → Releases**): track many projects at once from GitHub, Forgejo / Gitea / Codeberg (also your own server), Docker Hub and GHCR image tags. It shows *N new of M tracked*, split into **New** and **Up to date**; click a row for the release notes (on phones they open as a drawer). "New" is per user: newer than what you marked as viewed, or than the version that runs here, typed or read from a Docker container's image tag. Visitors only see the latest versions. CasaDash fetches each repository once for everyone and keeps it for 6 hours (and waits when a service says it's busy); an optional GitHub token stays on the server. Old single-repository *GitHub releases* widgets can be merged into one with a button. A bell/push notification for new releases is there, off until you switch it on.
- **Pulse and Pi-hole.** Everything your [Pulse](https://github.com/rcourtman/Pulse) instance monitors (Proxmox nodes, VMs and LXCs, Docker hosts and containers, storage, PBS) plus its active alerts, read with a read-only API token; and Pi-hole v6 stats with pause/resume buttons. Both are Native plugins, compiled into CasaDash: install them in **Settings → Plugins and connections**, no download needed.
- **Plugins.** CasaDash ships with none switched on; add what you need in **Settings → Plugins and connections**; the *Installed* tab shows each plugin's status (OK, error, missing secret, disabled), when it last refreshed and what it may contact. They come from the [casadash-plugins](https://github.com/robogrikis/casadash-plugins) repository: Jellyfin, Radarr and Sonarr queues, Overseerr/Jellyseerr requests, Immich, SABnzbd, RSS/Atom feeds, GitHub releases, a **calendar** (iCal calendars plus upcoming Sonarr, Radarr and Lidarr releases), Pulse and Pi-hole. There are three kinds, and the list says which is which: **Light** (no code, just settings and a template; the safest and lightest), **Sandboxed** (code in a WebAssembly sandbox; safe even from strangers, but each uses some memory) and **Native** (compiled into CasaDash; the fastest, updates come with CasaDash, only as safe as its review). You can add other people's plugin repositories too; their plugins are marked *not verified*. **Connections** keep a service's address and secrets once (**Settings → Plugins and connections → Connections**): two Pi-hole widgets share one password, a *Test* button checks it, an external address makes the widget's links open the address your browser can reach, and an AI assistant can add a widget that uses a connection without ever seeing its secret. Updating to 0.20 turns existing widget settings into connections by itself, sharing equal ones. Plugins can bring their own widget layout and buttons such as *Pause Pi-hole for 5 minutes*, which only the admin can press, and suggest apps you add with one click, such as web pages a plugin found on a device in your network. See [docs/plugins.md](docs/plugins.md), and [how to check a plugin before you trust it](docs/plugin-review.md).
- **Widgets anywhere.** Widgets live in the sidebar, or put them into a group next to your apps (edit mode → *Add widget*) and resize them like tiles.
- **Detected apps.** One panel for everything CasaDash finds that isn't on your dashboard yet: each published port of a running Docker container (`homepage.*` labels are understood) and the web pages plugins find on devices in your network. **+** adds one as an app (rename it first if you like), **×** stops suggesting it, and you can bring dismissed ones back. Below them, the Docker containers grouped by compose stack, with start, stop and restart, on one or several Docker hosts, and optional links to the web UI that manages each host or stack (Dockge, Portainer, ...).
- **Homepage import.** Load `services.yaml` and `bookmarks.yaml` in one click. JSON backup and restore.
- **Ask an AI assistant.** An [MCP](https://modelcontextprotocol.io) server lets Claude Code, Claude Desktop and other MCP clients answer questions like *"which of my apps are down?"* from your dashboard: apps, health checks, Docker containers, widgets and detected apps. If you allow it, the assistant can also ask to add, edit or remove apps, pages and groups, change the wallpaper and theme, upload icons, add and configure plugin widgets (never their API keys; it can use your connections), start, stop or restart containers, or **set up your whole dashboard**: it sorts what CasaDash found into groups with names and icons, and you tick off the proposal on your dashboard. Each request waits until you approve it.
- **Hide apps that are down.** Apps that are often off, like a console or a laptop, can hide themselves while their health check says they're down, and come back when they answer. A small "N offline" note shows them on request.
- **Notifications.** A bell in the header collects what needs your attention: apps that have been down for 5 minutes, AI requests waiting for you, new apps found, tokens about to expire, problem reports, and, if you turn it on, new versions. Problems are **open** until they go away by themselves (an app back up resolves its entry) or you mark them done; the same thing again counts up on one entry (*×3*), and an app that keeps dropping (3 times in an hour) is one "keeps dropping" entry that stays quiet until it has been up for 30 minutes. Severity shows as a word and a colour (Critical, Problem, Notice, OK). Act right from the bell: open the app or check it again, approve or reject an AI request, undo an AI change, extend a token by 30 days, add or dismiss a found app, read release notes, mark done. Each source can also go to Discord or any webhook (Home Assistant, n8n, Apprise...), with quiet hours; "back up" is pushed as a short message about the same entry (webhooks get its `id`, `state` and `severity`). 1000 entries are kept for 90 days, open ones always; **Settings → Notifications → Log** lists them all with their full text (All / Open / Problems).
- **Settings as a page.** The gear opens Settings as a full page (`/#settings`), with its sections on the left and a search box: Account, Apps (every app on every page in one searchable list), Widgets (a picker with search, and an editor with a live preview that shows the widget as it will look), Media, Plugins and connections, Docker, Users and groups, API tokens, History, Notifications, Import and backup, **Background tasks** (health checks, notification checks, the update check, restore points and plugin widgets, each with its schedule, last and next run, last error and *Run now*) and **Logs** (recent log lines, passwords and keys hidden). On a phone it shows the list of sections first, then one section. **Appearance** stays a side panel next to the dashboard it changes (the brush button, or Settings → Appearance).
- **Change history and undo.** *Settings → History* lists every change to your dashboard, by you or by an AI assistant, in plain words. Undo one, or go back to a restore point taken before risky changes and at the start of each day.
- **Network scan.** One click in *Detected apps* finds web pages on your network (router, NAS, printer) that don't run in Docker. Make a token in **Settings → API tokens** and follow [docs/mcp.md](docs/mcp.md).
- **Diagnostics.** One click downloads a report for bug reports: versions, memory, how long each plugin takes and why it failed, and recent log lines. Addresses, names and secrets are replaced by placeholders.
- **About and updates.** **Settings → About** shows the versions, links to the project, and whether a newer CasaDash is out (checked only while that tab is open, at most twice a day), with its release notes. Installed with `install.sh` (LXC, VM)? An **Update** button installs it for you: the download is checked against the release checksums, the database is backed up and the old version kept, and if the new one doesn't start, the old one is put back by itself. With Docker it shows the command to pull the new image.
- **Small and simple.** One Go binary with an embedded Svelte UI and SQLite. No Node at runtime.

## Users and sign-in

Out of the box nothing changes: you log in with the admin password, as before. Everything below is optional and off until you turn it on in **Settings → Users and groups**.

- **Several users, in groups.** You are the *owner* (the admin password; after an update your account is called `admin`). There is always exactly one owner: nobody else can remove or demote you, and only you can hand ownership to someone else (you then become an admin). Put people in a group:
  - **Admin**: everything except the owner's own rights (handing on ownership, the sign-in settings, and managing other admins: only the owner adds, changes or removes people whose group has *System*).
  - **Manager**: edits the dashboard (shared pages, groups, apps, the appearance), nothing system-level: no updates, users, plugins, API tokens or Docker hosts.
  - **User**: makes their own pages, and sees the pages shared with them.
  - **Your own groups**, made from the same short list of switches (own pages, edit the dashboard, Docker containers, plugins, users, system, API tokens). Nobody can give out a switch they don't have.

  People log in with their name and password; the owner can still leave the name empty. Visitors who aren't logged in see only public pages, as before. The history shows who made each change.
- **Pages for everyone.** Each page is public, shared with chosen users or groups, or someone's own. In edit mode, **+ My page** makes a page of your own with apps, links, notes and embeds; **Settings → Appearance** gives it its own look; the share button picks who else sees it. Admins see every page and can remove anyone's.
- **Profile.** In **Settings → Account** everyone can set a display name and a small picture.
- **Report a problem.** Logged-in users who aren't admins get a flag button: a short message goes to the admin's bell (**Settings → Notifications → Problem reports**), with CasaDash's recent log lines, addresses and passwords hidden. A few per hour.
- **Single sign-on (OpenID Connect).** For Authentik, Authelia, Keycloak, Pocket ID and other OpenID providers: create an OAuth2/OpenID client there with the *Redirect URI* that the Users tab shows (`https://<your dashboard>/api/auth/oidc/callback`), then fill in the provider address (issuer), client ID and secret. A *Sign in with …* button appears on the login form. The first time, people sign in as the CasaDash user with the same user name (or verified email), and that provider account is tied to the user from then on; unknown people are refused unless you let CasaDash add them to a group (never one that manages users, the system or API tokens). The owner and admins keep using their password unless you tick *The owner and admins may sign in this way too*.
- **Login through a reverse proxy (forward auth).** If an authentication proxy such as Authelia or Authentik already signs people in (on its own, or behind a proxy like Nginx Proxy Manager), it can pass the user name in a header (`Remote-User` for Authelia, `X-authentik-username` for Authentik). CasaDash believes that header **only** on connections that come straight from the proxy addresses you list; never from anyone else, and never through `X-Forwarded-For`. Make sure CasaDash can't be reached around the proxy, and that the proxy overwrites or removes that header on every request (a proxy host without forward auth passes a visitor's own header through). The owner and admins keep using their password unless you allow the proxy for them too.
- **Your way back in.** The password login always works, also while single sign-on is on and the provider is down or misconfigured: open the login form and type the owner password (leave the name empty). Lost the owner password? On the server itself (not through the web), run the recovery command as the user CasaDash runs as. It prints a new password once and signs the owner out everywhere:

  ```bash
  sudo -u casadash /usr/local/bin/casadash user reset-owner -data /var/lib/casadash
  ```

  In Docker: `docker exec -it casadash /casadash user reset-owner` (use your container's name). `casadash user list` shows the users; `-name <user>` first makes that user the owner; `-password-stdin` reads the new password instead of making one.
- **Backups** keep users, groups, page sharing and profiles, but never passwords, sessions, API tokens or the single sign-on client secret. After restoring on a new install, the other users need a new password from you (or sign in through single sign-on).

## Run it with Docker Compose

1. Create a compose stack from [`docker-compose.yml`](docker-compose.yml): paste it into Dockge or Portainer, or save it in a folder and run `docker compose up -d`.
   The image is built by GitHub Actions into `ghcr.io/robogrikis/casadash` (amd64 and arm64). You can also clone the repo and use `docker compose up -d --build`.
2. Open `http://<lxc-ip>:3000` and set the admin password. Visitors can still view the dashboard without it.
3. Go to **Settings → Import and backup** and pick your homepage `services.yaml` and `bookmarks.yaml`.
4. Go to **Settings → Docker**, add `http://casadash-agent:9380` with the token from `.env`. Optionally set a **Manager URL**, e.g. `https://dockge.lan/compose/{stack}` for Dockge. For Docker on other machines see [Docker hosts](#docker-hosts-the-casadash-agent).
5. Go to **Settings → Plugins and connections**, install **Pulse**, then **Add widget** and enter the Pulse address (`http://<pulse>:7655`) and an API token that has only the `monitoring:read` scope.

## Docker hosts: the CasaDash agent

CasaDash talks to Docker through a small **agent** that is built into the same binary (`casadash agent`). Run one on every Docker host, for example each LXC or VM that runs Docker. The agent:

- only allows listing containers and starting, stopping and restarting them. Create, exec, kill, delete, logs, images, volumes and everything else get `403`, and request bodies are dropped.
- needs a bearer token on every request, and never passes the token on to Docker.

Setup for a host on another machine:

1. In CasaDash go to **Settings → Docker → Add Docker host**, click **Generate** to make a token, then **Save**. The guide under each host has a ready-to-copy compose snippet that includes the token.
2. On that host, either:
   - create a compose stack from [`contrib/agent-compose.yml`](contrib/agent-compose.yml) and put the token in its `.env` as `CASADASH_AGENT_TOKEN=...`, or
   - without Docker images, run `bash install.sh --agent`. This installs a sandboxed `casadash-agent` systemd service, creates a token and prints it once. Paste that token into CasaDash instead of generating one there.
3. Set **Agent URL** to `http://<host-ip>:9380` and click **Test**.

The agent can stop your containers, so firewall port `9380` so only the CasaDash machine can reach it, and use a different token on each host.

> Why not `docker-socket-proxy`? With `POST=1` and `CONTAINERS=1` it also allows `POST /containers/create`, which lets anyone who can reach it start a privileged container that mounts the host's disk, and it has no authentication.

## Run it as a Proxmox LXC (no Docker)

CasaDash is a single binary, so a tiny LXC is enough.

### One command on the Proxmox host

[`contrib/proxmox-lxc.sh`](contrib/proxmox-lxc.sh) runs on the **Proxmox VE host** as root. It does the whole setup: download the Debian 12 template, create an unprivileged LXC (nesting on, starts at boot), update it, and install CasaDash inside with `install.sh`. It asks for the container ID, resources, storage, network (DHCP or a static IP, VLAN) and port, and shows a summary before it creates anything.

> [!CAUTION]
> **Read scripts before you run them as root**, this one included. It creates a container and installs software, and nothing stops a script from doing more than it says. Download it, read it, then run the file. Don't paste a `curl … | bash` you haven't read, from this project or any other.

```bash
# On the Proxmox host:
curl -fsSLO https://github.com/robogrikis/casadash/releases/latest/download/proxmox-lxc.sh
less proxmox-lxc.sh          # read it
bash proxmox-lxc.sh
```

To run without questions, set the values and add `-y`, e.g. `CTID=150 IP=192.168.1.50/24 GW=192.168.1.1 bash proxmox-lxc.sh -y`. `bash proxmox-lxc.sh --help` lists every setting. Installing from a private fork? Set `GITHUB_TOKEN`; it reaches the container only through a temporary root-only file that is deleted right after the install, so it never appears in the process list.

### Manually, in an LXC you created yourself

1. In Proxmox, create a **Debian 12 LXC** with 1 core, 256 MB RAM and 2 GB disk. Leave it unprivileged and keep the default *nesting* feature on.
2. Get [`install.sh`](contrib/install.sh) into the LXC, read it, and run it as root:

   ```bash
   curl -fsSLO https://github.com/robogrikis/casadash/releases/latest/download/install.sh
   less install.sh              # read it
   bash install.sh
   ```

   No internet in the LXC? Download `casadash-linux-amd64` from the [releases page](https://github.com/robogrikis/casadash/releases), `scp` it in with `install.sh`, and run `bash install.sh --binary ./casadash-linux-amd64`.
3. Open `http://<lxc-ip>:3000`, then continue from step 3 of the Docker Compose steps above.
   Because CasaDash doesn't run next to Docker here, run the [agent](#docker-hosts-the-casadash-agent) on each Docker host and add each one as `http://<docker-host-ip>:9380` with its token.

| What | Where |
|---|---|
| binary | `/usr/local/bin/casadash` |
| data (database, uploads) | `/var/lib/casadash` |
| settings | `/etc/casadash/casadash.env` (port, HTTPS cookie flag) |
| service | `systemctl status casadash`, `journalctl -u casadash -f` |

- **Update:** click **Update** in **Settings → About**, or run `install.sh` again. It does nothing if you already have the latest version. Use `--version v0.2.0` to pin a release. Installs from before v0.16 need to run `install.sh` once to get the Update button: it adds two small systemd units, `casadash-update.path` and `casadash-update.service`. The update runs as root in that separate service because the dashboard's own service is locked down and can't replace itself; it only acts on a request the dashboard writes, only installs a newer official release, and keeps database backups in `/var/lib/casadash-update/backups`. The first time, take a Proxmox snapshot of the LXC first, so you have a way back you control.
- **Change the port:** `install.sh --port 8080`.
- **Remove:** `install.sh --uninstall`, which keeps your data. Add `--purge` to delete everything.

The systemd service runs as its own `casadash` user with a strict sandbox: a read-only system, no capabilities and a syscall filter. If it fails with `226/NAMESPACE` on an old unprivileged LXC, turn on *nesting* for the container.

**Publishing binaries:** push a tag, for example `git tag v0.2.0 && git push --tags`. The `release` workflow attaches `casadash-linux-amd64`, `casadash-linux-arm64`, `install.sh`, `proxmox-lxc.sh` and `SHA256SUMS` to a GitHub release.

### Environment

| Variable | Default | |
|---|---|---|
| `CASADASH_ADDR` | `:3000` | listen address |
| `CASADASH_DATA` | `/data` (container) | SQLite database and uploads |
| `CASADASH_PROC` | `/proc` | mount the host `/proc` at `/host/proc` and set this to show host stats |
| `CASADASH_DISK` | `/` | the path whose disk usage is shown |
| `CASADASH_SECURE_COOKIE` | unset | set to `1` when served over HTTPS |

## Develop

```bash
cd web && npm install && npm run build && cd ..
go run ./cmd/casadash -data ./data/dev          # http://localhost:3000
# UI hot-reload: run `npm run dev` in web/ as well (it proxies /api to :3000)
go test ./...
```

Layout: `cmd/casadash` (main), `internal/{api,store,health,docker,hoststats,importer,plugins,builtin,agent}` (Go), `plugins/` (copies of the Light plugins that shipped inside CasaDash up to 0.7, for upgrades), `web/` (Svelte 5 + Vite, which builds into `internal/webui/dist`, embedded into the binary).

## Security notes

- Changes need a login: a bcrypt password, an HttpOnly session cookie and a custom-header CSRF guard. The guard also applies to people signed in by single sign-on or a reverse proxy. Everyone else can only do what their group's switches allow; the server checks it on every request, and API tokens never do more than the user they belong to.
- Users, their password hashes and the sign-in settings (with the single sign-on client secret) are never in backups or the diagnostics report. The client secret is never sent back to the browser.
- Docker access goes through the token-protected CasaDash agent, which only allows listing, starting, stopping and restarting containers.
- Docker agent tokens and plugin passwords or API keys stay on the server. They are never sent to the browser and are left out of backups. Visitors who aren't logged in don't see Docker host addresses either.
- You choose what visitors who aren't logged in can see: pages are private until you tick *Visible without login*, and any app or widget can be made private: then only people who edit the dashboard (and, on a user's own page, that user) see it. The server enforces this; private things are never sent to anyone else's browser. Host stats have their own switch (**Settings → Widgets → Host stats visible without login**).
- The MCP server at `/mcp` is closed until you make an API token in Settings. Tokens are shown once and stored only as a hash; they can read private pages and apps but never secrets, and they are not in backups. A token can ask for changes only if you allowed that when making it, and each change waits for your approval on the dashboard unless you chose to skip that. Revoke one and it stops working at once.
- The network scan runs only when you click *Scan network* (or approve an AI request for one): it checks common web ports on private addresses of one network, at most once a minute, and keeps the results in memory only.
- The update check on the About page asks GitHub for the latest release (number and notes) only when an admin opens that page, and sends nothing about your dashboard. Updating downloads that release from GitHub only when the admin clicks *Update*.
- Weather is off until you pick a place. Then the CasaDash server asks Open-Meteo every 15 minutes, sending only that place's coordinates; visitors see the weather but not the place.
- A fresh install shows one widget: CasaDash's release notes, an RSS feed read from GitHub every 15 minutes. Delete the widget (Settings → Widgets) if you don't want that request. Pictures in RSS cards (and other list widgets) are downloaded by the CasaDash server, only when someone who may see the widget opens it, and kept in the data folder; browsers load them from CasaDash, never from the news sites. CasaDash only downloads them from public internet addresses, unless the address is one you typed into the widget. The plugin list asks GitHub (or the repositories you added) for the catalog only when you open it.

## Disclaimer

**CasaDash is AI-coded.** Nearly all of the code, scripts and docs in this repository were written by an AI coding assistant (Anthropic's Claude, working in Claude Code). The project owner set the goals and features and made the design decisions. The AI wrote the implementation, then tested it with automated tests and by driving the UI in a browser.

What that means for you:

- **No line-by-line human review.** The code has not been independently audited. It may contain bugs, security issues, or code that looks right but behaves wrongly in edge cases. AI tools are good at plausible-looking code, which is exactly why plausible-looking code still needs checking.
- **Some parts were never run for real.** [ROADMAP.md](ROADMAP.md) lists what was tested only against mocks or not at all, such as `proxmox-lxc.sh` on a real Proxmox host.
- **Keep it on your LAN.** Don't put it on the public internet. Reach it over a VPN (WireGuard, Tailscale) or behind an authenticating reverse proxy. It has an admin password, but its login and session handling have not been security-reviewed.
- **Read the scripts.** `install.sh` and `proxmox-lxc.sh` run as root and change your system. Read them before you run them.
- **Back up.** Use **Settings → Import and backup**, and take Proxmox snapshots before updating.
- **No warranty.** You use it at your own risk.

Bug reports and reviews are very welcome: please open an issue, and attach the report from **Settings → Import and backup → Download diagnostics** (it shows versions, memory, plugin run times and errors and recent log lines, with your names, addresses and secrets left out; check it before you post it). For security problems, please use a [private security advisory](https://github.com/robogrikis/casadash/security/advisories/new) instead.

## Contributing and forks

CasaDash is free software, and forks are welcome: make it yours, then share what you build. See [CONTRIBUTING.md](CONTRIBUTING.md). AI agents working on the code should read [AGENTS.md](AGENTS.md).

## Credits

Inspired by the [CasaOS](https://github.com/IceWhaleTech/CasaOS) dashboard and by other open-source dashboards such as [Homarr](https://github.com/homarr-labs/homarr). CasaDash uses no CasaOS or Homarr code. It also reads [homepage](https://github.com/gethomepage/homepage) config files and the [Pulse](https://github.com/rcourtman/Pulse) API, and uses icons from [dashboard-icons](https://github.com/homarr-labs/dashboard-icons), [selfh.st](https://selfh.st/icons/) and [Iconify](https://iconify.design). [CREDITS.md](CREDITS.md) lists every project and license CasaDash builds on.

## License

Copyright © 2026 robogrikis and CasaDash contributors.

CasaDash is free software: you can redistribute it and/or modify it under the terms of the [GNU Affero General Public License](LICENSE), version 3 or (at your option) any later version.

In short: use it for anything, change it, and share it. If you share a modified version, including running it as a service that other people use, you must publish its source under the same license and keep the credits. That keeps CasaDash and every fork of it open source. It comes with no warranty.
