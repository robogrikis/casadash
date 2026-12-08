# Jellyfin

Shows how big your Jellyfin library is: movies, shows, episodes and songs.

## Setup

1. In Jellyfin open **Dashboard → API Keys** and click **+**. Name it `CasaDash`.
2. In CasaDash: **Settings → Plugins → Jellyfin → Install**, then **Add widget**.
3. **Address**: the Jellyfin address, e.g. `http://192.168.1.x:8096`. Use an address the CasaDash *server* can reach (a LAN IP works best).
4. **API key**: paste the key. It stays on the CasaDash server and is only sent to the address above.

Counts are refreshed every 15 minutes.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header, and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
