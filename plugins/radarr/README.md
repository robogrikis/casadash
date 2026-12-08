# Radarr queue

Lists the movies Radarr is downloading, with their status and time left.

## Setup

1. In Radarr open **Settings → General** and copy the **API Key** (under *Security*).
2. In CasaDash: **Settings → Plugins → Radarr queue → Install**, then **Add widget**.
3. **Address**: the Radarr address, e.g. `http://192.168.1.x:7878` (add the URL base if you set one, e.g. `/radarr`).
4. **API key**: paste the key. It stays on the CasaDash server.

An empty queue shows *Nothing yet.* The list refreshes every minute.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header, and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
