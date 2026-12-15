// Per-page appearance: a page's own settings on top of Settings → Appearance.
import type { Appearance, PageLook } from './api'

/** the appearance settings a page can have of its own */
export const lookKeys = ['wallpaper', 'blur', 'dim', 'fallback', 'videoPaused', 'theme', 'accent', 'tileSize', 'descriptions', 'clock', 'showGreeting', 'brand'] as const
/** shown or hidden per page (only when on in the settings) */
export const shownKeys = ['weather', 'search', 'host'] as const

export function effective(ap: Appearance, look: PageLook | undefined): Appearance {
  if (!look) return ap
  const out = { ...ap } as Record<string, unknown>
  for (const k of lookKeys) if (look[k] !== undefined) out[k] = look[k]
  return out as unknown as Appearance
}

/** a page's look as it differs from the default: what the editor stores */
export function diff(def: Record<string, unknown>, cur: Record<string, unknown>): PageLook {
  const out: Record<string, unknown> = {}
  for (const k of [...lookKeys, ...shownKeys]) if (cur[k] !== undefined && cur[k] !== def[k]) out[k] = cur[k]
  return out as PageLook
}
