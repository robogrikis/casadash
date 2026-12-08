# Credits and third-party notices

CasaDash is free software under the [GNU AGPL-3.0](LICENSE). It stands on the work of many other open-source projects. Thank you to all of them.

If you fork CasaDash, please keep this file and add to it when you bring in new code, assets or ideas from others.

## Inspiration

| Project | License | How it is used |
|---|---|---|
| [CasaOS](https://github.com/IceWhaleTech/CasaOS) by IceWhale | Apache-2.0 | The look and feel of its dashboard (wallpaper, glass tiles, widget column) inspired CasaDash. No CasaOS code is used. |
| [homepage](https://github.com/gethomepage/homepage) (gethomepage.dev) | GPL-3.0 | CasaDash can import homepage's `services.yaml` / `bookmarks.yaml` and understands its `homepage.*` Docker labels. Only the file format is read; no homepage code is used. |
| [Pulse](https://github.com/rcourtman/Pulse) by rcourtman | MIT | The Pulse plugin reads Pulse's REST API. No Pulse code is used. |
| [Homarr](https://github.com/homarr-labs/homarr) by homarr-labs | Apache-2.0 | Two plugin ideas came from reading its docs: a per-minute limit on widget actions, and declarative widgets with their own layout and actions (CasaDash's Light plugins). No Homarr code is used. |

## Bundled in the binary

Go modules (see `go.mod`):

| Module | License |
|---|---|
| [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) and its `modernc.org/libc`, `mathutil`, `memory` | BSD-3-Clause (SQLite itself is public domain) |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) (bcrypt), [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) | BSD-3-Clause |
| [gopkg.in/yaml.v3](https://github.com/go-yaml/yaml) | MIT and Apache-2.0 |
| [github.com/tetratelabs/wazero](https://github.com/tetratelabs/wazero) (runs code plugins) | Apache-2.0 |
| [github.com/robogrikis/casadash-plugins](https://github.com/robogrikis/casadash-plugins) (plugin SDK and the native Pulse plugin; same project) | AGPL-3.0-or-later |
| [github.com/google/uuid](https://github.com/google/uuid) | BSD-3-Clause |
| [github.com/dustin/go-humanize](https://github.com/dustin/go-humanize) | MIT |
| [github.com/mattn/go-isatty](https://github.com/mattn/go-isatty) | MIT |
| [github.com/ncruces/go-strftime](https://github.com/ncruces/go-strftime) | MIT |
| [github.com/remyoudompheng/bigfft](https://github.com/remyoudompheng/bigfft) | BSD-3-Clause |
| [Go](https://go.dev) standard library and runtime | BSD-3-Clause |

Web UI (see `web/package.json`):

| Package | License |
|---|---|
| [Svelte](https://svelte.dev) | MIT |
| [svelte-dnd-action](https://github.com/isaacHagoel/svelte-dnd-action) by Isaac Hagoel | MIT |

Build tools (not shipped): [Vite](https://vite.dev), [TypeScript](https://www.typescriptlang.org), svelte-check (all MIT).

The small line icons in the UI were drawn for CasaDash in the style of [Lucide](https://lucide.dev) (ISC).

## Loaded at runtime (not bundled)

The icon picker fetches icons from these sources when you use them. Their licenses apply to the icons; logos stay trademarks of their owners.

| Source | License |
|---|---|
| [dashboard-icons](https://github.com/homarr-labs/dashboard-icons) by homarr-labs (via jsDelivr) | Apache-2.0 |
| [selfh.st icons](https://github.com/selfhst/icons) | CC-BY-4.0 |
| [Material Design Icons](https://pictogrammers.com/library/mdi/) by Pictogrammers (`mdi-*`, via [Iconify](https://iconify.design)) | Apache-2.0 |
| [Simple Icons](https://simpleicons.org) (`si-*`, via Iconify) | CC0-1.0 |

## Services

| Service | License | How it is used |
|---|---|---|
| [Open-Meteo](https://open-meteo.com) | data CC BY 4.0, code AGPL-3.0 | The optional weather next to the date. The CasaDash server asks its forecast and place-search APIs; the weather shows "Open-Meteo" as its source. |

## Built with AI

Most of CasaDash was written by an AI coding assistant (Anthropic's Claude, in Claude Code), directed by the project owner. See the [disclaimer](README.md#disclaimer).
