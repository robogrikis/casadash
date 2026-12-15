// Clock and date formatting for the header, driven by Appearance settings.

export interface TimeOpts {
  timeZone?: string // IANA, '' = browser
  timeFormat?: string // '24h' | '12h' | '' (locale default)
  seconds?: boolean
  dateFormat?: string // long | short | iso | dmy | mdy | custom | none
  dateCustom?: string
}

const cache = new Map<string, Intl.DateTimeFormat>()
function fmt(o: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const key = JSON.stringify(o)
  let f = cache.get(key)
  if (!f) {
    try {
      f = new Intl.DateTimeFormat(undefined, o)
    } catch {
      // unknown time zone in this browser: fall back to local time
      const { timeZone: _, ...rest } = o
      f = new Intl.DateTimeFormat(undefined, rest)
    }
    cache.set(key, f)
  }
  return f
}

function tz(o: TimeOpts): Intl.DateTimeFormatOptions {
  return o.timeZone ? { timeZone: o.timeZone } : {}
}

export function formatTime(d: Date, o: TimeOpts): string {
  const opts: Intl.DateTimeFormatOptions = { ...tz(o), hour: '2-digit', minute: '2-digit' }
  if (o.seconds) opts.second = '2-digit'
  if (o.timeFormat === '24h') opts.hourCycle = 'h23'
  if (o.timeFormat === '12h') {
    opts.hour12 = true
    opts.hour = 'numeric'
  }
  return fmt(opts).format(d)
}

/** Hour of day (0-23) in the configured zone, for the greeting. */
export function hourIn(d: Date, o: TimeOpts): number {
  const p = fmt({ ...tz(o), hour: 'numeric', hourCycle: 'h23' }).formatToParts(d)
  return Number(p.find((x) => x.type === 'hour')?.value ?? d.getHours()) % 24
}

function parts(d: Date, o: TimeOpts) {
  const get = (opts: Intl.DateTimeFormatOptions, type: Intl.DateTimeFormatPartTypes) =>
    fmt({ ...tz(o), ...opts }).formatToParts(d).find((x) => x.type === type)?.value ?? ''
  const num = fmt({ ...tz(o), year: 'numeric', month: 'numeric', day: 'numeric' }).formatToParts(d)
  const n = (t: string) => num.find((x) => x.type === t)?.value ?? ''
  return {
    YYYY: n('year'),
    M: String(Number(n('month'))),
    D: String(Number(n('day'))),
    MMMM: get({ month: 'long' }, 'month'),
    MMM: get({ month: 'short' }, 'month'),
    dddd: get({ weekday: 'long' }, 'weekday'),
    ddd: get({ weekday: 'short' }, 'weekday'),
  }
}

const pad = (s: string) => s.padStart(2, '0')

/** Custom date pattern: YYYY MMMM MMM MM M DD D dddd ddd; text in [brackets] is literal. */
export function formatPattern(d: Date, pattern: string, o: TimeOpts): string {
  const p = parts(d, o)
  const map: Record<string, string> = {
    YYYY: p.YYYY,
    YY: p.YYYY.slice(-2),
    MMMM: p.MMMM,
    MMM: p.MMM,
    MM: pad(p.M),
    M: p.M,
    DD: pad(p.D),
    D: p.D,
    dddd: p.dddd,
    ddd: p.ddd,
  }
  return pattern.replace(/\[([^\]]*)\]|YYYY|YY|MMMM|MMM|MM|M|DD|D|dddd|ddd/g, (m, lit) => lit ?? map[m] ?? m)
}

export function formatDate(d: Date, o: TimeOpts): string {
  switch (o.dateFormat) {
    case 'none':
      return ''
    case 'short':
      return fmt({ ...tz(o), weekday: 'short', day: 'numeric', month: 'short' }).format(d)
    case 'iso':
      return formatPattern(d, 'YYYY-MM-DD', o)
    case 'dmy':
      return formatPattern(d, 'DD.MM.YYYY', o)
    case 'mdy':
      return formatPattern(d, 'MM/DD/YYYY', o)
    case 'custom':
      return formatPattern(d, o.dateCustom || 'dddd, D MMMM YYYY', o)
    default:
      return fmt({ ...tz(o), weekday: 'long', day: 'numeric', month: 'long' }).format(d)
  }
}

export function timeZones(): string[] {
  try {
    return (Intl as unknown as { supportedValuesOf(k: string): string[] }).supportedValuesOf('timeZone')
  } catch {
    return ['UTC', 'Europe/London', 'Europe/Berlin', 'Europe/Helsinki', 'America/New_York', 'America/Los_Angeles', 'Asia/Tokyo']
  }
}

/** "22:30" shown in the dashboard's time format: "22:30" or "10:30 PM" */
export function clockLabel(hhmm: string, timeFormat?: string): string {
  const [h, m] = hhmm.split(':').map(Number)
  const d = new Date(Date.UTC(2000, 0, 1, h || 0, m || 0))
  return formatTime(d, { timeZone: 'UTC', timeFormat })
}

/** every half hour of the day, plus extra (a stored value off the grid) */
export function halfHours(extra: string[] = []): string[] {
  const out: string[] = []
  for (let i = 0; i < 48; i++) out.push(`${String(Math.floor(i / 2)).padStart(2, '0')}:${i % 2 ? '30' : '00'}`)
  for (const e of extra) if (/^\d\d:\d\d$/.test(e) && !out.includes(e)) out.push(e)
  return out.sort()
}
