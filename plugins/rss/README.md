# RSS feed

Shows the latest items from any RSS or Atom feed. This is the simplest CasaDash plugin, and a good one to copy when you write your own.

## Setup

1. **Settings → Plugins → RSS feed → Add widget**.
2. Paste a feed URL and choose how many items to show.

Some feeds to try:

- A project's releases on GitHub: `https://github.com/<owner>/<repo>/releases.atom`
- A subreddit: `https://www.reddit.com/r/selfhosted/.rss`
- Most blogs: `/feed`, `/rss` or `/atom.xml` on the site

The feed is fetched by the CasaDash server every 15 minutes, never by visitors' browsers.

## How it works

The whole plugin is `manifest.json`:

- `settings` builds the form (a URL and a number).
- `fetch` downloads `{{url}}` and, because `format` is `feed`, CasaDash turns RSS or Atom into `feed` + `items`.
- `widget` shows `items` as a list: each item's title, link, and how long ago it was published.

The plugin can only contact the host you typed into the URL field.

See [CasaDash's docs/plugins.md](https://github.com/robogrikis/casadash/blob/main/docs/plugins.md) for the full manifest format.
