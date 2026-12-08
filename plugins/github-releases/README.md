# GitHub releases

Lists the latest releases of a GitHub repository, so you see when the apps you self-host have updates.

## Setup

1. **Settings → Plugins → GitHub releases → Add widget**.
2. Enter the repository as `owner/name`, e.g. `jellyfin/jellyfin`.
3. Optional: a GitHub token. Without one GitHub allows 60 requests per hour per IP address; each widget uses 2 per hour, so you only need a token for many widgets. A [fine-grained token](https://github.com/settings/personal-access-tokens/new) with **no** permissions is enough for public repositories. The token stays on the CasaDash server.

## How it works

A no-code plugin, like [RSS](../rss/README.md), but reading JSON:

- `fetch.url` calls the GitHub API with the repository from the settings. The `pattern` on that setting makes sure only `owner/name` can be entered.
- `fetch.headers` adds the token. Secret settings can only be sent to the hosts the plugin is allowed to contact, here `api.github.com` (from `permissions.hosts`).
- The API answers with a JSON array, so `widget.items` is `""` (the whole response).
