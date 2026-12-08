const DI = 'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons'

/**
 * Icon syntax (homepage-compatible):
 *   jellyfin            -> dashboard-icons (png)
 *   mdi-floppy          -> Material Design Icons (via Iconify)
 *   si-github           -> Simple Icons (via Iconify)
 *   sh-immich           -> selfh.st icons
 *   https://... or /uploads/... -> as-is
 */
export function iconUrl(icon: string, base: 'png' | 'svg' = 'png'): string {
  const i = icon.trim()
  if (!i) return ''
  if (i.includes('://') || i.startsWith('/')) return i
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
