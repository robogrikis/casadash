# Roadmap

## Where things stand: v0.2.x, early testing

CasaDash works, but it has only been tested in one homelab. Expect rough edges and breaking changes before v1.0.

**Done (v0.2):** apps and groups edited in the GUI with drag & drop, icon picker, wallpaper and theme, health checks, host stats, a Pulse widget (resources and alerts), Docker control through the token-protected CasaDash agent (several hosts), time zone and date/time formats, video wallpapers, homepage YAML import, JSON backup, admin login, Docker image, LXC install script and Proxmox one-command LXC creation.

**Needs testing on real hardware**, so please report what breaks:

- [ ] `proxmox-lxc.sh` on a real Proxmox VE 8 host (only tested against mocked `pct`/`pveam`)
- [ ] the systemd sandbox inside an unprivileged LXC (look for `226/NAMESPACE`)
- [ ] the Pulse widget against a real Pulse instance (built for the `resources` + `activeAlerts` format; older `nodes`/`vms`/`containers` responses are also read)
- [ ] the CasaDash agent on real Docker hosts (compose and `install.sh --agent`)
- [ ] the Docker image (`ghcr.io/robogrikis/casadash`) running as a compose stack (e.g. in Dockge or Portainer)
- [ ] behind Nginx Proxy Manager over HTTPS (`CASADASH_SECURE_COOKIE=1`)
- [ ] mobile layout and Safari

## Planned / ideas

These are directions, not promises. The order is a rough priority.

### 1. Integrations and plugins

Let other self-hosted services feed live data into tiles and widgets: Pi-hole blocked %, Jellyfin "now playing", Sonarr/Radarr queues, qBittorrent speeds, Immich stats, Uptime Kuma, Syncthing, Nginx Proxy Manager.

The plan, in stages:

1. **Built-in integrations behind one Go interface.** Each integration has a settings form (generated from a schema, so it's still all GUI), a poll interval and a small widget. The backend proxies every call, so API keys never reach the browser.
2. **A "widget endpoint" spec** so anything can plug in without changing CasaDash. A service or script serves JSON like `{title, items: [{label, value, status}]}` and CasaDash renders it. That's enough for most homelab scripts.
3. **Real plugins, maybe.** Sandboxed WASM or JS plugins can bring their own UI. This only happens if stages 1–2 aren't enough, because a plugin runtime adds a lot of attack surface.

### 2. AI and MCP

- **MCP server built into CasaDash.** It would expose the homelab to AI assistants (Claude Desktop, Claude Code and other MCP clients) through tools such as `list_apps`, `app_status`, `proxmox_overview`, `docker_containers`, `add_app` and `restart_container`. It would use per-client API tokens, be read-only by default, and require explicit confirmation for anything that changes state.
- **Assistant panel in the dashboard.** A chat box that uses the same tools, for questions like *"why is Jellyfin red?"* or *"what's using all the RAM on pve?"*. You'd choose the model: Claude via an API key, or a local model (Ollama) for fully offline use.
- **AI-assisted setup.** It would scan Docker hosts and the LAN, then propose groups, names, icons and health-check URLs that you accept or reject in one click.

### 3. Everything else

- API tokens for automation (needed by the MCP server)
- SSO through OIDC (Authentik, Authelia), and several users with viewer and editor roles
- several pages or dashboards, and per-group layouts (list or compact)
- uptime history and response-time sparklines on tiles
- down/up notifications (ntfy, Gotify, Discord)
- direct Proxmox API support as an alternative to Pulse
- PWA (install to phone home screen), translations
- per-tile custom CSS and themes shareable as files
