# Overseerr requests

Shows your media requests: how many wait for approval, are being downloaded, or are available. Works with **Overseerr** and **Jellyseerr**.

## Setup

1. In Overseerr (or Jellyseerr) open **Settings → General** and copy the **API Key**.
2. In CasaDash: **Settings → Plugins → Overseerr requests → Install**, then **Add widget**.
3. **Address**: e.g. `http://192.168.1.x:5055`.
4. **API key**: paste the key. It stays on the CasaDash server.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header, and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
