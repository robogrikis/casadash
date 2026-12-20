<script lang="ts">
  import { ask } from './lib/ask.svelte'
  import { onMount } from 'svelte'
  import { dndzone, type DndEvent } from 'svelte-dnd-action'
  import { flip } from 'svelte/animate'
  import { api, setBatch, type Group, type Page, type Tile } from './lib/api'
  import { store } from './lib/store.svelte'
  import { formatDate, formatTime, hourIn } from './lib/time'
  import { every } from './lib/util'
  import DockerPanel from './components/DockerPanel.svelte'
  import ActionRequests from './components/ActionRequests.svelte'
  import GridWidget from './components/GridWidget.svelte'
  import ResizeHandle from './components/ResizeHandle.svelte'
  import HostWidget from './components/HostWidget.svelte'
  import AskDialog from './components/AskDialog.svelte'
  import Icon from './components/Icon.svelte'
  import LoginModal from './components/LoginModal.svelte'
  import PluginWidget from './components/PluginWidget.svelte'
  import SettingsDrawer from './components/SettingsDrawer.svelte'
  import SettingsPage from './components/SettingsPage.svelte'
  import NotifyBell from './components/NotifyBell.svelte'
  import TileCard from './components/TileCard.svelte'
  import TileEditor from './components/TileEditor.svelte'
  import VideoWallpaper from './components/VideoWallpaper.svelte'
  import ReportModal from './components/ReportModal.svelte'
  import ShareModal from './components/ShareModal.svelte'
  import { isVideo } from './lib/wallpaper'
  import { effective } from './lib/look'
  import { fade } from 'svelte/transition'
  import { device, weatherLook } from './lib/device.svelte'
  import AppIcon from './components/AppIcon.svelte'
  import type { WeatherNow } from './lib/api'
  import { enginesOf, parseSearch, searchUrl, shortcutHints } from './lib/search'
  import { arrange, arrangementOf, phoneChoice, PHONE_WIDTH } from './lib/phone.svelte'

  const FLIP = 180

  let layout = $state<Group[]>([])
  let dragging = false
  let query = $state('')
  let now = $state(new Date())
  let searchEl = $state<HTMLInputElement>()

  let st = $derived(store.state)
  let innerW = $state(window.innerWidth)

  // ---- pages: each has its own link (#name); no link means the home page ----
  let allPages = $derived(st?.pages ?? [])
  // phone versions ("A – phone") aren't tabs: phones open them instead of A
  let pages = $derived(allPages.filter((p) => !p.phoneOf))
  let phoneFor = $derived(new Map(allPages.filter((p) => p.phoneOf).map((p) => [p.phoneOf!, p])))
  let hash = $state(decodeURIComponent(location.hash.slice(1)))
  // #settings/<section> is the Settings page; the dashboard page behind it
  // stays the one that was open (its look, and "the page you have open")
  const isSettings = (h: string) => h === 'settings' || h.startsWith('settings/')
  let settingsRoute = $derived(isSettings(hash))
  let pageHash = $state(isSettings(decodeURIComponent(location.hash.slice(1))) ? '' : decodeURIComponent(location.hash.slice(1)))
  function slugOf(p: Page): string {
    const base = p.name.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-+|-+$/g, '')
    const clash = pages.some((o) => o.id !== p.id && o.name.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-+|-+$/g, '') === base)
    return base && !clash && !/^p\d+$/.test(base) ? base : `p${p.id}`
  }
  // "#media/phone" is Media's phone version; narrow screens open it by
  // themselves unless this device chose full pages
  let narrow = $derived(innerW <= PHONE_WIDTH)
  let hashBase = $derived(pageHash.replace(/\/phone$/, ''))
  let fullPage = $derived(pages.find((p) => slugOf(p) === hashBase) ?? pages[0])
  let phonePage = $derived(fullPage ? phoneFor.get(fullPage.id) : undefined)
  let page = $derived((pageHash.endsWith('/phone') || (narrow && !phoneChoice.full)) && phonePage ? phonePage : fullPage)
  let onPhonePage = $derived(!!page?.phoneOf)
  // this page's look: its own settings on top of Settings → Appearance (a
  // phone version has its full page's look)
  let ap = $derived(st ? effective(st.settings.appearance, fullPage?.look) : undefined)
  $effect(() => {
    store.look = ap ?? null
  })
  // Custom tile CSS: the dashboard's tile style (a theme's), then each
  // tile's own. The server checked it (internal/api/tilecss.go): "&" only
  // starts a selector, so it becomes the tile's selector here. Only links
  // (not the edit-mode tiles) carry data-tile, so edit mode is never styled.
  let tileCss = $derived.by(() => {
    const st = store.state
    if (!st) return ''
    const parts: string[] = []
    if (ap?.tileCss) parts.push(ap.tileCss.replaceAll('&', 'a.tile[data-tile]'))
    for (const t of st.groups.flatMap((g) => g.tiles)) if (t.css) parts.push(t.css.replaceAll('&', `a.tile[data-tile="${t.id}"]`))
    return parts.join('\n')
  })
  $effect(() => {
    let el = document.getElementById('casadash-tile-css') as HTMLStyleElement | null
    if (!el) {
      el = document.createElement('style')
      el.id = 'casadash-tile-css'
      document.head.append(el)
    }
    el.textContent = tileCss // text, never HTML
  })
  // web search engines: a shortcut ("!yt cats") picks one, and then the apps
  // aren't filtered
  let engines = $derived(enginesOf(st?.settings.search))
  let hit = $derived(parseSearch(query, engines.engines, engines.def))
  let appQuery = $derived(hit.explicit ? '' : query)
  let searchFocus = $state(false)
  let hints = $derived(searchFocus && !hit.explicit && (query === '' || query.trimStart().startsWith('!')) ? shortcutHints(query, engines.engines) : [])
  let searchOn = $derived(!!st?.settings.search.enabled && fullPage?.look?.search !== false)
  // the next and previous pages' image wallpapers load early, for the fade
  $effect(() => {
    const i = pages.findIndex((p) => p.id === page?.id)
    for (const p of [pages[i + 1], pages[i - 1]]) {
      if (!p || !st) continue
      const w = effective(st.settings.appearance, p.look).wallpaper?.trim() ?? ''
      if (w && !isVideo(w) && !/gradient\(|^#/.test(w)) new Image().src = w
    }
  })
  $effect(() => {
    // the page whose groups and apps are shown (a phone version's full page)
    store.pageId = fullPage?.id ?? 0
  })
  $effect(() => {
    if (!store.showPage) return
    goto(pages.find((p) => p.id === store.showPage))
    store.showPage = 0
  })
  function goto(p: Page | undefined) {
    if (!p) return
    // a phone version: its full page's link with /phone
    const full = p.phoneOf ? pages.find((x) => x.id === p.phoneOf) : p
    if (!full) return
    // narrow screens open the phone version by themselves
    const h = p.phoneOf && !narrow ? slugOf(full) + '/phone' : full.id === pages[0]?.id ? '' : slugOf(full)
    location.hash = h
    if (!h) history.replaceState(null, '', location.pathname + location.search)
    hash = pageHash = h
  }
  // switch between a page and its phone version (on narrow screens this
  // device remembers the choice)
  function showFull() {
    if (narrow) phoneChoice.set(true)
    goto(fullPage)
  }
  function showPhone() {
    if (narrow) phoneChoice.set(false)
    goto(phonePage)
  }

  // the phone version's own choices: hidden items and groups, groups that
  // start folded, and its own sizes
  let arranged = $derived(onPhonePage && page && st ? arrange(st.groups, page.phoneOf!, page.arrange) : null)
  let hiddenTiles = $derived(arranged?.hiddenTiles ?? new Set<number>())
  let newTiles = $derived(arranged?.newTiles ?? new Set<number>())
  let hiddenGroups = $derived(new Set(arranged?.groups.filter((g) => g.hidden).map((g) => g.id) ?? []))
  let foldedGroups = $derived(new Set(arranged?.groups.filter((g) => g.folded).map((g) => g.id) ?? []))
  let newGroups = $derived(new Set(arranged?.groups.filter((g) => g.isNew).map((g) => g.id) ?? []))
  /** folded here: the phone version's default, turned around on this device */
  function isShut(g: Group) {
    return foldedGroups.has(g.id) !== device.folded.includes(g.id)
  }

  // Keep a local, mutable copy of this page's groups for drag & drop.
  $effect(() => {
    const g = store.state?.groups
    const pid = page?.id
    if (!g || dragging) return
    if (arranged) layout = structuredClone($state.snapshot(arranged.groups)).map(({ isNew, hidden, folded, ...x }) => x) as Group[]
    else layout = structuredClone($state.snapshot(g)).filter((x) => x.pageId === pid) as Group[]
  })

  // on phones the page bar scrolls: keep the page you're on in view
  let pageBar = $state<HTMLElement>()
  $effect(() => {
    void page?.id
    // centre it in the bar (sideways only: the page itself doesn't move)
    requestAnimationFrame(() => {
      const tab = pageBar?.querySelector<HTMLElement>('.pagetab.active')
      if (pageBar && tab && pageBar.scrollWidth > pageBar.clientWidth) pageBar.scrollLeft = tab.offsetLeft - (pageBar.clientWidth - tab.offsetWidth) / 2
    })
  })

  let showHost = $derived(!!st?.settings.widgets.host && (st.authed || st.hostVisible) && page?.look?.host !== false)
  // Widgets placed in a group (on any page) leave the side column.
  let placed = $derived(new Set(st?.placed ?? []))
  // Other users' own widgets stay out of the side column (admins still see
  // them in Settings → Widgets).
  let pluginWidgets = $derived(
    (st?.widgets ?? []).filter((w) => !placed.has('plugin:' + w.id) && (!w.owner || w.owner === store.me)),
  )
  let sideHost = $derived(showHost && !placed.has('host'))
  let hasSidebar = $derived((page?.sidebar ?? true) && (sideHost || pluginWidgets.length > 0))
  let privateWidgets = $derived(new Set((st?.widgets ?? []).filter((w) => w.private).map((w) => 'plugin:' + w.id)))

  function widgetVisible(ref: string) {
    if (ref === 'host') return showHost
    return !!st?.widgets.some((w) => 'plugin:' + w.id === ref)
  }

  // Widgets that can still be added to a group (edit mode).
  let addable = $derived.by(() => {
    const out: { ref: string; label: string }[] = []
    // as the server allows: plugin admins anything; otherwise host stats and
    // the dashboard's widgets on its own pages (with Edit), your own widgets,
    // and widgets visitors may see anyway
    const all = store.can('plugins')
    const shared = !page?.owner && store.can('edit')
    if (st?.settings.widgets.host && (all || shared)) out.push({ ref: 'host', label: 'Host stats' })
    const seen: Record<string, number> = {}
    for (const w of st?.widgets ?? []) {
      if (w.owner ? w.owner !== store.me : !all && !shared && w.private) continue
      const base = w.title || w.name || w.plugin
      seen[base] = (seen[base] ?? 0) + 1
      out.push({ ref: 'plugin:' + w.id, label: seen[base] > 1 ? `${base} (${seen[base]})` : base })
    }
    return out.filter((o) => !placed.has(o.ref))
  })

  // Apps set to hide while down: hidden after 2 failed checks, and also
  // while no check has answered yet (so they don't show, then vanish).
  function offline(t: Tile): boolean {
    if (!t.hideDown || !t.ping || t.widget) return false
    const h = store.health[t.id]
    return !h || (!h.up && (h.fails ?? 1) >= 2)
  }
  /** "N offline" tapped: show the hidden apps of this page */
  let showOffline = $state(false)
  let offlineCount = $derived(store.editHere ? 0 : layout.reduce((n, g) => n + g.tiles.filter(offline).length, 0))

  let filtered = $derived.by(() => {
    if (store.editHere) return layout // indexes must match layout for drag & drop
    const q = appQuery.trim().toLowerCase()
    if (!q)
      return layout
        .map((g) => {
          if (hiddenGroups.has(g.id)) return null
          const tiles = g.tiles.filter((t) => (!t.widget || widgetVisible(t.widget)) && (showOffline || !offline(t)) && !hiddenTiles.has(t.id))
          // a group whose apps are all hidden hides its heading too
          return tiles.length || !g.tiles.some(offline) ? { ...g, tiles } : null
        })
        .filter((g) => g !== null)
    // search looks through every page; groups from other pages say which page
    const pageName = new Map(pages.map((p) => [p.id, p.name]))
    return (st?.groups ?? [])
      .map((g) => ({
        ...g,
        name: g.pageId !== fullPage?.id && pages.length > 1 ? `${pageName.get(g.pageId)} · ${g.name}` : g.name,
        tiles: g.tiles.filter((t) => !t.widget && [t.name, t.description, t.url].some((v) => v.toLowerCase().includes(q))),
      }))
      .filter((g) => g.tiles.length)
      .sort((a, b) => Number(b.pageId === fullPage?.id) - Number(a.pageId === fullPage?.id))
  })

  // ---- grid geometry: columns follow the page width ----
  const GAP = 14
  let groupsW = $state(0)
  let tileMin = $derived(innerW <= 900 || onPhonePage ? 100 : ap?.tileSize === 's' ? 94 : ap?.tileSize === 'l' ? 146 : 118)
  let rowH = $derived.by(() => {
    const desc = ap?.descriptions ?? true
    if (innerW <= 600 || onPhonePage) return desc ? 112 : 96 // phones: two columns of shorter tiles
    if (ap?.tileSize === 's') return 96
    if (ap?.tileSize === 'l') return desc ? 172 : 148
    return desc ? 138 : 114
  })
  // phones: apps in two columns, widgets the full width at their content's
  // height; the sizes set on a wider screen stay for wider screens
  // a phone version always shows the phone layout (on a desktop: a preview
  // at phone width, for editing)
  let phone = $derived(innerW <= 600 || onPhonePage)
  let cols = $derived(phone ? (groupsW >= 2 * tileMin + GAP ? 2 : 1) : Math.max(1, Math.floor((groupsW + GAP) / (tileMin + GAP))))
  let cellW = $derived(cols > 0 ? (groupsW - (cols - 1) * GAP) / cols : tileMin)

  function cellsOf(t: Tile): [number, number] {
    const m = /^(\d)x(\d)$/.exec(t.size ?? '')
    return m ? [Number(m[1]), Number(m[2])] : [1, 1]
  }
  function span(t: Tile, g?: Group) {
    const [w, h] = cellsOf(t)
    // phones: widgets the full width and as tall as their content, apps one row
    if (phone) return t.widget ? 'grid-column: 1 / -1' : g?.layout ? '' : `grid-column: span ${Math.min(w, cols)}`
    // list and compact groups: apps take one cell, widgets the full width
    if (g?.layout) return t.widget ? `grid-column: 1 / -1; height: ${h * rowH + (h - 1) * GAP}px` : ''
    return `grid-column: span ${Math.min(w, cols)}; grid-row: span ${h}`
  }
  // move an app or widget one place within its group (phones: no dragging needed)
  function moveTile(gi: number, ti: number, dir: -1 | 1) {
    const tiles = layout[gi].tiles
    const j = ti + dir
    if (j < 0 || j >= tiles.length) return
    ;[tiles[ti], tiles[j]] = [tiles[j], tiles[ti]]
    dragging = true // keep this order on screen until it's saved
    saveOrder()
  }
  async function setLayout(g: Group, layout: string) {
    await store.run(() => api.put(`/api/groups/${g.id}`, { name: '', layout }))
  }
  function resizing(gi: number, ti: number, w: number, h: number) {
    dragging = true
    layout[gi].tiles[ti].size = w === 1 && h === 1 ? '' : `${w}x${h}`
  }
  async function commitSize(t: Tile) {
    await store.run(() => api.put(`/api/tiles/${t.id}/size`, { size: t.size ?? '' }))
    dragging = false
  }
  async function addWidget(g: Group, ref: string) {
    if (!ref) return
    const size = cols >= 3 ? '3x2' : `${Math.min(2, cols)}x2`
    await store.run(() => api.post('/api/tiles', { groupId: g.id, widget: ref, size, name: '' }))
  }
  async function unplaceWidget(t: Tile) {
    await store.run(() => api.del(`/api/tiles/${t.id}`), 'Moved back to the sidebar')
  }

  let greeting = $derived.by(() => {
    if (ap?.greeting) return ap.greeting
    const h = hourIn(now, ap ?? {})
    return h < 5 ? 'Good night' : h < 12 ? 'Good morning' : h < 18 ? 'Good afternoon' : 'Good evening'
  })

  const defaultBg = 'radial-gradient(ellipse at 20% 0%, #2b3a67 0%, #141a2b 45%, #0b0e15 100%)'
  function bgCss(w: string): string {
    w = w.trim()
    if (!w || isVideo(w)) return defaultBg
    if (/^(linear|radial|conic)-gradient\(/.test(w)) return w
    if (/^#[0-9a-f]{3,8}$/i.test(w)) return w
    return `center / cover no-repeat url("${encodeURI(w).replace(/"/g, '%22')}")`
  }
  // A video wallpaper plays unless this device switched video off or the
  // browser can't play it; then the fallback (or the default) shows.
  let videoFailed = $state(false)
  $effect(() => {
    void ap?.wallpaper
    videoFailed = false
  })
  let showVideo = $derived(isVideo(ap?.wallpaper) && device.videoOn && !videoFailed)
  let wallpaperCss = $derived.by(() => {
    const w = ap?.wallpaper ?? ''
    return isVideo(w) ? bgCss(ap?.fallback ?? '') : bgCss(w)
  })

  // weather next to the date (from the server, which asks Open-Meteo)
  let weather = $state<WeatherNow | null>(null)
  async function loadWeather() {
    if (!st?.settings.weather?.enabled) return void (weather = null)
    try {
      weather = await api.get<WeatherNow>('/api/weather')
    } catch {
      weather = null
    }
  }
  $effect(() => {
    void st?.settings.weather?.enabled
    void st?.settings.weather?.lat
    void st?.settings.weather?.units
    loadWeather()
    return every(loadWeather, 10 * 60000)
  })
  let weatherText = $derived.by(() => {
    if (!weather || page?.look?.weather === false) return ''
    const w = weatherLook(weather.code, weather.day)
    return `${w.icon} ${Math.round(weather.temp)}°${w.text ? ' ' + w.text : ''}`
  })
  // greeting and date under the clock
  let line = $derived(ap?.clock ? [ap.showGreeting !== false ? greeting : '', formatDate(now, ap)].filter(Boolean).join(' · ') : '')
  let weatherTitle = $derived(
    weather ? `${weather.place ? weather.place + ': ' : ''}today ${Math.round(weather.low)}° to ${Math.round(weather.high)}°${weather.units === 'fahrenheit' ? 'F' : 'C'} · Open-Meteo` : '',
  )

  // Apply theme + accent to :root.
  $effect(() => {
    if (!ap) return
    document.documentElement.dataset.theme = ap.theme
    document.documentElement.style.setProperty('--accent', ap.accent || '#4f8cff')
    document.title = st?.settings.title || 'CasaDash'
  })

  onMount(() => {
    const onHash = () => {
      hash = decodeURIComponent(location.hash.slice(1))
      if (!isSettings(hash)) pageHash = hash
    }
    window.addEventListener('hashchange', onHash)
    store.load().then(() => {
      // first run, or back from a single sign-on that failed
      if (store.state?.needsSetup || new URLSearchParams(location.search).has('login_error')) store.loginOpen = true
    })
    store.loadHealth()
    const h = every(() => store.loadHealth(), 15000)
    const c = setInterval(() => (now = new Date()), 1000)
    const r = every(() => !store.editing && !dragging && store.load(), 60000)
    return () => {
      window.removeEventListener('hashchange', onHash)
      h()
      clearInterval(c)
      r()
    }
  })

  function onKey(e: KeyboardEvent) {
    const tag = (e.target as HTMLElement)?.tagName
    if (e.key === '/' && tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
      e.preventDefault()
      searchEl?.focus()
    }
  }

  function submitSearch(e: Event) {
    e.preventDefault()
    const q = query.trim()
    if (!q) return
    const matches = hit.explicit ? [] : filtered.flatMap((g) => g.tiles)
    if (matches.length === 1 && matches[0].url) {
      window.open(matches[0].url, matches[0].newTab ? '_blank' : '_self', 'noopener')
    } else if (hit.engine && (hit.q || !hit.explicit)) {
      window.open(searchUrl(hit.engine, hit.q), '_blank', 'noopener')
    } else {
      return // a shortcut without a query, or no web search set up
    }
    query = ''
  }

  // ---- drag & drop (tiles, across groups) ----
  function consider(gi: number, e: CustomEvent<DndEvent<Tile>>) {
    dragging = true
    layout[gi].tiles = e.detail.items
  }
  async function finalize(gi: number, e: CustomEvent<DndEvent<Tile>>) {
    layout[gi].tiles = e.detail.items
    // finalize fires on both source and target zone; save once the drop settles
    queueMicrotask(saveOrder)
  }
  let saveTimer: ReturnType<typeof setTimeout>
  function saveOrder() {
    clearTimeout(saveTimer)
    saveTimer = setTimeout(async () => {
      if (onPhonePage) await saveArrangement()
      else {
        const order = layout.map((g) => ({ groupId: g.id, tileIds: g.tiles.map((t) => t.id) }))
        await store.run(() => api.put('/api/order', order))
      }
      dragging = false
    }, 50)
  }
  // ---- phone version: its own order, hidden items, folded groups, sizes ----
  function phoneSizes(): Record<string, string> {
    const out: Record<string, string> = {}
    for (const [k, v] of Object.entries(page?.arrange?.sizes ?? {})) out[k] = v
    return out
  }
  async function saveArrangement(change: { hidden?: Set<number>; hiddenGroups?: Set<number>; folded?: Set<number>; sizes?: Record<string, string> } = {}) {
    if (!page?.phoneOf) return
    const a = arrangementOf(layout, change.hidden ?? hiddenTiles, change.hiddenGroups ?? hiddenGroups, change.folded ?? foldedGroups, change.sizes ?? phoneSizes())
    await store.run(() => api.put(`/api/pages/${page!.id}/arrange`, a))
  }
  function toggled<T>(set: Set<T>, v: T): Set<T> {
    const n = new Set(set)
    if (n.has(v)) n.delete(v)
    else n.add(v)
    return n
  }
  const hideTile = (t: Tile) => saveArrangement({ hidden: toggled(hiddenTiles, t.id) })
  const hideGroup = (g: Group) => saveArrangement({ hiddenGroups: toggled(hiddenGroups, g.id) })
  const foldGroup = (g: Group) => saveArrangement({ folded: toggled(foldedGroups, g.id) })
  function widenTile(t: Tile) {
    const sizes = phoneSizes()
    sizes[String(t.id)] = cellsOf(t)[0] >= 2 ? '1x1' : '2x1'
    return saveArrangement({ sizes })
  }
  async function makePhoneVersion() {
    if (!fullPage) return
    if (phonePage) return showPhone()
    if (
      !(await ask(`Make a phone version of "${fullPage.name}"?\n\nPhones open it instead of this page. It shows the same apps and widgets (change one and it changes on both), in an order of its own where you can also hide things. Visitors and shared users see it when they see this page.`,))
    )
      return
    const p = await store.run(() => api.post<Page>(`/api/pages/${fullPage!.id}/phone`, {}), 'Phone version made: arrange it for phones')
    if (p) {
      if (narrow) phoneChoice.set(false)
      goto(p)
    }
  }
  async function removePhoneVersion() {
    if (!page?.phoneOf || !fullPage) return
    if (!(await ask({ text: `Remove "${page.name}"? Phones show "${fullPage.name}" again. Its apps and widgets stay on "${fullPage.name}".`, ok: 'Remove', danger: true }))) return
    const id = page.id
    if (await store.run(() => api.del(`/api/pages/${id}`), 'Phone version removed')) goto(fullPage)
  }
  function moveGroup(i: number, d: number) {
    const j = i + d
    if (j < 0 || j >= layout.length) return
    ;[layout[i], layout[j]] = [layout[j], layout[i]]
    saveOrder()
  }

  async function renameGroup(g: Group, name: string) {
    name = name.trim()
    if (!name || name === g.name) return
    await store.run(() => api.put(`/api/groups/${g.id}`, { name }))
  }
  async function deleteGroup(g: Group) {
    const both = onPhonePage ? ` from "${fullPage?.name}" and its phone version (to leave it out on phones only, hide it with the eye)` : phonePage ? ' (from the phone version too)' : ''
    if (!(await ask({ text: `Delete group "${g.name}"${g.tiles.length ? ` and its ${g.tiles.length} app(s)` : ''}${both}?`, ok: 'Delete', danger: true }))) return
    await store.run(() => api.del(`/api/groups/${g.id}`), 'Group deleted')
  }
  async function addGroup() {
    const name = prompt('Group name')
    if (name?.trim()) await store.run(() => api.post('/api/groups', { name: name.trim(), pageId: page?.id ?? 0 }))
  }

  // ---- page management (edit mode) ----
  async function addPage(own: boolean) {
    const name = prompt(own ? 'Name of your new page' : 'Name of the new page')
    if (!name?.trim()) return
    const msg = own ? `Page "${name.trim()}" added: only you (and admins) can see it until you share it` : `Page "${name.trim()}" added: only logged-in users with access see it until you tick "Visible without login"`
    const p = await store.run(() => api.post<Page>('/api/pages', { name: name.trim(), own }), msg)
    if (p) goto(p)
  }
  async function updatePage(p: Page, change: Partial<Page>) {
    await store.run(() => api.put(`/api/pages/${p.id}`, { name: change.name ?? '', public: change.public, sidebar: change.sidebar, shared: change.shared }))
  }
  let reportOpen = $state(false)

  // Each new toast is shown again, so it lands above any dialog opened since.
  let toastBox = $state<HTMLDivElement>()
  $effect(() => {
    if (!toastBox || !store.toasts.length) return
    if (toastBox.matches(':popover-open')) toastBox.hidePopover()
    toastBox.showPopover()
  })
  // sharing: everyone logged in, groups or single users
  let sharing = $state<{ page: Page; targets: { id: string; name: string }[]; chosen: string[] } | null>(null)
  async function openShare(p: Page) {
    const targets = await store.run(() => api.get<{ id: string; name: string }[]>('/api/share'))
    if (targets) sharing = { page: p, targets, chosen: [...(p.shared ?? [])] }
  }
  async function saveShare() {
    if (!sharing) return
    await updatePage(sharing.page, { shared: sharing.chosen })
    sharing = null
  }
  async function renamePage(p: Page, name: string) {
    name = name.trim()
    if (!name || name === p.name) return
    await updatePage(p, { name })
    if (p.phoneOf) return
    hash = slugOf({ ...p, name })
    location.hash = p.id === pages[0]?.id ? '' : hash
  }
  async function duplicatePage(p: Page) {
    const copy = await store.run(() => api.post<Page>(`/api/pages/${p.id}/duplicate`, {}), `Copied "${p.name}"`)
    if (copy) goto(copy)
  }
  async function deletePage(p: Page) {
    const groups = (st?.groups ?? []).filter((g) => g.pageId === p.id)
    const apps = groups.reduce((n, g) => n + g.tiles.filter((t) => !t.widget).length, 0)
    const ph = phoneFor.get(p.id)
    if (!(await ask({ text: `Delete page "${p.name}"${groups.length ? ` with its ${groups.length} group(s) and ${apps} app(s)` : ''}${ph ? `, and its phone version "${ph.name}"` : ''}? This can't be undone.`, ok: 'Delete', danger: true }))) return
    if (await store.run(() => api.del(`/api/pages/${p.id}`), 'Page deleted')) goto(pages.find((x) => x.id !== p.id))
  }
  async function movePage(i: number, d: number) {
    const j = i + d
    if (j < 0 || j >= pages.length) return
    const ids = pages.map((p) => p.id)
    ;[ids[i], ids[j]] = [ids[j], ids[i]]
    await store.run(() => api.put('/api/pages/order', ids), j === 0 ? 'This is the home page now' : undefined)
    goto(pages.find((p) => p.id === ids[j]))
  }

  // swipe left/right on a phone to change page
  let touch: { x: number; y: number } | null = null
  function onTouchStart(e: TouchEvent) {
    // only on the apps area, so sideways-scrolling things (page tabs, widgets) keep working
    const onApps = (e.target as HTMLElement | null)?.closest?.('.groups')
    touch = store.editing || !onApps || e.touches.length !== 1 ? null : { x: e.touches[0].clientX, y: e.touches[0].clientY }
  }
  function onTouchEnd(e: TouchEvent) {
    if (!touch || pages.length < 2 || !fullPage) return
    const dx = e.changedTouches[0].clientX - touch.x
    const dy = e.changedTouches[0].clientY - touch.y
    touch = null
    if (Math.abs(dx) < 70 || Math.abs(dy) > Math.abs(dx) / 2) return
    const i = pages.findIndex((p) => p.id === fullPage?.id)
    goto(pages[i + (dx < 0 ? 1 : -1)])
  }
  async function deleteTile(t: Tile) {
    const both = onPhonePage ? ` It goes from "${fullPage?.name}" too. To leave it out on phones only, hide it with the eye.` : phonePage ? ' It goes from the phone version too.' : ''
    if (!(await ask({ text: `Remove ${t.name}?${both}`, ok: 'Remove', danger: true }))) return
    await store.run(() => api.del(`/api/tiles/${t.id}`), `Removed ${t.name}`)
  }

  $effect(() => {
    store.pageEditable = store.editsPage(page)
  })

  // one edit-mode session is one entry in the change history
  $effect(() => {
    setBatch(store.editing ? 'edit-' + Date.now().toString(36) + Math.random().toString(36).slice(2, 8) : '')
  })

  function toggleEdit() {
    store.requireAuth(() => {
      if (!store.canEdit) return
      store.editing = !store.editing
      query = ''
    })
  }
</script>

<svelte:window onkeydown={onKey} bind:innerWidth={innerW} ontouchstart={onTouchStart} ontouchend={onTouchEnd} />

<!-- a new wallpaper (another page's) fades in over the old one; only the
     current page's video exists, so only it plays -->
{#key wallpaperCss + '|' + (showVideo ? ap!.wallpaper : '')}
  <div class="bg" transition:fade={{ duration: 450 }} style="background:{wallpaperCss}; filter: blur({ap?.blur ?? 0}px); inset: {-(ap?.blur ?? 0) * 2}px">
    {#if showVideo}
      <VideoWallpaper src={ap!.wallpaper.trim()} paused={ap!.videoPaused} onerror={() => (videoFailed = true)} />
    {/if}
  </div>
{/key}
<div class="dim" style="background: rgba(5,8,14,{(ap?.dim ?? 25) / 100})"></div>

{#if store.error && !st}
  <div class="center glass fatal">
    <h2>Can't reach CasaDash</h2>
    <p class="muted">{store.error}</p>
    <button class="btn" onclick={() => store.load()}>Retry</button>
  </div>
{:else if st && settingsRoute && st.authed}
  <SettingsPage route={hash} />
{:else if st}
  <div class="page" class:phone class:phonepreview={onPhonePage && !narrow} style="--row: {rowH}px; --gap: {GAP}px; --cols: {cols}" class:tile-s={ap?.tileSize === 's'} class:tile-l={ap?.tileSize === 'l'}>
    <header class="top">
      <h1 class="sr-only">{st.settings.title || 'CasaDash'}</h1>
      {#if ap?.brand !== false}
        <div class="brand">
          {#if ap?.logo}<AppIcon icon={ap.logo} name={st.settings.title} size={28} />{:else}<img src="/favicon.svg" alt="" />{/if}
          {#if st.settings.title}<span>{st.settings.title}</span>{/if}
        </div>
      {/if}
      <div class="spacer"></div>
      {#if st.authed && !store.isAdmin}
        <button class="icon-btn" title="Report a problem to the admin" aria-label="Report a problem" onclick={() => (reportOpen = true)}><Icon name="flag" /></button>
      {/if}
      {#if store.isAdmin}
        <!-- always there for the admin: the network scan lives in this panel -->
        <button class="icon-btn" title="Detected apps (Docker, plugins, network scan)" aria-label="Detected apps" onclick={() => (store.dockerOpen = true)}><Icon name="box" /></button>
        <NotifyBell />
      {/if}
      {#if st.authed && store.canEdit}
        <button class="icon-btn" class:active={store.editing} title={store.editing ? 'Done editing' : 'Edit dashboard'} aria-label={store.editing ? 'Done editing' : 'Edit dashboard'} onclick={toggleEdit}>
          <Icon name={store.editing ? 'check' : 'edit'} />
        </button>
      {/if}
      {#if st.authed}
        {@const who = st.user ? st.user.displayName || st.user.name : ''}
        {#if store.can('edit') || store.isAdmin || store.can('own_pages')}
          <button class="icon-btn wideonly" title="Appearance" aria-label="Appearance" onclick={() => store.openSettings('look')}><Icon name="brush" /></button>
        {/if}
        <button class="icon-btn" title="Settings" aria-label="Settings" onclick={() => store.openSettings()}><Icon name="gear" /></button>
        <button class="icon-btn" title={who ? `Your account (${who})` : 'Your account'} aria-label={who ? `Account (${who})` : 'Account'} onclick={() => store.openSettings('account')}>
          {#if st.user?.avatar}<img class="me" src={st.user.avatar} alt="" />{:else}<Icon name="user" />{/if}
        </button>
      {:else}
        <button class="icon-btn" title="Log in" aria-label="Log in" onclick={() => (store.loginOpen = true)}><Icon name="lock" /></button>
      {/if}
    </header>

    {#if ap?.clock || searchOn || weatherText}
      <section class="hero">
        {#if ap?.clock}
          <div class="time">{formatTime(now, ap)}</div>
        {/if}
        {#if line || weatherText}
          <div class="greet">
            {line}{#if weatherText}{line ? ' · ' : ''}<span class="weather" title={weatherTitle}>{weatherText}</span>{/if}
          </div>
        {/if}
        {#if searchOn}
          <form class="search glass" onsubmit={submitSearch}>
            <Icon name="search" />
            <input
              bind:this={searchEl}
              type="search"
              placeholder={engines.def ? 'Search apps or the web…   ( / )' : 'Search apps…   ( / )'}
              bind:value={query}
              aria-label="Search"
              onfocus={() => (searchFocus = true)}
              onblur={() => (searchFocus = false)}
            />
            {#if hit.explicit && hit.engine}
              <span class="engine-tag" title="Enter searches {hit.engine.name}">{hit.engine.name}</span>
            {/if}
            {#if hints.length}
              <div class="engine-hints glass" role="group" aria-label="Search shortcuts">
                {#each hints as e (e.id)}
                  <button
                    type="button"
                    onmousedown={(ev) => ev.preventDefault()}
                    onclick={() => {
                      query = e.shortcut + ' '
                      searchEl?.focus()
                    }}><code>{e.shortcut}</code> {e.name}</button
                  >
                {/each}
              </div>
            {/if}
          </form>
        {/if}
      </section>
    {/if}

    {#if pages.length > 1 || store.editing}
      <nav class="pagetabs" aria-label="Pages" bind:this={pageBar}>
        {#each pages as p (p.id)}
          <a
            href={p.id === pages[0].id ? '#' : '#' + slugOf(p)}
            class="pagetab glass"
            class:active={p.id === fullPage?.id}
            aria-current={p.id === fullPage?.id ? 'page' : undefined}
            onclick={(e) => {
              e.preventDefault()
              goto(p)
            }}
          >
            {p.name}
            {#if st.authed && p.owner}<span class="lock" title={p.owner === store.me ? (p.shared?.length ? 'Your own page, shared' : 'Your own page: only you (and admins) see it') : `${st.owners?.[p.owner] ?? 'Someone'}’s own page`}><Icon name={p.shared?.length ? 'share' : 'user'} /></span>
            {:else if st.authed && !p.public && p.shared?.length}<span class="lock" title="Not public: shared with some users or groups, and seen by people who edit the dashboard"><Icon name="share" /></span>
            {:else if st.authed && !p.public}<span class="lock" title="Not public: only people who edit the dashboard, and admins, see it"><Icon name="lock" /></span>{/if}
          </a>
        {/each}
        {#if store.editing}
          {#if store.can('edit')}<button class="pagetab glass add" title="A page of the shared dashboard" onclick={() => addPage(false)}><Icon name="plus" /> Page</button>{/if}
          {#if store.can('own_pages')}<button class="pagetab glass add" title="A page of your own: only you see it, unless you share it" onclick={() => addPage(true)}><Icon name="plus" /> My page</button>{/if}
        {/if}
      </nav>
    {/if}

    {#if store.editing && !store.editHere}
      {@const ownerName = page?.owner ? (st?.owners?.[page.owner] ?? 'Someone') : ''}
      <div class="editbar glass">
        <Icon name="lock" />
        <span class="hint">
          {#if page?.owner && store.isAdmin}{ownerName}’s own page: only they change it. You can remove it.
          {:else if page?.owner}{ownerName}’s own page: only they change it.
          {:else}This page isn’t yours to change.{/if}
        </span>
        <span class="spacer"></span>
        {#if page?.owner && store.isAdmin}<button class="btn small danger" onclick={() => deletePage(page!)}><Icon name="trash" /> Remove</button>{/if}
        {#if store.can('own_pages')}<button class="btn small" onclick={() => addPage(true)}><Icon name="plus" /> My page</button>{/if}
        <button class="btn small primary" onclick={toggleEdit}>Done</button>
      </div>
    {/if}
    {#if store.editHere}
      <div class="editbar glass">
        <Icon name="edit" />
        <span class="hint"
          >{#if onPhonePage}<strong>Phone version of {fullPage?.name}.</strong> Same apps and widgets, own order: hold to drag or use the arrows; the eye hides something on phones only.
          {:else}{phone ? 'Hold an app to drag it, or use its arrows.' : 'Edit mode: drag to reorder or move between groups, drag a corner to resize.'}{/if}</span
        >
        <span class="spacer"></span>
        <button class="btn small" onclick={() => (store.tileEditor = { tile: {} })}><Icon name="plus" /> App</button>
        <button class="btn small" onclick={addGroup}><Icon name="plus" /> Group</button>
        <button class="btn small primary" onclick={toggleEdit}>Done</button>
      </div>
      {#if page?.phoneOf}
        <div class="pagebar glass">
          <Icon name="phone" />
          <input class="pname" value={page.name} onchange={(e) => renamePage(page!, (e.target as HTMLInputElement).value)} aria-label="Name of the phone version" />
          <span class="muted small" title="Visitors and shared users see it whenever they may see the full page">Seen by whoever sees {fullPage?.name}</span>
          <label class="check" title="Show the column of widgets on the phone version">
            <input type="checkbox" role="switch" checked={page.sidebar} onchange={(e) => updatePage(page!, { sidebar: (e.target as HTMLInputElement).checked })} /> Side column
          </label>
          <span class="spacer"></span>
          <button class="btn small" title="Edit the full page" onclick={showFull}>Full page</button>
          <button class="mini danger" title="Remove the phone version (its apps stay on the full page)" onclick={removePhoneVersion}><Icon name="trash" /></button>
        </div>
      {:else if page}
        {@const pi = pages.findIndex((p) => p.id === page!.id)}
        <div class="pagebar glass">
          <input class="pname" value={page.name} onchange={(e) => renamePage(page!, (e.target as HTMLInputElement).value)} aria-label="Page name" />
          {#if store.can('edit') || store.isAdmin}
            <label class="check" title="Visitors who aren't logged in can see this page, with the addresses its apps and widgets link to. Apps and widgets marked private stay hidden.">
              <input type="checkbox" role="switch" checked={page.public} onchange={(e) => updatePage(page!, { public: (e.target as HTMLInputElement).checked })} /> Visible without login
            </label>
          {/if}
          <button class="mini" title="Share this page with users or groups" onclick={() => openShare(page!)}><Icon name="share" />{page.shared?.length ? ' ' + page.shared.length : ''}</button>
          <label class="check" title="Show the column of widgets on this page">
            <input type="checkbox" role="switch" checked={page.sidebar} onchange={(e) => updatePage(page!, { sidebar: (e.target as HTMLInputElement).checked })} /> Side column
          </label>
          <span class="spacer"></span>
          {#if pi === 0}<span class="muted small">Home page</span>{/if}
          <button class="mini" title="Move left (the first page is the home page)" onclick={() => movePage(pi, -1)} disabled={pi === 0}>←</button>
          <button class="mini" title="Move right" onclick={() => movePage(pi, 1)} disabled={pi === pages.length - 1}>→</button>
          <button class="mini" title={phonePage ? `Edit the phone version (${phonePage.name})` : 'Make a phone version: the same apps, arranged for phones'} onclick={makePhoneVersion}
            ><Icon name="phone" />{phonePage ? ' Phone' : ''}</button
          >
          <button class="mini" title="Duplicate this page" onclick={() => duplicatePage(page!)}><Icon name="copy" /></button>
          <button class="mini danger" title={pages.length === 1 ? 'The last page stays' : 'Delete this page'} onclick={() => deletePage(page!)} disabled={pages.length === 1}><Icon name="trash" /></button>
        </div>
      {/if}
    {/if}

    <main class:with-side={hasSidebar}>
      {#if hasSidebar}
        <aside aria-label="Widgets">
          <h2 class="sr-only">Widgets</h2>
          {#if sideHost}<HostWidget />{/if}
          {#each pluginWidgets as w (w.id)}<PluginWidget {w} />{/each}
        </aside>
      {/if}

      <div class="groups" bind:clientWidth={groupsW}>
        {#if !page}
          <div class="empty glass">
            <h2>{st.settings.title}</h2>
            <p class="muted">Nothing here is shared with visitors. Log in to see the dashboard.</p>
            <div class="row"><button class="btn primary" onclick={() => (store.loginOpen = true)}><Icon name="lock" /> Log in</button></div>
          </div>
        {:else if layout.length === 0 && !query}
          <div class="empty glass">
            {#if !store.editsPage(page)}
              <h2>Nothing here yet</h2>
              {#if page.owner && page.owner !== store.me}
                <p class="muted">{st.owners?.[page.owner] ?? 'Someone'} hasn’t added anything to their page yet.</p>
              {:else if st.authed && store.can('own_pages')}
                <p class="muted">You can make a page of your own: turn on edit mode and use <strong>+ My page</strong>.</p>
              {/if}
            {:else if pages.length === 1 && (st.groups ?? []).length === 0}
              <h2>Welcome to {st.settings.title}</h2>
              <p class="muted">Your dashboard is empty. Add your first app or import your homepage config.</p>
            {:else}
              <h2>{page.name} is empty</h2>
              <p class="muted">Add a group, then apps or widgets to it.</p>
            {/if}
            {#if store.canEdit && store.pageEditable}
              <div class="row">
                <button class="btn primary" onclick={() => store.requireAuth(() => (store.tileEditor = { tile: {} }))}><Icon name="plus" /> Add app</button>
                <button class="btn" onclick={addGroup}><Icon name="plus" /> Add group</button>
                {#if store.isAdmin}
                  <button class="btn" onclick={() => store.requireAuth(() => store.openSettings('backup'))}><Icon name="upload" /> Import from homepage</button>
                {/if}
              </div>
            {/if}
          </div>
        {/if}

        {#each filtered as g, gi (g.id)}
          <section class="group" class:hiddenhere={store.editHere && hiddenGroups.has(g.id)}>
            <div class="ghead">
              {#if store.editHere}
                <input class="gname-input" value={g.name} onchange={(e) => renameGroup(g, (e.target as HTMLInputElement).value)} aria-label="Group name" />
                <button class="mini" title="Move up" onclick={() => moveGroup(gi, -1)} disabled={gi === 0}>↑</button>
                <button class="mini" title="Move down" onclick={() => moveGroup(gi, 1)} disabled={gi === layout.length - 1}>↓</button>
                {#if onPhonePage}
                  {#if newGroups.has(g.id)}<span class="newbadge" title="Added to {fullPage?.name} after the phone version was arranged">New</span>{/if}
                  <button class="mini" class:on={hiddenGroups.has(g.id)} title={hiddenGroups.has(g.id) ? 'Hidden on phones: show it' : 'Hide this group on phones'} aria-label={hiddenGroups.has(g.id) ? `Show ${g.name} on phones` : `Hide ${g.name} on phones`} onclick={() => hideGroup(g)}><Icon name={hiddenGroups.has(g.id) ? 'eyeoff' : 'eye'} /></button>
                  <button class="mini" class:on={foldedGroups.has(g.id)} title={foldedGroups.has(g.id) ? 'Starts folded on phones: start open' : 'Start folded on phones'} aria-label="Start {g.name} folded" onclick={() => foldGroup(g)}><Icon name="chevron" /></button>
                {/if}
                <select class="glayout" value={g.layout ?? ''} title="How this group shows its apps" aria-label="Layout of {g.name}" onchange={(e) => setLayout(g, (e.target as HTMLSelectElement).value)}>
                  <option value="">Tiles</option>
                  <option value="list">List</option>
                  <option value="compact">Compact</option>
                </select>
                <button class="mini danger" title="Delete group" onclick={() => deleteGroup(g)}><Icon name="trash" /></button>
              {:else}
                {@const apps = g.tiles.filter((t) => !t.widget).length}
                {@const shut = (onPhonePage ? isShut(g) : device.folded.includes(g.id)) && !appQuery.trim()}
                <h2>
                  <button class="fold" class:shut aria-expanded={!shut} title={shut ? 'Show' : 'Fold (on this device)'} onclick={() => device.toggleFold(g.id)}>
                    {g.name}<Icon name="chevron" />
                  </button>
                </h2>
                {#if apps}<span class="count">{apps}</span>{/if}
              {/if}
            </div>
            {#if store.editHere}
              <div
                class="grid"
                class:list={g.layout === 'list'}
                class:compact={g.layout === 'compact'}
                use:dndzone={{
                  items: layout[gi].tiles,
                  flipDurationMs: FLIP,
                  type: 'tile',
                  dropTargetStyle: { outline: '2px dashed var(--accent)', borderRadius: '18px' },
                  // touch: hold a moment to drag, so a swipe still scrolls the page
                  delayTouchStart: 350,
                }}
                onconsider={(e) => consider(gi, e)}
                onfinalize={(e) => finalize(gi, e)}
              >
                {#each layout[gi].tiles as t, ti (t.id)}
                  {@const [w, h] = cellsOf(t)}
                  <div class="item" class:hiddenhere={hiddenTiles.has(t.id)} style={span(t, g)} animate:flip={{ duration: FLIP }}>
                    {#if newTiles.has(t.id)}<span class="newbadge item-new" title="Added to {fullPage?.name} after the phone version was arranged">New</span>{/if}
                    {#if t.private || (t.widget && privateWidgets.has(t.widget))}
                      <span class="lockbadge" title="Private: hidden from visitors and from users who can’t edit the dashboard (on your own page: only you)"><Icon name="lock" /></span>
                    {/if}
                    {#if t.widget}
                      <GridWidget ref={t.widget} visible={widgetVisible(t.widget)} onremove={() => unplaceWidget(t)} />
                    {:else}
                      <TileCard tile={t} cells={[Math.min(w, cols), phone ? 1 : h]} layout={g.layout ?? ''} onedit={() => (store.tileEditor = { tile: t })} ondelete={() => deleteTile(t)} />
                    {/if}
                    {#if phone}
                      <div class="moves" class:app={!t.widget}>
                        <button class="mini" title="Move earlier" aria-label="Move earlier" disabled={ti === 0} onclick={() => moveTile(gi, ti, -1)}><Icon name="up" /></button>
                        <button class="mini" title="Move later" aria-label="Move later" disabled={ti === layout[gi].tiles.length - 1} onclick={() => moveTile(gi, ti, 1)}><Icon name="down" /></button>
                      </div>
                      {#if onPhonePage}
                        {@const label = t.name || 'this widget'}
                        <div class="moves phoneopts" class:app={!t.widget}>
                          <button class="mini" class:on={hiddenTiles.has(t.id)} title={hiddenTiles.has(t.id) ? 'Hidden on phones: show it' : 'Hide on phones (stays on the full page)'} aria-label={hiddenTiles.has(t.id) ? `Show ${label} on phones` : `Hide ${label} on phones`} onclick={() => hideTile(t)}><Icon name={hiddenTiles.has(t.id) ? 'eyeoff' : 'eye'} /></button>
                          {#if !t.widget && !g.layout && cols > 1}<button class="mini" class:on={w >= 2} title={w >= 2 ? 'One column wide on phones' : 'Two columns wide on phones'} aria-label={w >= 2 ? `Make ${label} narrow on phones` : `Make ${label} wide on phones`} onclick={() => widenTile(t)}><Icon name="wide" /></button>{/if}
                        </div>
                      {/if}
                    {:else if !g.layout}<ResizeHandle
                      w={Math.min(w, cols)}
                      {h}
                      maxW={Math.min(4, cols)}
                      minW={t.widget ? Math.min(2, cols) : 1}
                      minH={t.widget ? 2 : 1}
                      {cellW}
                      cellH={rowH}
                      gap={GAP}
                      onchange={(nw, nh) => resizing(gi, ti, nw, nh)}
                      oncommit={() => commitSize(layout[gi].tiles[ti])}
                    />{/if}
                  </div>
                {/each}
              </div>
              <div class="addrow">
                <button class="addtile" onclick={() => (store.tileEditor = { tile: {}, groupId: g.id })}><Icon name="plus" /> Add app to {g.name}</button>
                {#if addable.length}
                  <select
                    class="addtile"
                    aria-label="Add a widget to {g.name}"
                    value=""
                    onchange={(e) => {
                      const el = e.target as HTMLSelectElement
                      addWidget(g, el.value)
                      el.value = ''
                    }}
                  >
                    <option value="" disabled>+ Add widget…</option>
                    {#each addable as a (a.ref)}<option value={a.ref}>{a.label}</option>{/each}
                  </select>
                {/if}
              </div>
            {:else if !(onPhonePage ? isShut(g) : device.folded.includes(g.id)) || appQuery.trim()}
              <div class="grid" class:list={g.layout === 'list'} class:compact={g.layout === 'compact'}>
                {#each g.tiles as t (t.id)}
                  {@const [w, h] = cellsOf(t)}
                  <div class="item" style={span(t, g)}>
                    {#if t.widget}
                      <GridWidget ref={t.widget} visible={true} onremove={() => {}} />
                    {:else}
                      <TileCard tile={t} cells={[Math.min(w, cols), phone ? 1 : h]} layout={g.layout ?? ''} onedit={() => {}} ondelete={() => {}} />
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
          </section>
        {/each}

        {#if offlineCount && !appQuery.trim()}
          <button class="offline-note" onclick={() => (showOffline = !showOffline)} aria-pressed={showOffline}>
            {showOffline ? 'Hide offline apps' : `${offlineCount} offline ${offlineCount === 1 ? 'app' : 'apps'} hidden · show`}
          </button>
        {/if}

        {#if !store.editing && !query.trim() && (onPhonePage || (narrow && phonePage))}
          <button class="offline-note" onclick={onPhonePage ? showFull : showPhone}>
            {onPhonePage ? (narrow ? 'Show the full page on this device' : `Phone version of ${fullPage?.name} · back to the full page`) : 'Show the phone version'}
          </button>
        {/if}

        {#if appQuery && filtered.length === 0 && !hints.length}
          <p class="muted noresult">No apps match “{appQuery}”.{engines.def ? ` Press Enter to search ${engines.def.name}.` : ''}</p>
        {/if}
      </div>
    </main>
  </div>
{/if}

{#if store.loginOpen}<LoginModal onclose={() => (store.loginOpen = false)} />{/if}
{#if store.settingsOpen}<SettingsDrawer onclose={() => (store.settingsOpen = false)} />{/if}
{#if store.dockerOpen}<DockerPanel onclose={() => (store.dockerOpen = false)} />{/if}
{#if store.isAdmin}<ActionRequests />{/if}
{#if reportOpen}<ReportModal page={page?.name ?? ''} onclose={() => (reportOpen = false)} />{/if}
{#if sharing}<ShareModal name={sharing.page.name} targets={sharing.targets} bind:chosen={sharing.chosen} onsave={saveShare} onclose={() => (sharing = null)} />{/if}
{#if store.tileEditor}
  <TileEditor tile={store.tileEditor.tile} groupId={store.tileEditor.groupId} onclose={() => (store.tileEditor = null)} />
{/if}

<AskDialog />
<div class="toasts" popover="manual" bind:this={toastBox} aria-live="polite">
  {#each store.toasts as t (t.id)}
    <div class="toast glass {t.kind}">{t.text}</div>
  {/each}
</div>

<style>
  .me {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    object-fit: cover;
  }
  .bg {
    position: fixed;
    z-index: -2;
    transition: filter 0.3s;
  }
  .dim {
    position: fixed;
    inset: 0;
    z-index: -1;
    transition: background 0.45s;
  }
  /* phones: Appearance is reached through Settings, the title keeps its room */
  @media (max-width: 600px) {
    .wideonly {
      display: none;
    }
  }
  .page {
    max-width: 1500px;
    margin: 0 auto;
    /* an app installed on a phone draws under the status bar and notch */
    padding: calc(18px + env(safe-area-inset-top)) max(28px, env(safe-area-inset-right)) calc(60px + env(safe-area-inset-bottom))
      max(28px, env(safe-area-inset-left));
    --tile: 118px;
  }
  .page.tile-s {
    --tile: 94px;
  }
  .page.tile-l {
    --tile: 146px;
  }
  .top {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .brand {
    display: flex;
    align-items: center;
    min-width: 0; /* a long title shrinks rather than pushing the buttons off-screen */
    gap: 10px;
    font-weight: 700;
    font-size: 17px;
    text-shadow: 0 1px 8px rgba(0, 0, 0, 0.35);
  }
  .brand img {
    width: 28px;
    height: 28px;
    flex: none;
  }
  .brand > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .top > :global(*) {
    flex-shrink: 0;
  }
  .top > .brand {
    flex-shrink: 1;
  }
  @media (max-width: 420px) {
    .top {
      gap: 6px;
    }
    .top :global(.icon-btn) {
      width: 36px;
      height: 36px;
    }
  }
  .hero {
    text-align: center;
    margin: 26px auto 30px;
    text-shadow: 0 2px 18px rgba(0, 0, 0, 0.35);
  }
  .time {
    font-size: clamp(48px, 8vw, 84px);
    font-weight: 250;
    letter-spacing: -2px;
    line-height: 1;
    font-variant-numeric: tabular-nums;
  }
  .weather {
    white-space: nowrap;
    cursor: default;
  }
  .greet {
    margin-top: 8px;
    font-size: 17px;
    opacity: 0.9;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 10px;
    max-width: 560px;
    margin: 24px auto 0;
    padding: 0 18px;
    border-radius: 999px;
    text-shadow: none;
  }
  .search :global(svg) {
    width: 18px;
    height: 18px;
    opacity: 0.7;
  }
  .search {
    position: relative;
  }
  .engine-tag {
    flex: none;
    font-size: 12px;
    padding: 3px 9px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--accent) 30%, transparent);
  }
  .engine-hints {
    position: absolute;
    top: calc(100% + 6px);
    left: 0;
    right: 0;
    z-index: 30;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px;
    border-radius: 16px;
    background: var(--glass-strong);
  }
  .engine-hints button {
    border: none;
    background: color-mix(in srgb, currentColor 10%, transparent);
    color: inherit;
    border-radius: 999px;
    padding: 5px 11px;
    font-size: 13px;
    cursor: pointer;
  }
  .engine-hints button:hover,
  .engine-hints button:focus-visible {
    background: color-mix(in srgb, currentColor 20%, transparent);
  }
  .engine-hints code {
    opacity: 0.75;
    margin-right: 2px;
  }
  .search input {
    flex: 1;
    border: none;
    background: none;
    outline: none;
    padding: 13px 0;
    font-size: 15px;
  }
  .editbar {
    display: flex;
    flex-wrap: wrap; /* phones: the buttons go under the hint */
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    margin-bottom: 18px;
    font-size: 14px;
    position: sticky;
    top: 10px;
    z-index: 10;
  }
  .editbar .hint {
    flex: 1 1 220px;
  }
  /* phones: one solid bar (nothing shows through it), the hint small above the buttons */
  .phone .editbar {
    background: var(--solid);
    gap: 6px 8px;
    padding: 8px 10px;
    top: max(6px, env(safe-area-inset-top));
  }
  .phone .editbar .hint {
    flex-basis: 100%;
    font-size: 12.5px;
    color: var(--text-dim);
  }
  .phone .editbar > :global(svg) {
    display: none;
  }
  .editbar .spacer {
    display: none;
  }
  .editbar :global(svg) {
    width: 16px;
    height: 16px;
  }
  .pagetabs {
    display: flex;
    gap: 8px;
    justify-content: center;
    flex-wrap: wrap;
    margin: 20px auto 22px;
  }
  /* only tucked up into the clock and search block's bottom margin when that
     block is there: a page can hide all of it, then the tabs sit under the header */
  .hero + .pagetabs {
    margin-top: -12px;
  }
  .top + main {
    margin-top: 20px;
  }
  .pagetab {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 7px 16px;
    border-radius: 999px;
    font-size: 14px;
    color: inherit;
    text-decoration: none;
    cursor: pointer;
    white-space: nowrap;
    border: 1px solid var(--glass-border);
  }
  .pagetab.active {
    /* a darker shade, so white text stays readable on light accents */
    background: color-mix(in srgb, var(--accent) 75%, #000);
    border-color: color-mix(in srgb, var(--accent) 75%, #000);
    color: #fff;
  }
  .pagetab.add {
    border-style: dashed;
    font: inherit;
    font-size: 14px;
  }
  .pagetab :global(svg) {
    width: 13px;
    height: 13px;
  }
  .lock {
    display: inline-flex;
    opacity: 0.8;
  }
  .pagebar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px 14px;
    padding: 10px 14px;
    margin: -8px 0 18px;
    font-size: 14px;
  }
  .pagebar > :global(svg) {
    width: 18px;
    height: 18px;
    flex: none;
    color: var(--accent);
  }
  .pname {
    max-width: 220px;
    font-weight: 650;
  }
  .lockbadge {
    position: absolute;
    top: 6px;
    left: 6px;
    z-index: 3;
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: 7px;
    background: rgba(0, 0, 0, 0.45);
  }
  .lockbadge :global(svg) {
    width: 12px;
    height: 12px;
  }
  main {
    display: grid;
    gap: 26px;
  }
  main.with-side {
    grid-template-columns: 320px 1fr;
    align-items: start;
  }
  aside {
    display: flex;
    flex-direction: column;
    gap: 16px;
    position: sticky;
    top: 16px;
    max-height: calc(100vh - 32px);
    overflow-y: auto;
  }
  .groups {
    min-width: 0;
  }
  .group {
    margin-bottom: 28px;
  }
  .ghead {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 4px 12px;
  }
  .ghead h2 {
    margin: 0;
    font-size: 16px;
    font-weight: 650;
    text-shadow: 0 1px 8px rgba(0, 0, 0, 0.4);
  }
  .fold {
    all: unset;
    display: inline-flex;
    align-items: center;
    min-height: 24px; /* a big enough tap target (WCAG 2.5.8) */
    gap: 4px;
    cursor: pointer;
    border-radius: 6px;
  }
  .fold :global(svg) {
    width: 14px;
    height: 14px;
    opacity: 0;
    transition:
      opacity 0.15s,
      transform 0.15s;
  }
  .fold:hover :global(svg),
  .fold:focus-visible :global(svg),
  .fold.shut :global(svg) {
    opacity: 0.7;
  }
  .fold.shut :global(svg) {
    transform: rotate(-90deg);
  }
  @media (hover: none) {
    .fold :global(svg) {
      opacity: 0.5;
    }
  }
  .count {
    font-size: 12px;
    padding: 1px 8px;
    border-radius: 99px;
    background: var(--glass);
    color: var(--text-dim);
  }
  .gname-input {
    font-weight: 650;
    flex: 0 1 280px;
    min-width: 0;
    width: auto;
    background: var(--glass) !important;
  }
  .mini {
    width: 30px;
    height: 30px;
    display: grid;
    place-items: center;
    border-radius: 9px;
    border: 1px solid var(--glass-border);
    background: var(--glass);
    cursor: pointer;
  }
  .mini:disabled {
    opacity: 0.35;
  }
  .mini.danger:hover {
    background: var(--crit);
  }
  .mini :global(svg) {
    width: 14px;
    height: 14px;
  }
  .grid.list {
    grid-template-columns: repeat(auto-fill, minmax(min(280px, 100%), 1fr));
    grid-auto-rows: auto;
    gap: 8px;
  }
  .grid.list :global(.item) {
    height: 46px;
  }
  .grid.compact {
    grid-template-columns: repeat(auto-fill, minmax(84px, 1fr));
    grid-auto-rows: auto;
    gap: 8px;
  }
  .grid.compact :global(.item) {
    height: 74px;
  }
  .glayout {
    flex: none;
    width: auto;
    padding: 3px 6px;
    font-size: 12px;
    border-radius: 8px;
  }
  .grid {
    display: grid;
    /* as many columns as the script worked out, so a wide app or widget
       never adds columns past the screen's edge */
    grid-template-columns: repeat(var(--cols, 1), minmax(0, 1fr));
    grid-auto-rows: var(--row);
    grid-auto-flow: row dense;
    gap: var(--gap);
    min-height: 60px;
  }
  .item {
    position: relative;
    min-width: 0;
    min-height: 0;
  }
  /* phones: rows as tall as what's in them (widgets fit their content, up
     to most of the screen, and scroll inside beyond that) */
  .phone .grid:not(.list):not(.compact) {
    grid-auto-rows: minmax(var(--row), auto);
  }
  .phone .grid .item {
    max-height: 75vh;
    max-height: 75dvh;
  }
  .moves {
    position: absolute;
    bottom: 6px;
    right: 6px;
    z-index: 3;
    display: flex;
    gap: 6px;
  }
  /* apps: stacked on the left edge, clear of the name and the icon */
  .moves.app {
    flex-direction: column;
    top: 6px;
    left: 6px;
    right: auto;
    bottom: auto;
  }
  .moves.app .mini {
    width: 30px;
    height: 30px;
  }
  .phone .item .lockbadge {
    top: auto;
    bottom: 6px;
  }
  .moves .mini {
    width: 34px;
    height: 34px;
    background: rgba(0, 0, 0, 0.55);
    color: #fff;
  }
  .addrow {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  select.addtile {
    width: auto;
    color: inherit;
  }
  .addtile {
    margin-top: 10px;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px 14px;
    border-radius: 12px;
    border: 1px dashed var(--glass-border);
    background: var(--glass);
    cursor: pointer;
    font-size: 13px;
  }
  .addtile:hover {
    border-color: var(--accent);
  }
  .addtile :global(svg) {
    width: 14px;
    height: 14px;
  }
  .empty {
    padding: 40px;
    text-align: center;
  }
  .empty .row {
    justify-content: center;
  }
  .empty :global(svg) {
    width: 16px;
    height: 16px;
  }
  .offline-note {
    display: block;
    margin: 4px auto 0;
    padding: 5px 12px;
    border-radius: 999px;
    border: 1px solid var(--glass-border);
    background: var(--glass);
    backdrop-filter: blur(12px);
    color: var(--text-dim);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
  }
  .offline-note:hover {
    color: var(--text);
  }
  /* a phone version on a wider screen: shown at phone width, to arrange it */
  .phonepreview main {
    max-width: 430px;
    margin-inline: auto;
    grid-template-columns: 1fr;
  }
  .phonepreview aside {
    position: static;
    max-height: none;
    order: 2;
  }
  .hiddenhere {
    opacity: 0.45;
  }
  .newbadge {
    padding: 1px 7px;
    border-radius: 999px;
    background: var(--accent);
    color: #fff;
    font-size: 11px;
    font-weight: 600;
  }
  .item-new {
    position: absolute;
    top: 6px;
    left: 50%;
    transform: translateX(-50%);
    z-index: 3;
  }
  .mini.on {
    color: var(--accent);
  }
  /* phone version: hide and width, on the bottom edge (apps: right, under
     the edit buttons; widgets: left, across from the arrows) */
  .moves.phoneopts {
    flex-direction: row;
    top: auto;
    bottom: 6px;
    left: 6px;
    right: auto;
  }
  .moves.phoneopts.app {
    left: auto;
    right: 6px;
  }
  .noresult {
    text-align: center;
  }
  .center {
    max-width: 420px;
    margin: 20vh auto;
    padding: 30px;
    text-align: center;
  }
  /* a popover, so the browser puts it above open dialogs (the "top layer") */
  .toasts {
    position: fixed;
    inset: auto;
    margin: 0;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    overflow: visible;
    bottom: calc(20px + env(safe-area-inset-bottom));
    left: 50%;
    transform: translateX(-50%);
    display: flex;
    flex-direction: column;
    gap: 8px;
    z-index: 100;
    pointer-events: none;
  }
  .toast {
    padding: 10px 18px;
    border-radius: 12px;
    background: var(--glass-strong);
    font-size: 14px;
    animation: up 0.2s ease;
  }
  .toast.err {
    border-color: var(--crit);
    color: var(--crit);
  }
  @keyframes up {
    from {
      transform: translateY(10px);
      opacity: 0;
    }
  }
  @media (max-width: 900px) {
    main.with-side {
      grid-template-columns: 1fr;
    }
    aside {
      position: static;
      max-height: none;
      order: 2;
    }
    .page {
      padding: calc(14px + env(safe-area-inset-top)) max(14px, env(safe-area-inset-right)) calc(40px + env(safe-area-inset-bottom))
        max(14px, env(safe-area-inset-left));
    }
    .pagetabs {
      flex-wrap: nowrap;
      justify-content: flex-start;
      overflow-x: auto;
      scrollbar-width: none;
      margin: 14px -14px 18px;
      padding: 0 14px;
      /* faded edges: there is more to scroll to */
      mask-image: linear-gradient(to right, transparent, #000 14px, #000 calc(100% - 28px), transparent);
      -webkit-mask-image: linear-gradient(to right, transparent, #000 14px, #000 calc(100% - 28px), transparent);
    }
    .hero + .pagetabs {
      margin-top: -14px;
    }
    .page {
      --tile: 100px;
    }
  }
</style>
