# Ask an AI assistant about your homelab (MCP)

CasaDash has a built-in [MCP](https://modelcontextprotocol.io) server. MCP is the way AI assistants such as Claude Code and Claude Desktop use outside tools. Connect one to CasaDash and you can ask things like:

- *"Which of my apps are down, and since when?"*
- *"What's running on the nas Docker host, and which containers aren't healthy?"*
- *"Is there anything CasaDash found that isn't on my dashboard yet?"*
- *"What does my Pi-hole widget say right now?"*
- *"Set up my dashboard: sort everything you find into groups with icons."* (see [Let the assistant set up your dashboard](#let-the-assistant-set-up-your-dashboard))

By default the assistant can only **read**. You can give a token permission to **ask for changes** too: add, edit or remove apps and groups, propose a whole dashboard setup, add or dismiss detected apps, scan your network, and start, stop or restart containers. Each change then waits on your dashboard until you approve it (see [Changes need your OK](#changes-need-your-ok)). The assistant never sees passwords, Docker agent tokens or plugin API keys, and it can't change settings, plugins or tokens.

## 1. Make a token

1. In CasaDash open **Settings → API tokens**.
2. Give the token a name (for example *Claude Code on my laptop*), pick when it expires and what it may do, and click **Create**:
   - **only read**: the assistant can look, nothing more.
   - **ask for changes (you approve here)**: the assistant can ask for changes; each one waits for you on the dashboard.
   - **change things without asking you**: changes run straight away (see the warning below).
3. Copy the token now. CasaDash shows it **only once** and keeps just a fingerprint (hash) of it. If you lose it, revoke it and make a new one.

A token belongs to the CasaDash user who made it and never does more than that user may (only users whose group has the *API tokens* switch, which needs *System*, can make one). If an admin takes a switch away from that user, their tokens lose it at once; if the user loses *API tokens* or is removed, their tokens stop working. The owner sees everyone's tokens; everyone else only their own.

Make one token per program or computer, so you can revoke one without breaking the others. The list shows when each token was last used.

**Change a token later** with its **Edit** button: its name, what it may do, and when it expires (or make it never expire). The token itself stays the same, so your AI app keeps working without being connected again; the change counts from its next request.

Until you make a token, the MCP server lets nobody in.

## 2. Connect Claude Code

Run this on the computer where you use Claude Code. The Settings page shows it with your address and token already filled in:

```bash
claude mcp add --transport http casadash http://192.168.1.x:3000/mcp --header "Authorization: Bearer cdt_0123456789abcdef-test"
```

Replace `192.168.1.x:3000` with the address you open CasaDash at, and the token with yours. Add `--scope user` to use CasaDash in all your projects, not just the folder you're in.

Check it with `claude mcp list` (CasaDash should show as connected), or type `/mcp` inside Claude Code. Then just ask.

## 3. Connect Claude Desktop

Claude Desktop's *custom connectors* are reached from Anthropic's servers, so they can't see an address on your home network. Instead, let Claude Desktop start a small local bridge, [`mcp-remote`](https://www.npmjs.com/package/mcp-remote) (needs [Node.js](https://nodejs.org)), that forwards to CasaDash.

Open **Settings → Developer → Edit config** in Claude Desktop and add CasaDash to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "casadash": {
      "command": "npx",
      "args": ["-y", "mcp-remote", "http://192.168.1.x:3000/mcp", "--allow-http", "--header", "Authorization:${CASADASH_AUTH}"],
      "env": { "CASADASH_AUTH": "Bearer cdt_0123456789abcdef-test" }
    }
  }
}
```

Restart Claude Desktop. `--allow-http` is needed when CasaDash is on plain `http://`; leave it out if you reach CasaDash over `https://`. `mcp-remote` is a third-party tool, not part of CasaDash or Claude.

Other MCP clients work the same way: the server is at `/mcp` (Streamable HTTP transport) and wants the header `Authorization: Bearer <token>`.

## What the assistant can see

| Tool | What it returns |
|---|---|
| `list_apps` | Your pages, their groups and apps: name, link, description, whether the app is private and has a health check, and the address that check uses when it isn't the link; for users' own pages, whose they are, and who each page is shared with; a page's phone version (`phoneVersion`/`phoneOf`, apps hidden there marked `hiddenOnPhone`). Optional: one `page`. |
| `app_status` | Health-check results: up or down, HTTP status, response time, the error, when it was checked. Optional: `app` (part of a name, or an id). |
| `docker_containers` | Containers on your Docker hosts: name, image, state, status, compose stack, ports. Optional: one `host`. |
| `list_widgets` | Your plugin widgets: id, plugin, title, whether shown or private, whose they are (users' own widgets), how untitled notes start, and where they are placed. |
| `list_connections` | The connections (services widgets share: a Pi-hole, a Sonarr, a GitHub token): name, kind, addresses, linked app, which secrets are set (never their values), the plugins that can use each and the widgets that do. Needs a token whose user manages plugins. |
| `widget_data` | What one widget currently shows (by its id or title). |
| `detected_apps` | Apps CasaDash found (Docker ports with image and compose stack, plugin suggestions, network scan results) that aren't on your dashboard yet. |
| `releases` | What has new releases: the projects in Releases widgets with their latest version, release date, the installed version (if known) and whether it is new for the token's user. `new_only` lists just the new ones. |
| `host_stats` | CPU, memory, disk and uptime of the CasaDash machine (only if the host widget is on). |
| `find_icon` | Icon names from the dashboard-icons collection that match an app, e.g. *jellyfin*. |
| `network_scan_status` | Whether a network scan is running and what the last one found. |
| `list_history` | Recent changes to the dashboard: who made them, what changed, and whether they can still be undone. |
| `get_appearance` | Title, theme, accent colour, wallpaper, blur and dim, tile size, clock, greeting and logo, with suggested colours and gradients; `pages` lists the pages with settings of their own. |
| `list_media` | Images and videos in the media library, and where each is used. |
| `list_plugins` | Installed plugins: version, kind, whether verified, what they may contact, their settings (secret ones only as "set by you") and how many widgets each has. |
| `plugin_catalog` | Plugins the assistant may install: the ones built into CasaDash and the official casadash-plugins catalog (read from GitHub, cached 10 minutes). |

A token sees what you see when you're logged in, **private pages and apps included**, but never secrets. Each question to the assistant may make CasaDash refresh a widget or ask your Docker hosts for their containers, just like opening the dashboard does.

## Changes need your OK

Every token lists these tools, so your AI app doesn't need to be connected again when you change a token's permission. A read-only token gets a polite "this token may only read" when it tries one.

| Tool | What it asks for |
|---|---|
| `add_app` | Add an app (name, link, icon, description, health check and its own address, private, hide while down) to one of your groups. |
| `update_app` | Change an app, or move it to another group. Only the fields it names change; `css` is the tile's custom CSS (checked like in the app editor: only that tile, no `url()`, `@` rules or `position`). |
| `remove_app` | Remove an app. |
| `add_detected_app` | Add one of the detected apps to a group, with the name, link and icon CasaDash found. |
| `dismiss_detected_app` | Hide a detected app (bring them all back in the Detected apps panel). |
| `container_action` | Start, stop or restart a container on one of your Docker hosts. |
| `create_group` | Create an empty group on a page. |
| `propose_setup` | Propose many groups and apps at once, for you to review and tick off (see below). |
| `scan_network` | Look for web pages on your network (see below). |
| `create_page`, `update_page`, `delete_page`, `reorder_pages` | Make a page (private unless it says public), rename it, make it public or private, show or hide its side column, delete it with its groups and apps, or change the order (the first page is home). |
| `update_group`, `delete_group`, `reorder_groups` | Rename a group, change its layout (`tiles`, `list` or `compact`), move it to another page, delete it with its apps, or change the order of a page's groups. |
| `reorder_apps` | Change the order of the apps in a group. |
| `set_appearance` | Change the title, theme, accent colour, wallpaper (image, colour or gradient), blur, dim, tile size, clock, greeting or logo, or the tile style (`tileCss`, custom CSS for every tile; not per page). With `page`, only that page's own look (plus whether the weather, search bar and host stats show there); `reset` puts settings of that page back to the default. |
| `upload_image` | Upload an image (up to 5 MB) to the media library, and use it as the wallpaper, the logo or an app's icon. |
| `install_plugin`, `uninstall_plugin` | Install a plugin built into CasaDash or from the official catalog, or uninstall one with its widgets. **Always waits for your approval**, even for a token that may change things without asking. |
| `add_widget`, `update_widget`, `remove_widget`, `reorder_widgets` | Add a widget of an installed plugin, change its title or settings, show or hide it, place it in a group or back in the side column, remove it, or order the side column. CasaDash's own widgets are always there: **Links** (plugin `links`, settings `{"links": [{"name", "url", "icon"}]}`, http(s) only), **Notes** (`notes`, `{"text": "Markdown"}`) **Embed** (`embed`, `{"url", "height", "scripts"}`) and **Releases** (`releases`, `{"projects": [{"provider": "github", "repo": "owner/name", "installed"}]}`; providers `github`, `forgejo` with `base`, `dockerhub`, `ghcr`). |
| `undo_change` | Undo a change from the history (with `withLater`, also later changes to the same things). |
| `action_status` | Check what happened to a request. |

Nothing changes when the assistant asks. CasaDash shows a card in the corner of your dashboard, for example *"Claude Code asks to: Restart container "sonarr" (linuxserver/sonarr, now running) on Docker host "nas""*. Click **Details** to see exactly what it would do, then **Approve** or **Reject**. You need to be logged in as an admin (the *System* switch) to see the cards, and to hold the switch the request needs, for example *Docker containers* to approve a restart. The assistant can't approve its own requests: that takes your login in the browser, not a token. The request also lands in the bell, and with *Push* ticked in **Settings → Notifications** it reaches your phone through Discord or a webhook, so you know when an assistant is waiting for you.

The assistant gets an answer straight away: the request is waiting, with an id. Approve it whenever you like; the assistant follows it with `action_status`. A request nobody approves expires after 10 minutes. Requests are kept only in memory, so a restart of CasaDash drops the ones still waiting.

**Without asking you.** If you pick *change things without asking you*, changes run at once. The only check left is your AI app's own "allow this tool?" prompt, and most apps let you switch that to "always allow". Use it only for an assistant you watch, and prefer the approval cards otherwise.

The assistant can't touch your password, Docker hosts, tokens, backups or other settings than the appearance, and it can't do anything to a container except start, stop and restart it.

**Plugins and secrets.** The assistant can only install plugins that are built into CasaDash or come from the official casadash-plugins repository; plugins from anywhere else are installed by you in **Settings → Plugins and connections**. The approval card says what the plugin may contact. Secret settings (API keys, passwords) are never shown to the assistant and it can't set them: a plugin that needs one is set up by you. Once a widget holds a secret, its settings can only be changed by you, so an assistant can't point it, and the key, at another address.

## Let the assistant set up your dashboard

The assistant can sort what CasaDash found into a tidy dashboard for you: groups by purpose (Media, Network, Smart home, ...), short names, descriptions, icons and health checks. You review everything at once before anything changes.

1. Use a token that may **ask for changes**.
2. In Claude Code, type `/mcp__casadash__setup_dashboard` (CasaDash's ready-made prompt; other apps list it under prompts), or simply ask *"Set up my CasaDash dashboard"*. You can add a focus, e.g. *only the media server*.
3. The assistant looks at your apps, the detected apps and your containers, may offer a network scan, picks icons with `find_icon`, shows you the plan, and files it as one proposal.
4. A card on your dashboard lists the proposed groups and apps with a tick box each. Apps already on your dashboard are unticked. Untick what you don't want and click **Add … selected**, or **Reject**.

Existing groups with the same name are reused; the others are created. Nothing is removed or changed: a proposal only adds.

## Network scan

CasaDash can look for web pages on its own network: routers, NAS boxes, printers and other things that don't run in Docker. Click **Scan network** in the *Detected apps* panel (the box button in the header), or let the assistant ask for one with `scan_network` (it waits for your approval like any change).

- It checks common web ports (80, 443, 8080, 8443, 3000, 5000, 9000 and a few more) on the private addresses of CasaDash's own network, at most one /24 (256 addresses) per network, one scan at a time and at most one a minute. It takes up to a minute and a half.
- Whatever answers as a web page shows up in *Detected apps*, named by its page title. Things already on your dashboard or offered by Docker are left out, and you can dismiss the rest like any detected app.
- If CasaDash runs in Docker without host networking, it only sees its container network: tick **Scan another network** and type yours, e.g. `192.168.1.0/24`. Only private networks are accepted.
- The scan never runs on its own, and its results are kept in memory only (gone after a restart).

## Taking changes back

Everything an assistant changes is recorded in **Settings → History** under the token's name, one entry per request, like your own changes. **Undo** takes one back; if a later change touched the same things, CasaDash names it and offers to undo both. Before a whole setup proposal or a deletion, CasaDash also takes a restore point you can go back to. Restarting or stopping a container is listed too, but can't be undone from there.

## Keep the token safe

- Anyone with the token can read your whole dashboard, including private pages, and, if it may ask for changes, send you requests. Claude Code and Claude Desktop store it in plain text in their settings files, so treat those like passwords.
- On plain `http://` the token travels unencrypted. That's fine on your own home network; over the internet, put CasaDash behind HTTPS (a reverse proxy such as Nginx Proxy Manager) or a VPN.
- Revoke a token in **Settings → API tokens** and it stops working immediately.
- Tokens are never in backups or the diagnostics report. After restoring a backup on a new machine, make new tokens.

## What's next

See the [roadmap](../ROADMAP.md) for what's planned.
