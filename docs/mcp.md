# Ask an AI assistant about your homelab (MCP)

CasaDash has a built-in [MCP](https://modelcontextprotocol.io) server. MCP is the way AI assistants such as Claude Code and Claude Desktop use outside tools. Connect one to CasaDash and you can ask things like:

- *"Which of my apps are down, and since when?"*
- *"What's running on the nas Docker host, and which containers aren't healthy?"*
- *"Is there anything CasaDash found that isn't on my dashboard yet?"*
- *"What does my Pi-hole widget say right now?"*

By default the assistant can only **read**. You can give a token permission to **ask for changes** too: add, edit or remove apps, add or dismiss detected apps, and start, stop or restart containers. Each change then waits on your dashboard until you approve it (see [Changes need your OK](#changes-need-your-ok)). The assistant never sees passwords, Docker agent tokens or plugin API keys, and it can't change settings, plugins or tokens.

## 1. Make a token

1. In CasaDash open **Settings → API tokens**.
2. Give the token a name (for example *Claude Code on my laptop*), pick when it expires and what it may do, and click **Create**:
   - **only read**: the assistant can look, nothing more.
   - **ask for changes (you approve here)**: the assistant can ask for changes; each one waits for you on the dashboard.
   - **change things without asking you**: changes run straight away (see the warning below).
3. Copy the token now. CasaDash shows it **only once** and keeps just a fingerprint (hash) of it. If you lose it, revoke it and make a new one.

Make one token per program or computer, so you can revoke one without breaking the others. The list shows when each token was last used.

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
| `list_apps` | Your pages, their groups and apps: name, link, description, whether the app is private and has a health check. Optional: one `page`. |
| `app_status` | Health-check results: up or down, HTTP status, response time, the error, when it was checked. Optional: `app` (part of a name, or an id). |
| `docker_containers` | Containers on your Docker hosts: name, image, state, status, compose stack, ports. Optional: one `host`. |
| `list_widgets` | Your plugin widgets: id, plugin, title, whether shown or private, and where they are placed. |
| `widget_data` | What one widget currently shows (by its id or title). |
| `detected_apps` | Apps CasaDash found (Docker ports, plugin suggestions) that aren't on your dashboard yet. |
| `host_stats` | CPU, memory, disk and uptime of the CasaDash machine (only if the host widget is on). |

A token sees what you see when you're logged in, **private pages and apps included**, but never secrets. Each question to the assistant may make CasaDash refresh a widget or ask your Docker hosts for their containers, just like opening the dashboard does.

## Changes need your OK

A token that may **ask for changes** gets these extra tools:

| Tool | What it asks for |
|---|---|
| `add_app` | Add an app (name, link, icon, description, health check, private) to one of your groups. |
| `update_app` | Change an app, or move it to another group. Only the fields it names change. |
| `remove_app` | Remove an app. |
| `add_detected_app` | Add one of the detected apps to a group, with the name, link and icon CasaDash found. |
| `dismiss_detected_app` | Hide a detected app (bring them all back in the Detected apps panel). |
| `container_action` | Start, stop or restart a container on one of your Docker hosts. |
| `action_status` | Check what happened to a request. |

Nothing changes when the assistant asks. CasaDash shows a card in the corner of your dashboard, for example *"Claude Code asks to: Restart container "sonarr" (linuxserver/sonarr, now running) on Docker host "nas""*. Click **Details** to see exactly what it would do, then **Approve** or **Reject**. You need to be logged in to see the cards. The assistant can't approve its own requests: that takes your login in the browser, not a token.

The assistant waits up to 45 seconds for your answer, then tells you the request is waiting. Approve it whenever you like and ask the assistant to check again. A request nobody approves expires after 10 minutes. Requests are kept only in memory, so a restart of CasaDash drops the ones still waiting.

**Without asking you.** If you pick *change things without asking you*, changes run at once. The only check left is your AI app's own "allow this tool?" prompt, and most apps let you switch that to "always allow". Use it only for an assistant you watch, and prefer the approval cards otherwise.

The assistant can't touch settings, passwords, plugins, Docker hosts or tokens, and it can't do anything to a container except start, stop and restart it.

## Keep the token safe

- Anyone with the token can read your whole dashboard, including private pages, and, if it may ask for changes, send you requests. Claude Code and Claude Desktop store it in plain text in their settings files, so treat those like passwords.
- On plain `http://` the token travels unencrypted. That's fine on your own home network; over the internet, put CasaDash behind HTTPS (a reverse proxy such as Nginx Proxy Manager) or a VPN.
- Revoke a token in **Settings → API tokens** and it stops working immediately.
- Tokens are never in backups or the diagnostics report. After restoring a backup on a new machine, make new tokens.

## Coming later

The [roadmap](../ROADMAP.md) plans *AI-assisted setup* next: CasaDash would scan your Docker hosts and network and propose groups, names, icons and health checks that you accept or reject in one click.
