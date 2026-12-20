# Checking a plugin before you trust it

Plugins for CasaDash can come from anyone. This page explains what CasaDash already protects you from, what it can't, and how to check a plugin yourself or with an AI assistant before you install it.

## Three kinds, three levels of trust

| Kind | Where it comes from | What protects you |
|---|---|---|
| **Light** (RSS, Jellyfin, Radarr, ...) | a `manifest.json` from a repository or a link | it has no code: it can only fetch from allowed addresses, show the result, and send the requests it declares when you press a button |
| **Sandboxed** (your own, or other people's) | a `manifest.json` + `.wasm` from a repository or a link | the WebAssembly sandbox |
| **Native** (Pulse, Pi-hole, PS5, Karakeep) | built into CasaDash from casadash-plugins | it was reviewed before it was added; you trust it as much as CasaDash itself |

Nothing you download ever runs outside the sandbox. Native plugins only arrive with a CasaDash update.

## Verified and not verified

Plugins from [casadash-plugins](https://github.com/robogrikis/casadash-plugins), the official repository, are **verified**: the CasaDash project checked them before publishing. You can add other people's repositories in **Settings → Plugins and connections → Repositories**, or install from a link. Those plugins are **not verified**: nobody from CasaDash has looked at them. They may break when CasaDash changes, stop working, or misbehave within the limits below. CasaDash asks before installing one. Use the checklist on this page first.

## What CasaDash already prevents

For every plugin, whatever its author wants:

- It runs on the server. It can't run scripts in your dashboard page or read your login.
- It can only contact the addresses **you typed into its settings** and the hosts listed in its manifest under `permissions.hosts`. Redirects to other hosts are refused.
- Your passwords and API keys (`secret` settings) are never sent to browsers, never in backups, and replaced by `••••` if the plugin tries to show or log them.
- Links it shows must be `http(s)`.
- Sandboxed plugins: no files, no environment, no network of their own, at most 16 requests, 256 MB of memory and 30 seconds per run.
- A plugin's own UI runs in a locked frame: no network, no access to CasaDash, it only sees the data the plugin returned.
- Actions (buttons like *Pause*) only run when you, the admin, press them and confirm, at most 10 times a minute per widget.
- Only native plugins can search your local network (`permissions.lan`, e.g. the PS5 plugin), and only after you said yes when installing. Even then CasaDash does the searching: device discovery, port checks and page titles, on private addresses only (the device it found or the address you typed), with a limit per run. A downloaded plugin that asks for `lan` is refused.
- Apps a plugin suggests are only suggestions: nothing is added to your dashboard until you press **+**, and you can rename it before saving.

## What CasaDash can't prevent

These are the things worth checking:

1. **Whatever your API key allows, the plugin can do.** A plugin gets your key to talk to your app. If the key can delete things (a Radarr or Pi-hole admin key can), a bad plugin could delete things too, in any refresh, not only when you press a button. **Use read-only keys or tokens when the app offers them** (Pulse: `monitoring:read`; Immich: only `server.statistics`).
2. **Extra hosts in `permissions.hosts`.** Your key may be sent to any host the plugin is allowed to contact. An RSS plugin needs no extra host; a GitHub plugin needs `api.github.com`. A plugin for your Pi-hole that also asks for `some-server.example.com` could send your Pi-hole password there. **Any host you can't explain is a reason not to install.**
3. **Wrong or misleading information.** A plugin decides what it shows. It could hide alerts or link to a look-alike login page. Links open in a new tab: check the address before you type a password there.
4. **Heavy plugins.** Limits stop runaway code, but a plugin can still be slow or use a lot of memory within them, which matters on a small LXC.
5. **Updates.** *Update to x* installs whatever the author published. The checksum only proves the file wasn't changed on the way, not that it's harmless. Check again when a plugin you rely on gets a big update.

## Quick checklist

Open the plugin's `manifest.json` (CasaDash shows the README; the manifest is next to it at the install URL) and check:

- [ ] `permissions.hosts`: empty, or only hosts the plugin obviously needs.
- [ ] `permissions.lan` (native plugins only): does the plugin need to find something on your network by itself? A PS5 or a device without a fixed address, yes; a plugin for an app whose address you type in, no.
- [ ] `settings`: which ones are `secret`, and does the README say what kind of key to create? Prefer read-only.
- [ ] `actions`: do the labels match what the README says they do? For Light plugins, does each action's `request` (method, path, body) do only that?
- [ ] Light plugins: `fetch.url` and `fetch.headers` only use your settings and the expected API paths.
- [ ] Sandboxed plugins: the source is published next to it, and the README links to it.
- [ ] Who made it, and do you trust them as much as the access you are giving it?

## Let an AI check it

An AI assistant (Claude, or a local model) can read a plugin faster than you can. Give it the files and the prompt below.

1. Download the plugin's files: `manifest.json`, `README.md`, `ui.html` if there is one, and for Sandboxed plugins the **source code** (for plugins from casadash-plugins: `plugins/<id>/` in that repository). The `.wasm` file itself can't be read meaningfully; review the source instead.
2. Paste the files, then this prompt:

```text
You are reviewing a plugin for CasaDash, a self-hosted homelab dashboard.
CasaDash runs plugins on its server. It guarantees that a plugin:
- can only make HTTP requests to hosts in manifest "permissions.hosts" and
  hosts the user typed into its "url"-type settings (also after redirects);
- gets "secret" settings (API keys, passwords) so it can log in, but they
  are masked in what it displays or logs;
- (Sandboxed plugins) runs in a WebAssembly sandbox with no files and no network
  except CasaDash's fetch, max 16 requests, 256 MB, 30 s per run;
- (ui.html) runs in a sandboxed iframe with no network, and can only ask
  CasaDash to resize, open an http(s) link, or run a declared action.
- (actions) runs only when the admin presses a button and confirms; a Light
  plugin's action sends exactly the "request" it declares.

Review the files below and answer in plain language:
1. Every host the plugin contacts, and why. Is any host in
   permissions.hosts not needed for what the README says the plugin does?
2. For each secret setting: which requests it is sent in, and to which host.
   Could it reach any host other than the user's own app?
3. Every request that changes something (POST, PUT, PATCH, DELETE, or a GET
   that triggers an action). Does each one belong to a declared action that
   the user must press, or does any run during a normal refresh?
4. What each declared action really does, compared with its label and
   confirm text.
5. ui.html: does it try to load anything from outside, open links the user
   didn't ask for, or show content that could trick the user (fake login
   forms, misleading links)?
6. Anything hidden or unusual: encoded strings, built-up URLs, code that
   does more than the README says, data collected and not shown.
7. Which permissions the user's API key really needs, so they can create a
   read-only or limited key if the app supports it.
End with a verdict: install / install with a limited key / don't install,
and the reasons.

Files:
```

3. Read the answer critically. An AI can miss things too; it is a second pair of eyes, not a guarantee.

**To be sure the `.wasm` matches the source you reviewed,** build it yourself (`./build.sh` in casadash-plugins builds everything into `dist/`), serve that folder on your LAN, and install your own build from **Settings → Plugins and connections → Repositories → Install from a link**.

## Reporting a bad plugin

If a plugin in [casadash-plugins](https://github.com/robogrikis/casadash-plugins) does something it shouldn't, open an issue there. For a security problem in CasaDash itself (a plugin getting around one of the guarantees above), please don't post the details publicly: open an issue that only says you found a security problem and would like a private way to report it.
