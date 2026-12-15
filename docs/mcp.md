# Ask an AI assistant about your homelab (MCP)

CasaDash has a built-in, read-only [MCP](https://modelcontextprotocol.io) server. MCP is the way AI assistants such as Claude Code and Claude Desktop use outside tools. Connect one to CasaDash and you can ask things like:

- *"Which of my apps are down, and since when?"*
- *"What's running on the nas Docker host, and which containers aren't healthy?"*
- *"Is there anything CasaDash found that isn't on my dashboard yet?"*
- *"What does my Pi-hole widget say right now?"*

The assistant can only **read**. It can't add apps, restart containers or change settings, and it never sees passwords, Docker agent tokens or plugin API keys.

## 1. Make a token

1. In CasaDash open **Settings → API tokens**.
2. Give the token a name (for example *Claude Code on my laptop*), pick when it expires, and click **Create**.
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

## Keep the token safe

- Anyone with the token can read your whole dashboard, including private pages. Claude Code and Claude Desktop store it in plain text in their settings files, so treat those like passwords.
- On plain `http://` the token travels unencrypted. That's fine on your own home network; over the internet, put CasaDash behind HTTPS (a reverse proxy such as Nginx Proxy Manager) or a VPN.
- Revoke a token in **Settings → API tokens** and it stops working immediately.
- Tokens are never in backups or the diagnostics report. After restoring a backup on a new machine, make new tokens.

## Coming later

The [roadmap](../ROADMAP.md) plans *MCP actions with confirmation* next, such as adding an app or restarting a container, which you would approve in CasaDash before they happen. Tokens will then get an extra permission for that; the tokens you make now stay read-only.
