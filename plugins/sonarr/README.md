# Sonarr queue

Lists the episodes Sonarr is downloading, with their status and time left.

## Setup

1. In Sonarr open **Settings → General** and copy the **API Key** (under *Security*).
2. In CasaDash: **Settings → Plugins → Sonarr queue → Install**, then **Add widget**.
3. **Address**: the Sonarr address, e.g. `http://192.168.1.x:8989` (add the URL base if you set one).
4. **API key**: paste the key. It stays on the CasaDash server.

Works with Sonarr v3 and v4. The list refreshes every minute.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header, and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
