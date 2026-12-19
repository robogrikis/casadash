# Expansion plan (after v0.19)

Directions for the next releases, from hands-on testing and from what homelab dashboard users commonly ask
for. These are plans, not promises; the order in ROADMAP.md is the priority. Nothing here is built yet.

## 1. Releases widget v2

Today the *GitHub releases* plugin shows one repository per widget. Turn it into one widget that answers
"what should I update?".

- **Many projects in one widget**: `{provider, identifier, name, icon (auto), version filter, include
  pre-releases}`. Providers: GitHub, Forgejo / Gitea / Codeberg (same API, also self-hosted), Docker Hub and
  GHCR tags. GitLab later.
- Header **"N new of M tracked"**; the list is split into *New* and *Up to date*. Each row: icon, name,
  version, age, pre-release badge.
- **"New" means newer than what you marked as viewed** (per user; visitors only see "latest"). *Mark as
  viewed* per row and for all.
- Optional **installed version**, from a URL + JSON path or from the CasaDash agent (image tag), so "new"
  can mean "newer than what runs here".
- **Detail view**: release notes through the Notes widget's safe Markdown, links to the release and project.
  On phones, rows open the notes in a drawer.
- **Server side**: one shared, cached fetch per repository for all widgets and users, ETag /
  If-Modified-Since, refresh every 6 h and on demand, back off on rate limits; the optional token stays a
  secret setting.
- Optional bell/push notification for new releases; an MCP `releases` tool ("what has new releases?").
- Offer to merge existing single-repository widgets into one.
- Tests: version comparison (semver, `v` prefixes, dates), rate-limit backoff, per-user viewed state never
  shown to visitors, release notes escaped.

## 2. RSS widget: cards with images

The feed parser (`internal/plugins/feed.go`) keeps only title, link, date and a text summary, so images in
feeds are lost.

- **Layout** setting: `list` (today), `cards` (image on top, title, source and age), `compact` (small
  thumbnail and title). Cards fill the widget width: one column in the side column, two or three in a group,
  always one on phones.
- **An image only when the feed has one**, in this order: `<enclosure type="image/*">`, `media:thumbnail`,
  `media:content medium="image"`, an Atom `link rel="enclosure"`, then the first `<img src>` in the
  description or content (many news feeds do this). No image: title and summary only, no placeholder.
- **Images go through CasaDash** (cached on disk, size-capped, http(s) only, like icon caching), so the
  browser never contacts the news site directly and cards work offline.
- Options: summary lines (0 to 3), new tab, **several feeds merged** and sorted by date.
- Engine change: feeds get an `image` field and the `list` widget type gets `item.image` and `layout`
  (`list | cards | compact`), so other list plugins (media, photos, releases) can use cards too. Update the
  manifest spec in `docs/plugins.md`.
- Tests: each image source, relative URLs resolved against the item link, `javascript:` and `data:`
  rejected, oversized images refused, feeds without images unchanged.

## 3. Connections (shared service settings)

Today each plugin widget holds its own address and secret: two widgets for one service means two copies of
its password, and the MCP and history can't name "the Pi-hole connection".

- A **connection** has a name, kind, **internal URL** (what the server calls) and **external URL** (what the
  browser opens), write-only secrets, a **Test** button and an optional linked app tile.
- Plugin widgets pick a connection instead of holding their own settings.
- Migration: existing widget settings become connections (equal URL + secret merged).
- MCP: `list_connections`, never secrets.

## 4. Settings as a full page

The Settings drawer (12 tabs) is fast but crowded. **Appearance stays in the side drawer**, next to the
dashboard it changes; everything else moves to a **full-page Settings** view (`/#settings/<section>`, left
navigation on desktop, list then detail on phones):

- **Account** (name, avatar, password, sign-in methods) as its own section.

- **Plugins and connections**, in tabs: *Installed* (status: OK, error, missing secret, disabled; last
  refresh; addresses it may contact; kind), *Get plugins* (catalog cards, filter by kind), *Repositories*.
- **Apps**: every app on every page in one searchable list (edit, which page and group it's on).
- Users and groups, API tokens, History, Notifications, Backup, System and About.
- **Background tasks**: health checks, plugin refreshes, update check, restore points, each with its
  schedule, last run, last error and *Run now* (the data already exists for diagnostics).
- **Logs**: recent log lines in the UI (diagnostics export already collects them).
- Search inside Settings.

**Widget picker** as a card grid with search and hints such as "needs a Pi-hole connection" (with *add
connection* inline), and a widget editor with a **live preview**.

**Per-page settings** gain a small layout preview, and page sharing next to it.

**Appearance without the dark tint.** The drawer's backdrop (`Modal.svelte`: 50 % dark tint and a 6 px
blur over the page) hides exactly what the wallpaper, *Blur* and *Dim* controls change. While Appearance is
open, the backdrop is fully clear (no tint, no blur) and a click on the dashboard doesn't close the drawer
by accident, so every slider can be judged live; other drawers and dialogs keep the backdrop. Small fix,
can ship before the rest of this section.

## 5. Phone version of a page

Instead of a separate "home page on phones", any page can get a **linked phone version**, made only when
wanted: page *A* gets *A – phone*.

- *A – phone* starts as a copy of *A*'s layout and is **linked** to it: apps, widgets and groups are the
  **same items**, not copies. Adding, editing or removing an app on *A* does the same on *A – phone*
  (and the other way round); only the **arrangement differs**.
- On *A – phone* you can hide an item, reorder and resize, fold or hide groups, and hide the side column;
  editing works exactly like editing any page. Items added to *A* later appear on the phone version at the
  end of their group (or in a small "new on A" strip until placed).
- Phones and narrow screens open *A – phone* automatically when it exists (a switch per device to always
  use the full page); the page tabs show only *A*.
- Without a phone version, nothing changes: the automatic phone layout stays the default.
- Data: a page gets `phoneOf` (the page it belongs to) and per-item `hidden` / order / size overrides;
  backup, history and undo cover them; deleting *A* deletes its phone version after asking.
- MCP: `list_apps` shows the link; changes to apps go to the shared items, layout changes name the page.

## 6. Karakeep plugin

Checked against a real Karakeep (0.36, about 400 bookmarks) with an API key, read-only:

- `GET /api/v1/users/me/stats`: totals (bookmarks, favourites, archived, tags, lists, highlights),
  activity this week, month and year, top tags and domains.
- `GET /api/v1/bookmarks?limit=N` (newest first), `GET /api/v1/lists`, `GET /api/v1/lists/{id}/bookmarks`,
  `GET /api/v1/tags`, `GET /api/v1/bookmarks/search?q=`: titles, URLs, tags, dates, and for most links a
  preview image (`content.imageUrl`, 8 of 10 in the test) or a screenshot asset.
- Auth: `Authorization: Bearer <key>`, which a **Light plugin** can already send from a secret setting.

Plan, in steps:

1. **Light plugin now** (casadash-plugins `plugins/karakeep`): settings *Address*, *API key* (secret),
   *Show* (recent, favourites, or a list chosen by id) and *count*. Two widgets: a **stats** widget
   (bookmarks, this week, lists, tags) and a **list** of recent bookmarks (title, domain, age; opens the
   link). The bookmark list answer is large (about 1.7 KB per bookmark, it includes the page text), so keep
   `limit` small and cache for 5 to 15 minutes.
2. **Cards with preview images** once list cards exist (section 2): `content.imageUrl` through CasaDash's
   image cache; screenshots (`/api/assets/{id}`) need the key, so only through the server, never the browser.
3. **Actions** (admin, confirmed): *Add bookmark* (POST a URL, optional list) and *favourite*. Search inside
   the widget needs a code plugin or a search action; later.
4. Optional: Karakeep's *Lists* as a source for the Links widget, and "save this app to Karakeep".

## 7. Smaller additions

| Idea | Size |
|---|---|
| Separate **health-check URL** and timeout per app (sleeping, VPN-only or self-signed hosts) | S |
| **Plugin status badges** on widgets and in the plugin list | S |
| **Wake-on-LAN** (native plugin or app action), pairs with *Hide while it's down* | S |
| **Search engines**: several, with shortcuts (`!g`-style), and a default | S |
| **Invite links** for new users (one-time, expiring) | S |
| **Trust self-signed certificates** per app, or upload a trusted CA | S |
| **Page sharing by user group** | M |
| Favicon and sign-in page look (background, greeting) | S |
| First day of the week next to the date and time formats | S |
| Global health-check defaults (interval, timeout) | S |
| **Group tabs / decks**: one group switching between sets of apps | M |
| Keyboard move and resize, multi-select to move several apps at once | M |
| A right-hand side column for wide screens | S |
| Browser bookmarks (HTML export) import next to the homepage import | S |
| OpenAPI description of CasaDash's API | S |
| New API tokens read-only by default | S |
| More plugins: Beszel, Glances, Gluetun, Uptime Kuma, qBittorrent queue with pause | M each |

## 8. UI toolkit: Tailwind CSS and shadcn-svelte

Today the web UI (`web/`, Svelte 5) uses hand-written CSS (`app.css`, `widget.css` and styles inside 28
components, about 7,600 lines) and no component library. Settings 2, the widget picker, connections and
phone pages add many new forms, tabs, dialogs and lists, so a shared toolkit pays off now.

- **shadcn/ui is React-only**; CasaDash stays on Svelte (small bundle, no rewrite). Use **shadcn-svelte**,
  its Svelte port: the same components and look, built on **Bits UI** (accessible headless parts: dialog,
  sheet, tabs, select, combobox, dropdown, tooltip, switch, slider, command palette) and styled with
  **Tailwind CSS v4** (`@tailwindcss/vite`).
- Components are **copied into the repo** (`web/src/lib/components/ui/`), not a runtime package, so they
  can be changed and reviewed like our own code; only Bits UI and a few helpers become dependencies (check
  licenses into CREDITS.md and the bundle size before and after).
- **Keep CasaDash's look**: map the glass style, accent colour, dark/light theme and radius to the
  shadcn CSS variables (`--background`, `--primary`, `--radius`, ...), so the accent picker and per-page
  looks keep working. The dashboard itself (tiles, wallpaper, groups) stays custom; the toolkit is for
  Settings, editors and dialogs first.
- **Step by step, no big rewrite:**
  1. Add Tailwind v4 next to the current CSS (prefix or layer so nothing changes), map the theme variables.
  2. Build the new full-page Settings (section 4) with shadcn-svelte: sidebar, tabs, forms, data tables.
  3. Move the side drawer (Sheet), dialogs (Dialog / AlertDialog), the app editor and the widget picker
     (Command for search) over.
  4. Remove the old CSS once nothing uses it.
- Checks at each step: phone widths (375 and 768 px), keyboard and screen-reader use (Bits UI helps),
  the strict CSP (no inline styles from components that would need `unsafe-inline`), `svelte-check`, the
  size of the embedded `dist`, and that *Custom CSS* / *Tile style* (`internal/api/tilecss.go`) still target
  the same tile classes.
- Risks: Tailwind class soup in components (keep shared pieces as components), a larger first build, and
  the dark glass look drifting toward the default shadcn look; review screenshots of each step.

## Keep as is

Things users of heavier dashboards complain about and CasaDash already does well: low memory use (tens of
MB), history and undo, approval cards for AI changes, the automatic phone layout, icons cached on the server,
nothing sent to third parties. Don't add hand-placed phone layouts, analytics, or a separate database server.
