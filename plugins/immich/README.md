# Immich

Shows how many photos and videos Immich holds and how much storage they use.

## Setup

1. Log in to Immich with an **admin** account. Open **Account Settings → API Keys → New API Key**. If Immich asks for permissions, `server.statistics` is enough.
2. In CasaDash: **Settings → Plugins → Immich → Install**, then **Add widget**.
3. **Address**: e.g. `http://192.168.1.x:2283`.
4. **API key**: paste the key. It stays on the CasaDash server.

The numbers cover all users and refresh every 15 minutes.

## How it works

A Light plugin (no code): `fetch` asks the API at the address you entered, with the key in a header, and `widget` picks the numbers or items to show. The plugin can only contact the address from its settings. See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md).
