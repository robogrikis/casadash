# RSS feed

Shows the latest items from one or more RSS or Atom feeds, as a plain list, as cards with pictures, or as compact rows with small thumbnails. This is the simplest CasaDash plugin, and a good one to copy when you write your own.

## Setup

1. **Settings → Plugins → RSS feed → Add widget**.
2. Paste a feed URL and choose how many items to show.
3. Optional:
   - **More feeds**: more feed URLs, one per line. Their items are mixed in, newest first, and each shows which feed it came from.
   - **Layout**: *List* (titles only), *Cards with pictures* or *Compact with thumbnails*. An item shows a picture only when the feed has one; otherwise just its title.
   - **Summary lines**: 0 to 3 lines of each item's summary.
   - **Open links in a new tab**: on by default.

Some feeds to try:

- A project's releases on GitHub: `https://github.com/<owner>/<repo>/releases.atom`
- A subreddit: `https://www.reddit.com/r/selfhosted/.rss`
- Most blogs: `/feed`, `/rss` or `/atom.xml` on the site

The feeds are fetched by the CasaDash server every 15 minutes, never by visitors' browsers. Pictures are downloaded by CasaDash too and kept in its data folder, so browsers load them from CasaDash, not from the news site.

## How it works

The whole plugin is `manifest.json`:

- `settings` builds the form.
- `fetch` downloads `{{url}}` (and each address in `{{more}}`) and, because `format` is `feed`, CasaDash turns RSS or Atom into `feed` + `items`, with each item's picture in `image` when it has one.
- `widget` shows `items` as a list: each item's title, link, how long ago it was published, picture, summary and source. `layout`, `lines` and `newTab` come from the settings.

The plugin can only contact the hosts you typed into the URL fields. Pictures in the feeds may come from other sites (news sites often use a separate image server); CasaDash fetches those only if they are on the public internet.

See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md) for the full manifest format.
