// Header search: which web search engine a query goes to.
import type { SearchEngine, Settings } from './api'

export interface SearchHit {
  /** the engine Enter would use (null: none set up) */
  engine: SearchEngine | null
  /** the query without the shortcut */
  q: string
  /** a shortcut picked the engine (the apps aren't filtered then) */
  explicit: boolean
}

/** The engines and the default, also for settings saved before 0.20. */
export function enginesOf(s: Settings['search'] | undefined): { engines: SearchEngine[]; def: SearchEngine | null } {
  const engines = s?.engines ?? []
  return { engines, def: engines.find((e) => e.id === s?.default) ?? engines[0] ?? null }
}

/**
 * Finds a shortcut at the start ("!yt cats", "yt: cats", "yt:cats" for
 * shortcuts ending in ":") or, DuckDuckGo-style, at the end ("cats !yt").
 */
export function parseSearch(input: string, engines: SearchEngine[], def: SearchEngine | null): SearchHit {
  const text = input.trim()
  const lower = text.toLowerCase()
  const cuts = engines.filter((e) => e.shortcut).sort((a, b) => b.shortcut.length - a.shortcut.length)
  for (const e of cuts) {
    const sc = e.shortcut.toLowerCase()
    if (lower === sc) return { engine: e, q: '', explicit: true }
    if (lower.startsWith(sc) && (/\s/.test(text[sc.length]) || sc.endsWith(':'))) {
      return { engine: e, q: text.slice(sc.length).trim(), explicit: true }
    }
    if (lower.endsWith(' ' + sc)) return { engine: e, q: text.slice(0, -sc.length).trim(), explicit: true }
  }
  return { engine: def, q: text, explicit: false }
}

/** The address to open: the engine's with the query in place of %s. */
export function searchUrl(e: SearchEngine, q: string): string {
  return e.url.replaceAll('%s', encodeURIComponent(q))
}

/** Engines whose shortcut starts with what's typed so far ("!" shows all "!" ones). */
export function shortcutHints(input: string, engines: SearchEngine[]): SearchEngine[] {
  const t = input.trimStart().toLowerCase()
  if (/\s/.test(t)) return []
  return engines.filter((e) => e.shortcut && e.shortcut.toLowerCase().startsWith(t))
}

/** Engines Settings offers to add (the server starts new installs with the same). */
export const searchPresets: SearchEngine[] = [
  { id: 'duckduckgo', name: 'DuckDuckGo', url: 'https://duckduckgo.com/?q=%s', shortcut: '!d' },
  { id: 'google', name: 'Google', url: 'https://www.google.com/search?q=%s', shortcut: '!g' },
  { id: 'youtube', name: 'YouTube', url: 'https://www.youtube.com/results?search_query=%s', shortcut: '!yt' },
  { id: 'wikipedia', name: 'Wikipedia', url: 'https://en.wikipedia.org/w/index.php?search=%s', shortcut: '!w' },
  { id: 'github', name: 'GitHub', url: 'https://github.com/search?q=%s', shortcut: '!gh' },
  { id: 'brave', name: 'Brave', url: 'https://search.brave.com/search?q=%s', shortcut: '!b' },
  { id: 'startpage', name: 'Startpage', url: 'https://www.startpage.com/do/search?q=%s', shortcut: '!sp' },
]

/** What's wrong with an engine in Settings ("" if nothing); the server drops such entries. */
export function engineProblem(e: SearchEngine, all: SearchEngine[]): string {
  if (!e.name.trim()) return 'Give it a name.'
  const u = e.url.trim().replaceAll('{q}', '%s')
  if (!/^https?:\/\/[^\s/]+/i.test(u)) return 'The address must start with http:// or https://.'
  if (!u.includes('%s')) return 'Put %s in the address where the search words go.'
  if (/[\s"'<>\\]/.test(u)) return 'The address can’t contain spaces, quotes or < >.'
  const sc = e.shortcut.trim().toLowerCase()
  if (/[\s%]/.test(sc) || sc.length > 12) return 'Shortcuts are up to 12 characters, without spaces or %.'
  if (sc && all.some((o) => o !== e && o.shortcut.trim().toLowerCase() === sc)) return `Another engine already uses ${e.shortcut.trim()}.`
  return ''
}
