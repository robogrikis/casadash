<script module lang="ts">
  import type { WidgetResult as Result } from '../lib/api'
  // what each widget showed last (in this tab only), so switching pages
  // shows it at once while it refreshes, instead of "Loading…"
  const last = new Map<string, Result>()
</script>

<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // Renders one plugin widget. Data comes from the server, which fetches
  // and caches it; this only polls the cached result. A plugin with its own
  // UI is drawn in a sandboxed iframe (opaque origin, strict CSP set by the
  // server) that gets the data via postMessage and can only ask for three
  // things back: its height, opening an http(s) link, and running one of
  // the plugin's declared actions (which the admin confirms first).
  import { onMount } from 'svelte'
  import { api, type PluginAction, type ReleasesData, type WidgetResult, type WidgetSummary } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { every, friendlyError, level } from '../lib/util'
  import AppIcon from './AppIcon.svelte'
  import { markdown } from '../lib/markdown'
  import ReleasesView from './ReleasesView.svelte'

  // preview: draw this result (the widget editor's live preview) instead of
  // asking the server; no polling, and a plugin's own UI isn't drawn
  let { w, preview }: { w: WidgetSummary; preview?: WidgetResult | null } = $props()
  // svelte-ignore state_referenced_locally
  const previewing = preview !== undefined // fixed for the component's life
  // keyed by who is signed in too, so nothing carries over to another login
  const cacheKey = () => `${store.state?.user?.id ?? 0}:${w.id}`
  let res = $state<WidgetResult | null>(previewing ? null : (last.get(cacheKey()) ?? null))
  $effect(() => {
    if (previewing) res = preview ?? null
  })
  let err = $state('')
  let frame = $state<HTMLIFrameElement>()
  let frameH = $state(120)
  // The frame stays invisible until the plugin has drawn data, so the
  // browser's empty (often white) frame never shows while it loads.
  let posted = false
  let drawn = $state(false)
  let running = $state('')

  async function tick() {
    try {
      res = await api.get<WidgetResult>(`/api/widgets/plugin/${encodeURIComponent(w.id)}`)
      last.set(cacheKey(), res)
      err = ''
    } catch (e) {
      err = (e as Error).message
    }
    post()
  }

  function theme() {
    const cs = getComputedStyle(document.documentElement)
    const v = (n: string) => cs.getPropertyValue(n).trim()
    return {
      mode: document.documentElement.dataset.theme === 'light' ? 'light' : 'dark',
      text: v('--text'),
      textDim: v('--text-dim'),
      accent: v('--accent'),
      ok: v('--ok'),
      warn: v('--warn'),
      crit: v('--crit'),
      border: v('--glass-border'),
    }
  }

  // send the latest data to the plugin's UI
  function post() {
    if (!frame?.contentWindow || !res) return
    const msg = {
      type: 'casadash:update',
      result: { ...res, data: undefined },
      data: res.data ?? null,
      theme: theme(),
      actions: (w.actions ?? []).map((a) => ({ id: a.id, label: a.label })),
    }
    frame.contentWindow.postMessage(JSON.parse(JSON.stringify(msg)), '*') // the frame's origin is opaque ("null")
    posted = true
  }

  function onMessage(e: MessageEvent) {
    if (!frame || e.source !== frame.contentWindow) return
    const m = e.data as { type?: string; height?: number; url?: string; action?: string }
    if (!m || typeof m !== 'object') return
    switch (m.type) {
      case 'casadash:ready':
        post()
        break
      case 'casadash:height':
        if (typeof m.height === 'number' && isFinite(m.height)) frameH = Math.max(40, Math.min(1500, Math.ceil(m.height)))
        if (posted) drawn = true
        break
      case 'casadash:open':
        try {
          const u = new URL(String(m.url))
          if (u.protocol === 'http:' || u.protocol === 'https:') window.open(u.href, '_blank', 'noopener,noreferrer')
        } catch {
          /* ignore */
        }
        break
      case 'casadash:action': {
        const a = w.actions?.find((x) => x.id === m.action)
        if (a) runAction(a)
        break
      }
    }
  }

  async function runAction(a: PluginAction) {
    if (!store.state?.authed || running) return
    if (!(await ask(a.confirm || `${a.label}?`))) return
    running = a.id
    try {
      const r = await api.post<WidgetResult>(`/api/widgets/plugin/${encodeURIComponent(w.id)}/action`, { action: a.id })
      store.toast(r.title || `${a.label}: done`)
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    running = ''
    tick()
  }

  // a widget was saved: reload (skips the first run; onMount loads)
  let seenRev = store.widgetRev
  $effect(() => {
    if (!previewing && store.widgetRev !== seenRev) {
      seenRev = store.widgetRev
      tick()
    }
  })
  onMount(() => {
    if (previewing) return
    tick()
    const stop = every(tick, 30_000)
    window.addEventListener('message', onMessage)
    const show = setTimeout(() => (drawn = true), 8000) // never hide a plugin UI for good
    return () => {
      stop()
      clearTimeout(show)
      window.removeEventListener('message', onMessage)
    }
  })

  // apps the plugin found to add (only sent to the admin); they are added
  // from the Detected apps panel, so the widget stays small
  let found = $derived.by(() => {
    if (!store.state?.authed) return 0
    const tiles = store.state.groups.flatMap((g) => g.tiles)
    const urls = new Set(tiles.map((t) => (t.url ?? '').toLowerCase().replace(/\/+$/, '')))
    return (res?.suggestions ?? []).filter((s) => !urls.has(s.url.toLowerCase().replace(/\/+$/, ''))).length
  })
  $effect(() => {
    if (previewing) return
    const has = found > 0
    if (!!store.suggesting[w.id] !== has) store.suggesting[w.id] = has
  })

  // list widgets: pictures that failed to load are left out (no placeholder)
  let broken = $state<Record<string, boolean>>({})
  let layout = $derived(res?.layout ?? 'list')
  let lines = $derived(Math.max(0, Math.min(3, res?.lines ?? 0)))
  let target = $derived(res?.sameTab ? undefined : '_blank')
  const metaOf = (it: { meta?: string; source?: string }) => [it.source, it.meta].filter(Boolean).join(' · ')
  const pic = (it: { image?: string }) => (it.image && it.image.startsWith('/api/') && !broken[it.image] ? it.image : '')

  let title = $derived(w.title || res?.title || w.name || w.plugin)
  let problem = $derived(err || res?.error || '')
  // Notes and Embed (CasaDash's own widgets): what they show is in data
  let note = $derived(res?.type === 'notes' ? String((res.data as { text?: string })?.text ?? '') : '')
  let embed = $derived.by(() => {
    if (res?.type !== 'embed' || !res.link) return null
    const d = (res.data ?? {}) as { height?: number; scripts?: boolean }
    let u: URL
    try {
      u = new URL(res.link)
    } catch {
      return null
    }
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return null
    // never this dashboard itself: scripts with its own origin would leave the sandbox
    if (u.origin === location.origin) return { src: '', height: 0, sandbox: '', self: true }
    return {
      src: u.href,
      height: d.height ?? 320,
      // scripts and its own logins (same-origin is the embedded site's origin, never CasaDash's);
      // never allow-top-navigation: it can't take over the dashboard
      // scripts off: same-origin alone is harmless (no script can use it) and lets the page load its own images
      sandbox: d.scripts === false ? 'allow-same-origin' : 'allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox',
      self: false,
    }
  })

</script>

<section class="glass widget plugin">
  <header>
    {#if w.icon}<span class="pi"><AppIcon icon={w.icon} name={title} size={18} /></span>{/if}
    <h3 title={title}>
      {#if res?.link}<a href={res.link} target="_blank" rel="noopener noreferrer">{title}</a>{:else}{title}{/if}
    </h3>
  </header>
  {#if problem}
    <p class="err-text small" title={store.state?.authed ? problem : undefined}>{friendlyError(problem)}</p>
  {/if}
  {#if res?.warning && !problem}
    <p class="muted small warning" title={res.warning}>⚠ {res.warning}</p>
  {/if}
  {#if w.ui && !previewing}
    <div class="frame">
      <iframe
        bind:this={frame}
        src="/api/widgets/plugin/{encodeURIComponent(w.id)}/ui"
        sandbox="allow-scripts"
        referrerpolicy="no-referrer"
        title={title}
        class:loading={!drawn}
        style="height: {frameH}px"
        onload={post}
      ></iframe>
      {#if !drawn && !err && !res?.error}<p class="muted small loading-note">Loading…</p>{/if}
    </div>
  {:else if err || res?.error}
    <!-- error shown above -->
  {:else if !res}
    <p class="muted small">Loading…</p>
  {:else}
    {#if res.stats?.length}
      <div class="stats">
        {#each res.stats as st, i (i)}
          <div class="stat">
            <div class="v">{st.value || '–'}</div>
            <div class="muted small">{st.label}</div>
          </div>
        {/each}
      </div>
    {/if}
    {#if res.meters?.length}
      <div class="meters">
        {#each res.meters as mt, i (i)}
          <div class="metric">
            <div class="label"><span>{mt.label}</span><span>{mt.value ?? `${mt.percent.toFixed(0)}%`}</span></div>
            <div class="bar"><i class={level(mt.percent)} style="width: {mt.percent}%"></i></div>
          </div>
        {/each}
      </div>
    {/if}
    {#if res.type === 'releases' && res.data}
      <ReleasesView
        widget={w.id}
        data={res.data as ReleasesData}
        onresult={(r) => {
          res = r
          last.set(cacheKey(), r)
        }}
      />
    {:else if res.type === 'notes'}
      {#if note.trim()}
        <div class="note">{@html markdown(note)}</div>
      {:else}
        <p class="muted small">Nothing written yet.</p>
      {/if}
    {:else if res.type === 'embed'}
      {#if !embed}
        <p class="muted small">No address set.</p>
      {:else if embed.self}
        <p class="muted small">This widget can't show CasaDash itself.</p>
      {:else}
        {#key embed.src + embed.sandbox}
          <iframe
            class="embed"
            src={embed.src}
            sandbox={embed.sandbox}
            referrerpolicy="no-referrer"
            loading="lazy"
            allow=""
            title={title}
            style="--h: {embed.height}px"
          ></iframe>
        {/key}
      {/if}
    {:else if res.type === 'links'}
      {#if !res.items?.length}<p class="muted small">No links yet.</p>{/if}
      <ul class="links">
        {#each res.items ?? [] as it, i (i)}
          <li>
            <a href={it.link} target="_blank" rel="noopener noreferrer" title={it.link}>
              <AppIcon icon={it.icon ?? ''} name={it.title} size={18} />
              <span>{it.title}</span>
            </a>
          </li>
        {/each}
      </ul>
    {:else if res.type === 'list' && !res.items?.length}
      <p class="muted small">Nothing yet.</p>
    {:else if res.items?.length && layout === 'cards'}
      <ul class="cards" style="--lines: {lines}">
        {#each res.items as it, i (i)}
          {@const img = pic(it)}
          <li>
            <svelte:element this={it.link ? 'a' : 'div'} class="card" href={it.link} {target} rel={it.link ? 'noopener noreferrer' : undefined}>
              {#if img}
                <img src={img} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" onerror={() => (broken[img] = true)} />
              {/if}
              <span class="t">{it.title}</span>
              {#if metaOf(it)}<span class="muted small m">{metaOf(it)}</span>{/if}
              {#if lines && it.text}<span class="muted small x">{it.text}</span>{/if}
            </svelte:element>
          </li>
        {/each}
      </ul>
    {:else if res.items?.length && layout === 'compact'}
      <ul class="compact" style="--lines: {lines}">
        {#each res.items as it, i (i)}
          {@const img = pic(it)}
          <li>
            <svelte:element this={it.link ? 'a' : 'div'} class="row" href={it.link} {target} rel={it.link ? 'noopener noreferrer' : undefined}>
              {#if img}
                <img src={img} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" onerror={() => (broken[img] = true)} />
              {/if}
              <span class="body">
                <span class="t">{it.title}</span>
                {#if metaOf(it)}<span class="muted small">{metaOf(it)}</span>{/if}
                {#if lines && it.text}<span class="muted small x">{it.text}</span>{/if}
              </span>
            </svelte:element>
          </li>
        {/each}
      </ul>
    {:else if res.items?.length}
      <ul style="--lines: {lines}">
        {#each res.items as it, i (i)}
          <li>
            {#if it.link}
              <a href={it.link} {target} rel="noopener noreferrer">{it.title}</a>
            {:else}
              <span>{it.title}</span>
            {/if}
            {#if metaOf(it)}<span class="muted small">{metaOf(it)}</span>{/if}
            {#if lines && it.text}<span class="muted small x">{it.text}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
  {#if found}
    <button class="link found small" onclick={() => (store.dockerOpen = true)}>
      {found} found app{found === 1 ? '' : 's'} to add →
    </button>
  {/if}
  {#if !w.ui && w.actions?.length}
    <div class="acts">
      {#each w.actions as a (a.id)}
        <button class="btn small" disabled={!!running} onclick={() => runAction(a)}>{running === a.id ? '…' : a.label}</button>
      {/each}
    </div>
  {/if}
</section>

<style>
  iframe {
    display: block;
    width: 100%;
    border: none;
    background: transparent;
    /* Must match the plugin page's color scheme (light, the default) or the
       browser paints an opaque white frame. 'normal' would follow this page's
       <meta name=color-scheme> and turn dark in dark mode. */
    color-scheme: light;
  }
  /* opacity, not visibility or zero height: browsers pause hidden frames */
  iframe.loading {
    opacity: 0;
  }
  iframe {
    transition: opacity 0.15s;
  }
  .frame {
    position: relative;
  }
  .loading-note {
    position: absolute;
    top: 0;
    left: 0;
    margin: 0;
  }
  .found {
    display: block;
    margin-top: 10px;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 12px;
  }
  .pi {
    display: inline-flex;
    width: 18px;
    height: 18px;
  }
  h3 a {
    text-decoration: none;
  }
  h3 a:hover {
    text-decoration: underline;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 6px 0;
    border-top: 1px solid var(--glass-border);
    font-size: 13px;
    line-height: 1.35;
  }
  li:first-child {
    border-top: none;
    padding-top: 0;
  }
  li a {
    min-height: 24px;
    text-decoration: none;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  li a:hover {
    color: var(--accent);
  }
  .warning {
    margin: 0 0 8px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* summary text: --lines lines (0 to 3), cut with … */
  .x {
    display: -webkit-box;
    -webkit-line-clamp: var(--lines, 2);
    line-clamp: var(--lines, 2);
    -webkit-box-orient: vertical;
    overflow: hidden;
    line-height: 1.4;
  }
  /* Cards: fill the widget's width, one column in the side column, two or
     three in a wider group cell, never more than three */
  ul.cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(max(200px, calc((100% - 24px) / 3)), 1fr));
    gap: 12px;
  }
  ul.cards li,
  ul.compact li {
    padding: 0;
    border-top: none;
  }
  .card,
  .row {
    -webkit-line-clamp: none;
    line-clamp: none;
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: 3px;
    height: 100%;
    text-decoration: none;
    color: inherit;
    border-radius: 10px;
    padding: 0 0 4px;
  }
  .card img {
    display: block;
    width: 100%;
    aspect-ratio: 16 / 9;
    object-fit: cover;
    border-radius: 10px;
    background: var(--input);
    margin-bottom: 5px;
  }
  .card .t,
  .row .t {
    font-weight: 600;
    line-height: 1.35;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  a.card:hover .t,
  a.row:hover .t {
    color: var(--accent);
  }
  a.card:hover img {
    filter: brightness(1.08);
  }
  /* Compact: small thumbnail and title */
  ul.compact li + li {
    border-top: 1px solid var(--glass-border);
  }
  .row {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 6px 0;
    text-decoration: none;
    color: inherit;
    min-height: 24px;
  }
  ul.compact li:first-child .row {
    padding-top: 0;
  }
  .row img {
    flex: none;
    width: 56px;
    height: 42px;
    object-fit: cover;
    border-radius: 6px;
    background: var(--input);
  }
  .row .body {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }
  /* Notes: Markdown, escaped first (lib/markdown.ts) */
  .note {
    font-size: 13px;
    line-height: 1.45;
    overflow-wrap: anywhere;
  }
  .note :global(p),
  .note :global(ul),
  .note :global(ol) {
    margin: 0 0 6px;
  }
  .note :global(ul),
  .note :global(ol) {
    padding-left: 18px;
  }
  .note :global(h1),
  .note :global(h2),
  .note :global(h3),
  .note :global(h4) {
    font-size: 14px;
    margin: 8px 0 4px;
  }
  .note :global(code) {
    font-size: 12px;
    padding: 1px 4px;
    border-radius: 4px;
    background: var(--input);
  }
  /* Embed: the page's own height in the side column; in a group it fills the cell */
  .embed {
    display: block;
    width: 100%;
    height: var(--h);
    border: 0;
    border-radius: 10px;
    background: var(--input);
  }
  :global(.gw) .embed {
    height: 100%;
    min-height: 60px;
  }
  /* Links: one compact row per link */
  ul.links li {
    padding: 0;
    border-top: none;
  }
  ul.links li a {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 30px;
    padding: 3px 6px;
    margin: 0 -6px;
    border-radius: 8px;
  }
  ul.links li a:hover {
    background: var(--glass-hover, rgba(255, 255, 255, 0.06));
  }
  ul.links li a span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(90px, 1fr));
    gap: 10px;
  }
  .stats + .meters,
  .stats + ul,
  .meters + ul {
    margin-top: 12px;
  }
  .stat .v {
    font-size: 20px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
</style>
