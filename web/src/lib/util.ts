const DI = 'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons'

/**
 * Icon syntax (homepage-compatible):
 *   jellyfin            -> dashboard-icons (png)
 *   mdi-floppy          -> Material Design Icons (via Iconify)
 *   si-github           -> Simple Icons (via Iconify)
 *   sh-immich           -> selfh.st icons
 *   https://... or /uploads/... -> as-is
 * Named icons are loaded through the CasaDash server, which keeps a copy, so
 * browsers don't contact the icon sites. `direct` skips that (icon picker
 * previews, so browsing doesn't fill the server's copy).
 */
export function iconUrl(icon: string, base: 'png' | 'svg' = 'png', direct = false): string {
  const i = icon.trim()
  if (!i) return ''
  if (i.includes('://') || i.startsWith('/')) return i
  if (!direct) return `/api/icon/${encodeURIComponent(i.toLowerCase())}${base === 'svg' ? '?f=svg' : ''}`
  if (i.startsWith('mdi-')) return `https://api.iconify.design/mdi/${i.slice(4)}.svg?color=%23ffffff`
  if (i.startsWith('si-')) return `https://api.iconify.design/simple-icons/${i.slice(3)}.svg?color=%23ffffff`
  if (i.startsWith('sh-')) return `https://cdn.jsdelivr.net/gh/selfhst/icons/png/${i.slice(3)}.png`
  const name = i.replace(/\.(png|svg|webp)$/, '')
  return base === 'svg' ? `${DI}/svg/${name}.svg` : `${DI}/png/${name}.png`
}

/** Monochrome icon sets need a tinted tile background to be visible. */
export function isGlyph(icon: string) {
  return icon.startsWith('mdi-') || icon.startsWith('si-')
}

/** A date in words ("9 Dec 2026"), never the ambiguous 12/9/2026. */
export function dayText(d: string | Date): string {
  const t = typeof d === 'string' ? new Date(d) : d
  return isNaN(t.getTime()) ? '' : t.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
}

export function bytes(n: number, digits = 1): string {
  if (!n || n < 0) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(i === 0 ? 0 : digits)} ${u[i]}`
}

export function rate(n: number) {
  return bytes(n) + '/s'
}

export function pct(used: number, total: number) {
  return total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0
}

export function uptime(s: number): string {
  if (!s) return '—'
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d) return `${d}d ${h}h`
  if (h) return `${h}h ${m}m`
  return `${m}m`
}

export function initials(name: string) {
  const parts = name.replace(/[()]/g, '').split(/\s+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '?') + (parts[1]?.[0] ?? '')).toUpperCase()
}

/** Stable pastel-ish colour from a string, for letter avatars. */
export function hue(name: string) {
  let h = 0
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) % 360
  return `hsl(${h} 55% 45%)`
}

export function level(p: number) {
  return p >= 90 ? 'crit' : p >= 75 ? 'warn' : 'ok'
}

/**
 * Runs fn every ms while the page is visible. A hidden tab makes no
 * requests; when it shows again, fn runs at once if a run is due.
 * Returns a function that stops it.
 */
export function every(fn: () => unknown, ms: number): () => void {
  let last = Date.now()
  const run = () => {
    last = Date.now()
    fn()
  }
  const t = setInterval(() => !document.hidden && run(), ms)
  const onVis = () => !document.hidden && Date.now() - last >= ms && run()
  document.addEventListener('visibilitychange', onVis)
  return () => {
    clearInterval(t)
    document.removeEventListener('visibilitychange', onVis)
  }
}

/** A widget error in plain words; the raw text goes in the tooltip. */
export function friendlyError(e: string): string {
  const s = e.toLowerCase()
  if (s === 'unavailable') return 'Unavailable right now.'
  if (s.includes('connection refused')) return "Can't reach it: nothing answers at that address."
  if (s.includes('no such host') || s.includes('server misbehaving')) return "Can't find that address."
  if (s.includes('timeout') || s.includes('deadline exceeded') || s.includes('timed out')) return 'No answer in time.'
  if (s.includes('no route to host') || s.includes('network is unreachable')) return "Can't reach that network."
  if (/\b(401|403)\b/.test(s) || s.includes('unauthorized') || s.includes('forbidden')) return 'Login refused: check the key or token in its settings.'
  if (/\b404\b/.test(s)) return 'Not found: check the address in its settings.'
  if (s.includes('x509') || s.includes('certificate')) return 'Certificate problem at that address.'
  return e.length > 140 ? e.slice(0, 140) + '…' : e
}

/** "just now", "5 min ago", "today at 09:12", "3 Dec, 14:05" */
export function when(s: string): string {
  const d = new Date(s)
  const m = Math.round((Date.now() - d.getTime()) / 60000)
  if (m < 1) return 'just now'
  if (m < 60) return `${m} min ago`
  if (m < 24 * 60 && d.getDate() === new Date().getDate()) return `today at ${d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}`
  return d.toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
}
