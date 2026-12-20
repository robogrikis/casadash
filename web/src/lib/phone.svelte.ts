// Phone versions of pages: page A can have "A – phone", which shows A's
// own groups and apps (the same items, not copies) in an arrangement of
// its own. Items the arrangement doesn't list yet (added to A later) come
// last in their own group. internal/store/phone.go does the same on the
// server; keep them in step.
import type { Arrangement, Group, Tile } from './api'

export interface Arranged extends Group {
  /** not in the arrangement yet: added to the full page later */
  isNew: boolean
  hidden: boolean
  folded: boolean
}

export interface ArrangedPage {
  groups: Arranged[]
  hiddenTiles: Set<number>
  newTiles: Set<number>
}

export function arrange(groups: Group[], pageId: number, a: Arrangement | undefined): ArrangedPage {
  const own = groups.filter((g) => g.pageId === pageId)
  const tiles = new Map<number, Tile>()
  for (const g of own) for (const t of g.tiles) tiles.set(t.id, t)
  const sized = (t: Tile): Tile => {
    const s = a?.sizes?.[String(t.id)]
    return s ? { ...t, size: s } : { ...t }
  }
  const placed = new Set<number>()
  const out: Arranged[] = []
  const byId = new Map(own.map((g) => [g.id, g]))
  const mark = (g: Group, isNew: boolean): Arranged => {
    const r: Arranged = { ...g, tiles: [], isNew, hidden: !!a?.hiddenGroups?.includes(g.id), folded: !!a?.folded?.includes(g.id) }
    out.push(r)
    return r
  }
  for (const ag of a?.groups ?? []) {
    const g = byId.get(ag.groupId)
    if (!g || out.some((o) => o.id === g.id)) continue
    const r = mark(g, false)
    for (const id of ag.tileIds) {
      const t = tiles.get(id)
      if (!t || placed.has(id)) continue
      placed.add(id)
      r.tiles.push(sized(t))
    }
  }
  for (const g of own) if (!out.some((o) => o.id === g.id)) mark(g, true)
  const newTiles = new Set<number>()
  for (const g of own) {
    const r = out.find((o) => o.id === g.id)!
    for (const t of g.tiles) {
      if (placed.has(t.id)) continue
      r.tiles.push(sized(t))
      newTiles.add(t.id)
    }
  }
  const hiddenTiles = new Set((a?.hidden ?? []).filter((id) => tiles.has(id)))
  return { groups: out, hiddenTiles, newTiles }
}

/** the arrangement for what is on screen now */
export function arrangementOf(
  layout: Group[],
  hidden: Set<number>,
  hiddenGroups: Set<number>,
  folded: Set<number>,
  sizes: Record<string, string>,
): Arrangement {
  return {
    groups: layout.map((g) => ({ groupId: g.id, tileIds: g.tiles.map((t) => t.id) })),
    hidden: [...hidden],
    hiddenGroups: [...hiddenGroups],
    folded: [...folded],
    sizes,
  }
}

const FULL = 'casadash.fullPage'

/** this device's choice: always show full pages, never phone versions */
class PhoneChoice {
  full = $state(localStorage.getItem(FULL) === '1')
  set(full: boolean) {
    this.full = full
    if (full) localStorage.setItem(FULL, '1')
    else localStorage.removeItem(FULL)
  }
}
export const phoneChoice = new PhoneChoice()

/** screens this narrow open a page's phone version (the phone layout's width) */
export const PHONE_WIDTH = 600
