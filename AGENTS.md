# Guidance for AI coding agents

This file is for AI agents (Claude Code, Codex, Copilot, Cursor, ...) working on CasaDash or a fork of it. Humans may find it useful too. Read it before you change anything.

## What CasaDash is

A homelab dashboard configured entirely from the browser. One Go binary with an embedded Svelte UI and SQLite, plus `casadash agent`, a token-protected Docker gateway for remote Docker hosts. Users run it on their own LAN, often as root-installed services on Proxmox LXCs. Treat their machines and data with care.

## Layout

| Path | What |
|---|---|
| `cmd/casadash` | main: server, `agent` and `token` subcommands, flags/env |
| `internal/api` | HTTP API, auth, settings, uploads, backup, integrations |
| `internal/store` | SQLite (modernc, no CGO) |
| `internal/agent` | Docker agent: strict allow-list reverse proxy |
| `internal/docker` | Docker Engine API client and tile suggestions |
| `internal/builtin` | native plugins: casadash-plugins packages compiled into CasaDash (Pulse, Pi-hole, PS5) |
| `internal/plugins` | plugin manifests, settings validation, the no-code engine (fetch, feeds, templates), the WebAssembly sandbox for code plugins (`wasm.go`) |
| `plugins/` | copies of the Light plugins that shipped inside CasaDash up to 0.7, embedded only to upgrade old installs and for the fresh-install RSS widget. The plugins themselves live in casadash-plugins |
| `docs/plugins.md` | plugin design and manifest spec; `docs/plugin-review.md`: how users check a plugin; `docs/mcp.md`: connecting AI assistants |
| `internal/updater` | `casadash update-run`: the root updater that installs a newer release when the dashboard asks |
| `internal/diag` | diagnostics report helpers: recent log lines, redaction of addresses and secrets |
| `internal/health`, `hoststats`, `importer` | health pings, `/proc` stats, homepage YAML import |
| `internal/webui/dist` | built UI, embedded (only `.gitkeep` is committed) |
| `web/` | Svelte 5 (runes) + Vite + TypeScript |
| `contrib/` | `install.sh`, `proxmox-lxc.sh`, systemd units (dashboard, updater and its path unit), agent compose |

## Build and check

Run all of these before you say a change is done. CI runs the same.

```bash
cd web && npm ci && npm run check && npm run build && cd ..
gofmt -l cmd internal          # must print nothing
go vet ./... && go test ./...
bash -n contrib/install.sh && bash -n contrib/proxmox-lxc.sh
bash contrib/install.sh --print-unit | diff - contrib/casadash.service   # keep these in sync
bash contrib/install.sh --print-update-unit | diff - contrib/casadash-update.service
bash contrib/install.sh --print-update-path | diff - contrib/casadash-update.path
```

For UI changes, also run the app (`go run ./cmd/casadash -data ./data/dev`) and check it in a browser. Say what you could not test, for example scripts that need a real Proxmox host.

## Rules

**Privacy**
- Never commit `data/`. It is gitignored and may hold a user's real config, database and private hostnames.
- Never put real hostnames, public IPs, tokens or personal details in code, tests, fixtures, docs or commit messages. Use placeholders such as `192.168.1.x`, `example.com` and `0123456789abcdef-test`.

**Secrets**
- Tokens (Docker agent, plugin secret settings) stay on the server. The admin API returns them masked (`tokenMask`), `normalize()` keeps the stored value when the mask comes back, `public()` strips them, and backups leave them out. Follow the same pattern for any new secret, and add a test. The diagnostics report (`internal/api/diagnostics.go`) must also stay free of them: register new secrets and user-typed addresses with its redactor, and keep `TestDiagnosticsHidesPrivateData` passing.
- API tokens (`internal/store/tokens.go`) are shown once and stored only as a SHA-256 hash, in their own table so backups never hold them. They work only at `/mcp`. Every token can read; the `actions` scope is granted explicitly per token and lets it *ask* for changes (`internal/api/mcp_actions.go`), which run only after the logged-in admin approves them in the dashboard (`internal/api/actions.go`, approval needs the login and CSRF header, never a token). `direct` (only with `actions`) skips that approval; keep it opt-in with its warning. Every token lists every tool (clients cache the list and the permission can be edited in place), so the scope check happens on each call. Change tools must check their arguments before filing a request, describe it in plain words, and stay away from passwords, Docker hosts, tokens and settings other than the appearance (`internal/api/mcp_manage.go`). Plugins: only built-in ones or the official catalog's, and installing or uninstalling always waits for the admin (`mcpTool.Approve`), even for `direct` tokens. Secret plugin settings are never read or written through MCP, and a widget holding a secret can't have its settings changed there (so its key can't be sent elsewhere). Wallpapers set through MCP end up in a style attribute: only colours, colour-only gradients and image addresses. MCP tools may return what the admin sees but never secrets; keep `TestMCPEndToEnd`, `TestMCPActions`, `TestMCPSetup`, `TestMCPManage`, `TestTokenEdit`, `TestNetworkScan` and `TestHistory` passing, including their leak, revoked-token, approval and private-network checks.
- Never pass secrets on a command line (they show in `ps`). Use environment files with mode 0600 or stdin.

**Users, groups and sign-in** (`internal/store/users.go`, `internal/api/auth.go`, `perms.go`, `access.go`, `users.go`, `signin.go`, `oidc.go`, `cmd/casadash/user.go`)
- Every user is in one group; a group is a set of switches (`perms.go`: own_pages, edit, containers, plugins, users, system, tokens; tokens needs system). Presets Owner, Admin, Manager and User can't be changed; custom groups are made from the same switches. Every route in `server.go` names the switch it needs (`need`/`rec`/`risky`, `anyOf(...)`; `a` = the owner alone), and the handler checks the object as well (`access.go`: `editsPage`, `mayChangeWidget`, `mayPlaceWidget`, ...). Answer 404 for pages a user can't change, so nobody learns about pages they can't see.
- Exactly one owner (the admin from setup, made from the old single password on upgrade, always keeps a password). Nobody else removes, demotes or changes the owner; only the owner hands it on (`handleOwnerTransfer`, with their password) and then becomes an admin. Nobody gives out or changes more than they have (`mayAssign`, `mayManage`, `mayShapeGroup`), and people and groups with System are the owner's alone to manage, so admins can't take each other over. Owner recovery is only the `casadash user` command on the server, never an HTTP or MCP route.
- Pages: `Owner` 0 is the shared dashboard (needs edit), otherwise a user's own page (needs own_pages); `Shared` lists `u:<id>`, `g:<group>` or `all`. Only edit or system makes a page public. System sees every page (`seesAll`) and may remove users' pages. Users' own widgets are CasaDash's own kinds only (`newWidgetOwner`); plugins (install, settings, actions, suggestions) need the plugins switch.
- API tokens belong to a user (`api_tokens.user_id`) and work only while that user has tokens (and so system). Change tools are checked against the user's switches (`mcpToolPerm`) on each call and again at approval (`mayApprove`), which also needs the approver to hold the switch. Non-owners see and change only their own tokens. Deleting a user deletes their sessions, tokens, pages and widgets.
- Users without system see only their own entries in the history and undo only those, matched by user id (`history.user_id`, never the name), and their undo puts back only the parts on pages and widgets they may change (`mayUndoParts`). The bug report (`report.go`) needs a login and the CSRF header, is short and rate-limited, goes to the bell as source `reports`, and passes the message and log lines through the diagnostics redactor (`s.redactor`).
- An existing install must keep logging in unchanged: an empty name logs in the owner, `setOwnerHash` keeps the old `auth` key in step, and proxy login and single sign-on are off by default. The password login must always work, whatever the sign-in settings say. Keep `TestUpgradeLoginUnchanged` passing.
- Proxy login trusts the user-name header only from `RemoteAddr` in the owner's list (never `X-Forwarded-For`), refuses reserved headers and over-wide networks, and still needs the CSRF header for writes. Neither proxy login nor single sign-on signs in the owner or anyone with System unless the owner ticked `admins` (`strongUser`), and auto-create never puts newcomers in a group with users, system or tokens (`checkAutoCreateGroup`, checked when saving and again at each sign-in). Single sign-on ties a user to the provider's issuer and subject on first sign-in (`users.sso`) and matches on that afterwards; changing the issuer unties everyone. Single sign-on uses the code flow with PKCE, a state bound to the browser and used once, a nonce, and ID tokens verified with the provider's keys (never `none` or HMAC); it contacts only the issuer the owner typed and its discovery endpoints. Backups hold users (name, group, display name, picture), custom groups and page sharing, never password hashes, sessions, API tokens or the `signin` key; restoring never changes the owner or anyone's password, and new users come back without one. The client secret is masked (`admin()`, mask keeps the stored value) and registered with the diagnostics redactor along with user names and display names. Keep `TestProxyAuth`, `TestOIDC`, `TestRoleEscalation`, `TestAdminsLeaveAdminsAlone`, `TestPagePrivacy`, `TestPrivateForEditors`, `TestWidgetOrderRights`, `TestHistoryByUserID`, `TestUndoOnlyOwnParts`, `TestPluginAdminOnly`, `TestMCPTokenLimits`, `TestReport`, `TestBackupUsers` and `TestUserResetOwner` passing, including every refusal.

**Change history** (`internal/api/history.go`, `internal/store/history.go`)
- Admin endpoints that change pages, groups, tiles, widgets or the appearance are registered with `rec`/`risky` in `server.go`, and approved MCP requests go through `trackPlan`, so every change lands in the history. A new endpoint or MCP tool that changes the dashboard must do the same; a new kind of dashboard data needs a place in `snapshot` and `applyEntities`.
- Snapshots and history never hold secrets (`historyWidget` strips secret plugin settings) and are not in backups or the diagnostics report. Undo never overwrites a later change silently: it refuses and names it unless the admin asks to undo both. Keep `TestHistory` passing.

**Notifications** (`internal/api/notify.go`, `internal/store/notifications.go`)
- The bell and its API are admin-only. Push destinations hold their address and token as secrets: masked in `admin()` (a mask sent back keeps the stored value), emptied in `public()`, in backups (`stripped()`) and registered with the diagnostics redactor. Error messages from pushes must not include the address. Keep `TestNotify` passing.
- A new source gets its own Bell/Push switch in `NotifySettings` and the Notifications tab, and stays off by default if it makes CasaDash contact anything new.

**Security model**
- Every state-changing request needs a login and the `X-CasaDash: 1` header (CSRF guard). Keep it that way for new endpoints.
- Visitors (not logged in) get only what `viewFor` in `internal/api/pages.go` allows: public pages, apps that aren't private, and widgets that aren't private and are shown on a public page. Signed-in users without Edit or Plugins get no private apps or widgets either, except on their own pages and their own widgets. Every public endpoint that returns dashboard data (state, health, widget data and UI, host stats) must filter through it; keep `TestVisitorSeesOnlyPublic` passing. New pages start private.
- The only outgoing requests CasaDash makes on its own initiative besides health checks and plugins are the release check on the About page (admin only, when opened, at most every 12 hours; also every 12 hours in the background only if the admin turned on release notifications, which then reads the official plugin catalog too), notifications pushed to the Discord or webhook addresses the admin typed (`internal/api/notify.go`), the plugin catalogs (admin only, when the plugin list is opened or an MCP token asks for `plugin_catalog` or `install_plugin`, cached 10 minutes), the weather (only when the admin turned it on and picked a place: Open-Meteo, every 15 minutes, coordinates only; the place is never sent to visitors), the update download (`casadash update-run`, run by the root updater only after the admin clicks Update: the official release and its `SHA256SUMS`), the network scan (`internal/api/lanscan.go`: only when the admin clicks Scan or approves an MCP request; private IPv4 only, at most a /24 per network, common web ports, one at a time and at most one a minute, results in memory only), single sign-on (`internal/api/oidc.go`: only when the owner turned it on, to the issuer the owner typed and the endpoints its discovery document names, when the owner saves the settings or someone signs in), the Releases widget (`internal/releases`, `internal/api/releases.go`: only for projects someone with Edit or Plugins put in a Releases widget, to api.github.com, the Forgejo / Gitea server typed for a project (default codeberg.org), hub.docker.com and ghcr.io; one shared fetch per repository, kept 6 hours, conditional requests, and it stops asking a host that rate-limits until the time it names; when someone looks at the widget, and in the background only if the admin turned on its notification), and icons by name (`/api/icon/{name}`: fetched once from the dashboard-icons, selfh.st and Iconify addresses built in `iconSource`, then kept in `data/icons`; visitors can only load icons the dashboard uses). Browsers load named icons from CasaDash, never from the icon sites. The fresh-install RSS widget is an ordinary plugin widget the user can delete. Don't add telemetry or other phone-home calls.
- CasaDash's own widgets (`internal/api/builtin.go`: Links, Notes, Embed) fetch nothing on the server and hold no secrets. The Releases widget (`internal/api/releases.go`) is the exception: it reads public release lists through the shared cache in `internal/releases` (same-host redirects only), may hold a GitHub token as a secret setting, and only people with Edit or Plugins add it (never a user's own widget). Visitors get only the latest versions (no installed versions, statuses or error details); "viewed" is per user (`release_views`, its own table, deleted with the user, not in backups); release notes reach the browser as text and are rendered only through `web/src/lib/markdown.ts`. Keep `TestReleasesWidget`, `TestReleasesMerge`, `TestMCPReleases`, `TestReleasesNotify` and the `internal/releases` tests passing. Links and the embed address must be http(s); notes are rendered only through `web/src/lib/markdown.ts` (escaped first). The embed iframe never gets `allow-top-navigation`, never shows CasaDash's own origin (scripts plus same-origin would leave the sandbox), and loads in the viewer's browser; keep `TestLinksWidget` and `TestNotesAndEmbed` passing.
- Custom tile CSS (`internal/api/tilecss.go`, per tile and the dashboard's tile style that themes carry) reaches visitors' browsers, so every way in (API, backups, themes, MCP) goes through `cleanTileCSS`: allowed selectors only (all start with `&`, the tile), no @-rules, no functions outside the colour/gradient/maths/transform list (never `url()` or `image-set()`), no `position`/`z-index`/insets, no `\`, `<`, `>` or `&` in values. The browser puts it in a `<style>` element as text and applies it only outside edit mode. Keep `TestCleanTileCSS`, `TestTileCSS` and `TestTheme` passing. Theme files are checked like typed settings and never carry media-library files.
- The service worker (`web/public/sw.js`) only serves the offline page for top-level page loads that fail. Never let it cache or answer API calls, uploads or anything a visitor might not be allowed to see.
- Uploads are type-sniffed from their content, never trusted by name. Videos are accepted only as wallpapers, and MP4/MOV lose their sound track on upload (`internal/media`, no re-encoding). The media library only lists and deletes files in the uploads folder (names checked against `uploadName`), and refuses to delete files still in use; never let it reach other paths.
- Plugins run on the server only. A plugin may contact only its `permissions.hosts` and hosts the user typed into its `url` settings (also after redirects); secret settings are masked, never sent to browsers, and stripped from backups; rendered links must be http(s). Keep these guarantees, with tests, when changing `internal/plugins` or `internal/api/plugins.go`.
- Code plugins (WebAssembly) run in wazero with no file system, environment or network of their own, capped memory and time, at most 16 fetches per run, secret values scrubbed from output and logs, and a SHA-256 check of the downloaded module. Don't add host functions casually: each one is new reach for untrusted code. The ABI is documented in `docs/plugins.md`; change it only with a new ABI version.
- Native plugins (`internal/builtin`) run without the sandbox, so only add one after reading its code, and only from casadash-plugins at a pinned version in `go.mod`. They must use `in.Fetch`/`in.GetJSON`/`in.LAN`/`in.Log` so their requests and logs still go through CasaDash's host and LAN rules and secret scrubbing. Never let anything downloaded run natively: `Manifest.Native` is never read from JSON.
- LAN access (`internal/plugins/lan.go`) is for native plugins with `permissions.lan` that the admin granted at install, only on private addresses the user typed or that answered DDP for that widget, with per-run limits. Never give plugins raw sockets, and keep the refusal tests in `lan_test.go` passing. Plugin suggestions and state are admin-only: visitors never get them (`TestPluginSuggestions`).
- A plugin's own UI (`ui.html`) is served with a strict CSP (`sandbox allow-scripts`, no network, no external files) and shown in an `<iframe sandbox="allow-scripts">`. The parent page accepts only the `casadash:*` messages in `docs/plugins.md`: links must be http(s), actions must be declared in the manifest. Never add `allow-same-origin` or loosen the CSP. Plugin actions are admin-only, need the CSRF header, and the UI always asks for confirmation first.
- New plugins go in the casadash-plugins repository (`plugins/<id>/`), with a README that explains setup in plain words; CasaDash ships with none installed. Only native ones touch this repository (`internal/builtin`, pinned in `go.mod`). Plugins from other repositories or links are "not verified" and the UI must ask before installing them; never let another repository offer native code. Update the spec in `docs/plugins.md` when the manifest or catalog format changes.
- Light plugin actions send only their declared `request`, built from settings (never fetched data), to allowed hosts. Widget actions are rate-limited per widget (`actionsPerMinute`); keep the limit and its test.
- The Docker agent allows exactly: `GET /_ping`, `GET /containers/json`, `POST /containers/{id}/start|stop|restart`. Don't widen it casually: anything that can create, exec, mount or delete is root on the host. Any change needs tests proving that denied calls never reach Docker.
- The systemd units are sandboxed. Don't loosen them without a reason written in a comment.
- Updating from the dashboard (`internal/updater`, `internal/api/update.go`): the sandboxed service only writes a request file into its data folder; `casadash-update.path` starts the root `casadash-update.service`, which runs `casadash update-run`. Keep it that way: never give the main service a way to run anything as root. The updater accepts only a version newer than the installed one, downloads only from the official release and checks it against `SHA256SUMS`, reads the request without following links, backs up the database and keeps the old binary before replacing it, and rolls back by itself if the new version doesn't answer. Keep `TestUpdate` and `TestUpdateAPI` passing.
- Scripts that run as root must stay readable, show what they will do, and ask before destructive steps.

**Code**
- Keep it small: no CGO, a single static binary, no runtime Node. Prefer the standard library. Every new dependency needs a reason and an AGPL-compatible license, and goes into [CREDITS.md](CREDITS.md).
- Go: `gofmt`, wrap errors with context, tests next to the code (`*_test.go`), fakes and `httptest` rather than real services.
- Svelte 5 runes (`$state`, `$derived`, `$effect`). All user settings are edited in the GUI, so a new option needs a UI control, backend validation in `normalize()`, and a default.
- Keep `README.md`, `ROADMAP.md` and the in-app help in step with behaviour changes.

**Licensing**
- CasaDash is AGPL-3.0-or-later. Don't copy code from projects with incompatible or unclear licenses. Being inspired by a design is fine; copying source is not. CasaOS is credited as inspiration only.
- Credit everything you bring in, in `CREDITS.md`.

**Git**
- Don't commit, push, tag or publish unless the human asks. Check that `data/` and secrets are not staged.
- Say in commits or PRs that the change was AI-assisted.

## Talking to users

Many users are homelabbers, not developers. Explain what changed and what they need to do in plain words, give commands they can copy, and be honest about what was not tested.
