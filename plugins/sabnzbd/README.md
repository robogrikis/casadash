# SABnzbd

Shows what SABnzbd is doing: status, speed, how much is left, time remaining and queue length.

## Setup

1. In SABnzbd open **Config → General** and copy the **API Key** (under *Security*).
2. In CasaDash: **Settings → Plugins → SABnzbd → Install**, then **Add widget**.
3. **Address**: e.g. `http://192.168.1.x:8080` (add `/sabnzbd` if that is how you open it).
4. **API key**: paste the key. It stays on the CasaDash server.

SABnzbd expects the key in the address, so CasaDash puts it there when it asks; it is still never shown to browsers. Refreshes every minute.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header (in the address for SABnzbd), and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
