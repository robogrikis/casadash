<script lang="ts">
  import { onMount } from 'svelte'
  import { dndzone, type DndEvent } from 'svelte-dnd-action'
  import { flip } from 'svelte/animate'
  import { api, type Group, type Tile } from './lib/api'
  import { store } from './lib/store.svelte'
  import { formatDate, formatTime, hourIn } from './lib/time'
  import DockerPanel from './components/DockerPanel.svelte'
  import GridWidget from './components/GridWidget.svelte'
  import ResizeHandle from './components/ResizeHandle.svelte'
  import HostWidget from './components/HostWidget.svelte'
  import Icon from './components/Icon.svelte'
  import LoginModal from './components/LoginModal.svelte'
  import PluginWidget from './components/PluginWidget.svelte'
  import PulseWidget from './components/PulseWidget.svelte'
  import SettingsDrawer from './components/SettingsDrawer.svelte'
  import TileCard from './components/TileCard.svelte'
  import TileEditor from './components/TileEditor.svelte'
  import VideoWallpaper from './components/VideoWallpaper.svelte'
  import { isVideo } from './lib/wallpaper'

  const FLIP = 180

  let layout = $state<Group[]>([])
  let dragging = false
  let query = $state('')
  let now = $state(new Date())
  let searchEl = $state<HTMLInputElement>()

  // Keep a local, mutable copy of the groups for drag & drop.
  $effect(() => {
    const g = store.state?.groups
    if (g && !dragging) layout = structuredClone($state.snapshot(g)) as Group[]
  })

  let st = $derived(store.state)
  let ap = $derived(st?.settings.appearance)
  let showHost = $derived(!!st?.settings.widgets.host && (st.settings.widgets.public || st.authed))
  let showPulse = $derived(!!st?.settings.widgets.pulse && (st.settings.widgets.public || st.authed))
  // Widgets placed in a group leave the sidebar.
  let placed = $derived(new Set(layout.flatMap((g) => g.tiles.filter((t) => t.widget).map((t) => t.widget!))))
  let pluginWidgets = $derived((st?.widgets ?? []).filter((w) => !placed.has('plugin:' + w.id)))
  let sideHost = $derived(showHost && !placed.has('host'))
  let sidePulse = $derived(showPulse && !placed.has('pulse'))
  let hasSidebar = $derived(sideHost || sidePulse || pluginWidgets.length > 0)

  function widgetVisible(ref: string) {
    if (ref === 'host') return showHost
    if (ref === 'pulse') return showPulse
    return !!st?.widgets.some((w) => 'plugin:' + w.id === ref)
  }

  // Widgets that can still be added to a group (edit mode).
  let addable = $derived.by(() => {
    const out: { ref: string; label: string }[] = []
    if (st?.settings.widgets.host) out.push({ ref: 'host', label: 'Host stats' })
    if (st?.settings.widgets.pulse) out.push({ ref: 'pulse', label: 'Pulse' })
    const seen: Record<string, number> = {}
    for (const w of st?.widgets ?? []) {
      const base = w.title || w.name || w.plugin
      seen[base] = (seen[base] ?? 0) + 1
      out.push({ ref: 'plugin:' + w.id, label: seen[base] > 1 ? `${base} (${seen[base]})` : base })
    }
    return out.filter((o) => !placed.has(o.ref))
  })

  let filtered = $derived.by(() => {
    if (store.editing) return layout // indexes must match layout for drag & drop
    const q = query.trim().toLowerCase()
    const base = layout.map((g) => ({ ...g, tiles: g.tiles.filter((t) => !t.widget || widgetVisible(t.widget)) }))
    if (!q) return base
    return base
      .map((g) => ({
        ...g,
        tiles: g.tiles.filter((t) => !t.widget && [t.name, t.description, t.url].some((v) => v.toLowerCase().includes(q))),
      }))
      .filter((g) => g.tiles.length)
  })

  // ---- grid geometry: columns follow the page width ----
  const GAP = 14
  let groupsW = $state(0)
  let innerW = $state(1200)
  let tileMin = $derived(innerW <= 900 ? 100 : ap?.tileSize === 's' ? 94 : ap?.tileSize === 'l' ? 146 : 118)
  let rowH = $derived.by(() => {
    const desc = ap?.descriptions ?? true
    if (ap?.tileSize === 's') return 96
    if (ap?.tileSize === 'l') return desc ? 172 : 148
    return desc ? 138 : 114
  })
  let cols = $derived(Math.max(1, Math.floor((groupsW + GAP) / (tileMin + GAP))))
  let cellW = $derived(cols > 0 ? (groupsW - (cols - 1) * GAP) / cols : tileMin)

  function cellsOf(t: Tile): [number, number] {
    const m = /^(\d)x(\d)$/.exec(t.size ?? '')
    return m ? [Number(m[1]), Number(m[2])] : [1, 1]
  }
  function span(t: Tile) {
    const [w, h] = cellsOf(t)
    return `grid-column: span ${Math.min(w, cols)}; grid-row: span ${h}`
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

  let wallpaperCss = $derived.by(() => {
    const w = ap?.wallpaper?.trim() ?? ''
    if (!w || isVideo(w)) return 'radial-gradient(ellipse at 20% 0%, #2b3a67 0%, #141a2b 45%, #0b0e15 100%)'
    if (/^(linear|radial|conic)-gradient\(/.test(w)) return w
    return `center / cover no-repeat url("${encodeURI(w).replace(/"/g, '%22')}")`
  })

  // Apply theme + accent to :root.
  $effect(() => {
    if (!ap) return
    document.documentElement.dataset.theme = ap.theme
    document.documentElement.style.setProperty('--accent', ap.accent || '#4f8cff')
    document.title = st?.settings.title || 'CasaDash'
  })

  onMount(() => {
    store.load().then(() => {
      if (store.state?.needsSetup) store.loginOpen = true
    })
    store.loadHealth()
    const h = setInterval(() => store.loadHealth(), 15000)
    const c = setInterval(() => (now = new Date()), 1000)
    const r = setInterval(() => !store.editing && !dragging && store.load(), 60000)
    return () => {
      clearInterval(h)
      clearInterval(c)
      clearInterval(r)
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
    const matches = filtered.flatMap((g) => g.tiles)
    if (matches.length === 1 && matches[0].url) {
      window.open(matches[0].url, matches[0].newTab ? '_blank' : '_self', 'noopener')
    } else {
      const p = st?.settings.search.provider || 'https://duckduckgo.com/?q={q}'
      window.open(p.replace('{q}', encodeURIComponent(q)), '_blank', 'noopener')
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
      const order = layout.map((g) => ({ groupId: g.id, tileIds: g.tiles.map((t) => t.id) }))
      await store.run(() => api.put('/api/order', order))
      dragging = false
    }, 50)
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
    if (!confirm(`Delete group "${g.name}"${g.tiles.length ? ` and its ${g.tiles.length} app(s)` : ''}?`)) return
    await store.run(() => api.del(`/api/groups/${g.id}`), 'Group deleted')
  }
  async function addGroup() {
    const name = prompt('Group name')
    if (name?.trim()) await store.run(() => api.post('/api/groups', { name: name.trim() }))
  }
  async function deleteTile(t: Tile) {
    if (!confirm(`Remove ${t.name}?`)) return
    await store.run(() => api.del(`/api/tiles/${t.id}`), `Removed ${t.name}`)
  }

  function toggleEdit() {
    store.requireAuth(() => {
      store.editing = !store.editing
      query = ''
    })
  }
</script>

<svelte:window onkeydown={onKey} bind:innerWidth={innerW} />

<div class="bg" style="background:{wallpaperCss}; filter: blur({ap?.blur ?? 0}px); inset: {-(ap?.blur ?? 0) * 2}px">
  {#if isVideo(ap?.wallpaper)}
    <VideoWallpaper src={ap!.wallpaper.trim()} paused={ap!.videoPaused} />
  {/if}
</div>
<div class="dim" style="background: rgba(5,8,14,{(ap?.dim ?? 25) / 100})"></div>

{#if store.error && !st}
  <div class="center glass fatal">
    <h2>Can't reach CasaDash</h2>
    <p class="muted">{store.error}</p>
    <button class="btn" onclick={() => store.load()}>Retry</button>
  </div>
{:else if st}
  <div class="page" style="--row: {rowH}px; --gap: {GAP}px" class:tile-s={ap?.tileSize === 's'} class:tile-l={ap?.tileSize === 'l'}>
    <header class="top">
      <div class="brand">
        <img src="/favicon.svg" alt="" />
        <span>{st.settings.title}</span>
      </div>
      <div class="spacer"></div>
      {#if st.authed && st.settings.widgets.docker}
        <button class="icon-btn" title="Docker" onclick={() => (store.dockerOpen = true)}><Icon name="box" /></button>
      {/if}
      <button class="icon-btn" class:active={store.editing} title={store.editing ? 'Done editing' : 'Edit dashboard'} onclick={toggleEdit}>
        <Icon name={store.editing ? 'check' : 'edit'} />
      </button>
      <button class="icon-btn" title="Settings" onclick={() => store.requireAuth(() => (store.settingsOpen = true))}><Icon name="gear" /></button>
      <button class="icon-btn" title={st.authed ? 'Logged in' : 'Log in'} onclick={() => (st.authed ? (store.settingsOpen = true) : (store.loginOpen = true))}>
        <Icon name={st.authed ? 'unlock' : 'lock'} />
      </button>
    </header>

    {#if ap?.clock || st.settings.search.enabled}
      <section class="hero">
        {#if ap?.clock}
          {@const date = formatDate(now, ap)}
          <div class="time">{formatTime(now, ap)}</div>
          <div class="greet">{greeting}{date ? ' · ' + date : ''}</div>
        {/if}
        {#if st.settings.search.enabled}
          <form class="search glass" onsubmit={submitSearch}>
            <Icon name="search" />
            <input bind:this={searchEl} type="search" placeholder="Search apps or the web…   ( / )" bind:value={query} aria-label="Search" />
          </form>
        {/if}
      </section>
    {/if}

    {#if store.editing}
      <div class="editbar glass">
        <Icon name="edit" />
        <span>Edit mode: drag to reorder or move between groups, drag a corner to resize.</span>
        <span class="spacer"></span>
        <button class="btn small" onclick={() => (store.tileEditor = { tile: {} })}><Icon name="plus" /> App</button>
        <button class="btn small" onclick={addGroup}><Icon name="plus" /> Group</button>
        <button class="btn small primary" onclick={toggleEdit}>Done</button>
      </div>
    {/if}

    <main class:with-side={hasSidebar}>
      {#if hasSidebar}
        <aside>
          {#if sideHost}<HostWidget />{/if}
          {#if sidePulse}<PulseWidget />{/if}
          {#each pluginWidgets as w (w.id)}<PluginWidget {w} />{/each}
        </aside>
      {/if}

      <div class="groups" bind:clientWidth={groupsW}>
        {#if layout.length === 0}
          <div class="empty glass">
            <h2>Welcome to {st.settings.title}</h2>
            <p class="muted">Your dashboard is empty. Add your first app or import your homepage config.</p>
            <div class="row">
              <button class="btn primary" onclick={() => store.requireAuth(() => (store.tileEditor = { tile: {} }))}><Icon name="plus" /> Add app</button>
              <button class="btn" onclick={() => store.requireAuth(() => (store.settingsOpen = true))}><Icon name="upload" /> Import from homepage</button>
            </div>
          </div>
        {/if}

        {#each filtered as g, gi (g.id)}
          <section class="group">
            <div class="ghead">
              {#if store.editing}
                <input class="gname-input" value={g.name} onchange={(e) => renameGroup(g, (e.target as HTMLInputElement).value)} aria-label="Group name" />
                <button class="mini" title="Move up" onclick={() => moveGroup(gi, -1)} disabled={gi === 0}>↑</button>
                <button class="mini" title="Move down" onclick={() => moveGroup(gi, 1)} disabled={gi === layout.length - 1}>↓</button>
                <button class="mini danger" title="Delete group" onclick={() => deleteGroup(g)}><Icon name="trash" /></button>
              {:else}
                <h2>{g.name}</h2>
                {@const apps = g.tiles.filter((t) => !t.widget).length}
                {#if apps}<span class="count">{apps}</span>{/if}
              {/if}
            </div>
            {#if store.editing}
              <div
                class="grid"
                use:dndzone={{ items: layout[gi].tiles, flipDurationMs: FLIP, type: 'tile', dropTargetStyle: { outline: '2px dashed var(--accent)', borderRadius: '18px' } }}
                onconsider={(e) => consider(gi, e)}
                onfinalize={(e) => finalize(gi, e)}
              >
                {#each layout[gi].tiles as t, ti (t.id)}
                  {@const [w, h] = cellsOf(t)}
                  <div class="item" style={span(t)} animate:flip={{ duration: FLIP }}>
                    {#if t.widget}
                      <GridWidget ref={t.widget} visible={widgetVisible(t.widget)} onremove={() => unplaceWidget(t)} />
                    {:else}
                      <TileCard tile={t} cells={[Math.min(w, cols), h]} onedit={() => (store.tileEditor = { tile: t })} ondelete={() => deleteTile(t)} />
                    {/if}
                    <ResizeHandle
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
                    />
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
            {:else}
              <div class="grid">
                {#each g.tiles as t (t.id)}
                  {@const [w, h] = cellsOf(t)}
                  <div class="item" style={span(t)}>
                    {#if t.widget}
                      <GridWidget ref={t.widget} visible={true} onremove={() => {}} />
                    {:else}
                      <TileCard tile={t} cells={[Math.min(w, cols), h]} onedit={() => {}} ondelete={() => {}} />
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
          </section>
        {/each}

        {#if query && filtered.length === 0}
          <p class="muted noresult">No apps match “{query}”. Press Enter to search the web.</p>
        {/if}
      </div>
    </main>
  </div>
{/if}

{#if store.loginOpen}<LoginModal onclose={() => (store.loginOpen = false)} />{/if}
{#if store.settingsOpen}<SettingsDrawer onclose={() => (store.settingsOpen = false)} />{/if}
{#if store.dockerOpen}<DockerPanel onclose={() => (store.dockerOpen = false)} />{/if}
{#if store.tileEditor}
  <TileEditor tile={store.tileEditor.tile} groupId={store.tileEditor.groupId} onclose={() => (store.tileEditor = null)} />
{/if}

<div class="toasts" aria-live="polite">
  {#each store.toasts as t (t.id)}
    <div class="toast glass {t.kind}">{t.text}</div>
  {/each}
</div>

<style>
  .bg {
    position: fixed;
    z-index: -2;
    transition: filter 0.3s;
  }
  .dim {
    position: fixed;
    inset: 0;
    z-index: -1;
    transition: background 0.3s;
  }
  .page {
    max-width: 1500px;
    margin: 0 auto;
    padding: 18px 28px 60px;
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
    gap: 10px;
    font-weight: 700;
    font-size: 17px;
    text-shadow: 0 1px 8px rgba(0, 0, 0, 0.35);
  }
  .brand img {
    width: 28px;
    height: 28px;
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
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    margin-bottom: 18px;
    font-size: 14px;
    position: sticky;
    top: 10px;
    z-index: 10;
  }
  .editbar :global(svg) {
    width: 16px;
    height: 16px;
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
  .count {
    font-size: 12px;
    padding: 1px 8px;
    border-radius: 99px;
    background: var(--glass);
    color: var(--text-dim);
  }
  .gname-input {
    font-weight: 650;
    max-width: 280px;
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
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(var(--tile), 1fr));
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
  .noresult {
    text-align: center;
  }
  .center {
    max-width: 420px;
    margin: 20vh auto;
    padding: 30px;
    text-align: center;
  }
  .toasts {
    position: fixed;
    bottom: 20px;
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
      padding: 14px 14px 40px;
    }
    .page {
      --tile: 100px;
    }
  }
</style>
