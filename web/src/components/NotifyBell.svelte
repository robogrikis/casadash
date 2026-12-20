<script lang="ts">
  // The bell in the header (admin only): what needs attention. The server
  // collects it (notify.go); this asks every 30 seconds while the tab shows.
  // Each entry is an event with a state: open ones (an app down, an AI
  // request waiting, a report) come first and go away by themselves or when
  // done; repeats count up on the same entry. The buttons use the same
  // endpoints as the rest of the dashboard (approve, undo, extend, ...),
  // with the same checks, so the bell adds no new way to change anything.
  import { onMount } from 'svelte'
  import { api, ApiError, type ActionRequest, type ApiToken, type HistoryEntry, type Notification } from '../lib/api'
  import { ask } from '../lib/ask.svelte'
  import { markdown } from '../lib/markdown'
  import { store } from '../lib/store.svelte'
  import { every, when } from '../lib/util'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'

  let list = $state<Notification[]>([])
  let counts = $state({ unread: 0, open: 0, problems: 0 })
  let open = $state(false)
  let box = $state<HTMLDivElement>()
  let busy = $state<Record<number, boolean>>({})
  /** detected apps added or dismissed from here, by key */
  let handled = $state<Record<string, boolean>>({})
  let notes = $state<{ title: string; sub?: string; text?: string; url?: string; err?: string; n: Notification; seen?: () => Promise<unknown> } | null>(null)

  async function load() {
    try {
      const r = await api.get<{ list: Notification[]; unread: number; open: number; problems: number }>('/api/notifications')
      list = r.list
      counts = { unread: r.unread, open: r.open, problems: r.problems }
    } catch {
      /* logged out or offline: try again next round */
    }
  }
  onMount(() => {
    load()
    const stop = every(load, 30_000)
    const away = (e: MouseEvent) => open && box && !box.contains(e.target as Node) && !document.querySelector('dialog[open]') && (open = false)
    // Escape closes an open dialog first (release notes, the tile editor)
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && !document.querySelector('dialog[open]') && (open = false)
    document.addEventListener('mousedown', away)
    document.addEventListener('keydown', esc)
    return () => {
      stop()
      document.removeEventListener('mousedown', away)
      document.removeEventListener('keydown', esc)
    }
  })

  let openList = $derived(list.filter((n) => n.state === 'open'))
  let earlier = $derived(list.filter((n) => n.state !== 'open'))

  async function read(ids: number[]) {
    try {
      await api.post('/api/notifications/read', { ids })
    } catch {
      /* not important */
    }
    await load()
  }
  async function clear() {
    const text = counts.open
      ? 'Delete all notifications except the ones still open? Those go when they are resolved or marked done.'
      : 'Delete all notifications?'
    if (!(await ask({ text, ok: 'Delete', danger: true }))) return
    await store.run(() => api.del('/api/notifications'))
    await load()
  }

  /** runs a button's work, one at a time per entry */
  async function act(n: Notification, fn: () => Promise<unknown>) {
    if (busy[n.id]) return
    busy[n.id] = true
    try {
      await fn()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy[n.id] = false
    await load()
  }
  const done = (n: Notification) => api.post(`/api/notifications/${n.id}/done`)
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

  const settings = (section: string) => store.openSettings(section)
  const appId = (n: Notification) => (n.subject?.startsWith('app:') ? Number(n.subject.slice(4)) : 0)
  const tileOf = (id: number) => store.state?.groups.flatMap((g) => g.tiles).find((t) => t.id === id)
  function showApp(id: number) {
    const g = store.state?.groups.find((g) => g.tiles.some((t) => t.id === id))
    if (!g) return
    if (location.hash.startsWith('#settings')) location.hash = store.backHash
    store.pageId = g.pageId
  }
  /** back to the dashboard, where the request cards are */
  function toDashboard() {
    open = false
    if (location.hash.startsWith('#settings')) location.hash = store.backHash
    setTimeout(() => document.querySelector('.requests')?.scrollIntoView({ behavior: 'smooth', block: 'center' }), 50)
  }

  /** follow a notification's link */
  function follow(n: Notification) {
    if (!n.read) read([n.id])
    open = false
    const l = n.link ?? ''
    if (l === 'history') settings('history')
    else if (l.startsWith('settings:')) settings(l.slice(9))
    else if (l === 'detected') store.dockerOpen = true
    else if (l === 'actions') toDashboard()
    else if (/^https?:\/\//i.test(l)) window.open(l, '_blank', 'noopener,noreferrer') // e.g. a project's new release
    else if (l.startsWith('app:')) showApp(Number(l.slice(4)))
  }

  // ---- the buttons ----

  async function checkNow(n: Notification) {
    await api.post('/api/tasks/health/run')
    await sleep(4000) // the checks take a few seconds
    await api.post('/api/tasks/notify/run')
    await store.loadHealth()
    await load()
    const now = list.find((x) => x.id === n.id)
    store.toast(now?.state === 'open' ? 'Checked: still not answering' : 'Checked: it answers again', now?.state === 'open' ? 'err' : 'ok')
  }

  async function decide(n: Notification, approve: boolean) {
    const d = n.data ?? {}
    if (approve && d.destructive && !(await ask({ title: 'Approve this request?', text: n.body ?? '', ok: 'Approve', danger: true }))) return
    const r = await api.post<ActionRequest>(`/api/actions/${d.action}/${approve ? 'approve' : 'reject'}`)
    if (r.status === 'done') store.toast('Done: ' + r.summary)
    else if (r.status === 'failed') store.toast(`It didn't work: ${r.error}`, 'err')
    else if (r.status === 'rejected') store.toast('Rejected')
    if (approve) await store.load()
  }

  async function undo(n: Notification) {
    try {
      const r = await api.post<{ entry: HistoryEntry; warnings?: string[] }>(`/api/history/${n.data?.history}/undo`, { withLater: false })
      store.toast(r.entry.summary)
      for (const w of r.warnings ?? []) store.toast(w, 'err')
      await done(n)
      await store.load()
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) store.toast(`${e.message} Open History to undo it with the later changes.`, 'err')
      else throw e
    }
  }

  async function extend(n: Notification) {
    const toks = await api.get<ApiToken[]>('/api/tokens')
    const t = toks.find((t) => t.id === n.data?.token)
    if (!t) throw new Error('This token is gone.')
    await api.put(`/api/tokens/${t.id}`, { name: t.name, actions: t.scopes.includes('actions'), direct: t.scopes.includes('direct'), days: 30 })
    await api.post('/api/tasks/tokens/run')
    store.toast(`“${t.name}” now works for 30 more days`)
  }

  type Found = { name: string; url: string; icon?: string; description?: string; group?: string; source: string; widget?: string; key: string }
  const norm = (u: string) => u.toLowerCase().replace(/\/+$/, '')
  /** detected apps of an entry not yet added or dismissed */
  function foundApps(n: Notification): Found[] {
    const tiles = store.state?.groups.flatMap((g) => g.tiles) ?? []
    const urls = new Set(tiles.map((t) => norm(t.url ?? '')))
    return ((n.data?.apps ?? []) as Found[]).filter((a) => !handled[a.key] && !urls.has(norm(a.url)))
  }
  function addApp(n: Notification, a: Found) {
    const group = a.group ? store.state?.groups.find((g) => g.name.toLowerCase() === a.group!.toLowerCase()) : undefined
    open = false
    if (!n.read) read([n.id])
    store.tileEditor = { tile: { name: a.name, url: a.url, icon: a.icon ?? '', description: a.description ?? '', newTab: true, ping: true, groupId: group?.id } }
  }
  async function dismissApp(n: Notification, a: Found) {
    await api.post('/api/suggestions/dismiss', { widget: a.widget ?? '', key: a.key })
    handled[a.key] = true
    if (!foundApps(n).length) await read([n.id])
  }

  async function casaNotes(n: Notification) {
    notes = { title: n.title, n }
    try {
      const a = await api.get<{ latest?: { version: string; notes?: string; url?: string; published?: string } }>('/api/about')
      const l = a.latest
      if (!l) throw new Error('The release notes could not be loaded. See the About page.')
      notes = { title: 'CasaDash ' + l.version, sub: l.published ? new Date(l.published).toLocaleDateString() : '', text: l.notes ?? '', url: l.url, n }
    } catch (e) {
      if (notes) notes.err = (e as Error).message
    }
  }
  async function projectNotes(n: Notification) {
    const d = n.data ?? {}
    notes = { title: n.title, n, seen: () => markSeen(n) }
    try {
      const r = await api.get<{ name: string; version: string; title?: string; url?: string; published?: string; notes: string }>(
        `/api/widgets/plugin/${encodeURIComponent(d.widget)}/notes?i=${d.i}`,
      )
      notes = {
        title: `${r.name} ${r.version}`,
        sub: [r.title && r.title !== r.version ? r.title : '', r.published ? new Date(r.published).toLocaleDateString() : ''].filter(Boolean).join(' · '),
        text: r.notes,
        url: r.url,
        n,
        seen: () => markSeen(n),
      }
    } catch (e) {
      if (notes) notes.err = (e as Error).message
    }
  }
  async function markSeen(n: Notification) {
    await api.post(`/api/widgets/plugin/${encodeURIComponent(n.data?.widget)}/viewed`, { keys: [n.data?.key] })
    await done(n)
  }

  type Act = { label: string; icon?: string; primary?: boolean; title?: string; run: () => unknown }
  /** the buttons that fit an entry, only those the signed-in user may use */
  function actionsFor(n: Notification): Act[] {
    const out: Act[] = []
    const isOpen = n.state === 'open'
    const d = n.data ?? {}
    const go = (label: string, f: () => void, icon?: string) =>
      out.push({
        label,
        icon,
        run: () => {
          open = false
          if (!n.read) read([n.id])
          f()
        },
      })
    const work = (a: Omit<Act, 'run'>, fn: () => Promise<unknown>) => out.push({ ...a, run: () => act(n, fn) })
    switch (n.kind) {
      case 'down':
      case 'flapping': {
        const t = tileOf(appId(n))
        if (t?.url) out.push({ label: 'Open app', icon: 'external', run: () => window.open(t.url, '_blank', 'noopener,noreferrer') })
        if (isOpen && n.kind === 'down') work({ label: 'Check now', icon: 'refresh', title: 'Run the health checks again' }, () => checkNow(n))
        if (t) go('Show', () => showApp(t.id))
        break
      }
      case 'request':
        if (!isOpen) break
        if (d.selectable) out.push({ label: 'Review', primary: true, title: 'Pick the parts on the card on the dashboard', run: toDashboard })
        else {
          work({ label: 'Approve', icon: 'check', primary: true }, () => decide(n, true))
          work({ label: 'Reject', icon: 'x' }, () => decide(n, false))
          out.push({ label: 'Details', run: toDashboard })
        }
        break
      case 'ai-change':
        if (d.history && n.state !== 'done') work({ label: 'Undo', icon: 'undo' }, () => undo(n))
        go('History', () => settings('history'), 'history')
        break
      case 'detected':
        go('Detected apps', () => (store.dockerOpen = true))
        break
      case 'expiry':
        if (isOpen && store.can('tokens')) work({ label: 'Extend 30 days', icon: 'clock', primary: true }, () => extend(n))
        if (store.can('tokens')) go('API tokens', () => settings('tokens'), 'key')
        break
      case 'release':
        if (n.source === 'releases') {
          work({ label: 'Release notes' }, () => casaNotes(n))
          go('Update', () => settings('about'))
        } else {
          if (d.notes) work({ label: 'Release notes' }, () => projectNotes(n))
          if (d.widget && n.state !== 'done') work({ label: 'Mark seen', icon: 'check' }, () => markSeen(n))
          if (n.link) out.push({ label: 'Release page', icon: 'external', run: () => window.open(n.link, '_blank', 'noopener,noreferrer') })
        }
        break
      case 'plugin-release':
        go('Plugins', () => settings('plugins'), 'plug')
        break
      case 'update':
        go('About', () => settings('about'), 'info')
        break
      default:
        if (n.link) go('Open', () => follow(n))
    }
    if (isOpen && n.kind !== 'request') work({ label: 'Mark done', icon: 'check', title: 'You know about it: move it out of the open list' }, () => done(n))
    return out
  }

  const sevWord: Record<string, string> = { critical: 'Critical', problem: 'Problem', notice: 'Notice', ok: 'OK' }
  function stateWord(n: Notification) {
    if (n.state === 'resolved') return 'Resolved'
    if (n.state === 'done') return 'Done'
    return sevWord[n.severity] ?? 'Notice'
  }
  function timeLine(n: Notification) {
    if (n.state === 'open') return n.count > 1 ? `since ${when(n.at)} · last ${when(n.lastAt)}` : `since ${when(n.at)}`
    if (n.state === 'resolved' && n.resolvedAt) return `resolved ${when(n.resolvedAt)}`
    return when(n.lastAt || n.at)
  }
  const badge = $derived(counts.open > 99 ? '99+' : String(counts.open))
  const bellLabel = $derived(
    counts.open
      ? `Notifications, ${counts.open} open${counts.problems ? `, ${counts.problems} problem${counts.problems === 1 ? '' : 's'}` : ''}`
      : counts.unread
        ? `Notifications, ${counts.unread} new`
        : 'Notifications',
  )
</script>

{#snippet entry(n: Notification)}
  {@const acts = actionsFor(n)}
  {@const found = n.kind === 'detected' ? foundApps(n) : []}
  <li class:unread={!n.read} class="sev-{n.state === 'resolved' ? 'ok' : n.severity} st-{n.state}">
    <span class="tag">{stateWord(n)}</span>
    <div class="text">
      <button class="title" onclick={() => follow(n)}>
        {n.title}
        {#if n.count > 1}<span class="times" title="{n.count} times">×{n.count}</span>{/if}
      </button>
      {#if n.body}<span class="body">{n.body}</span>{/if}
      <span class="at">{timeLine(n)}</span>
      {#if found.length && store.can('edit')}
        <ul class="found">
          {#each found as a (a.key)}
            <li>
              <span class="fname" title={a.url}>{a.name}</span>
              <button class="mini" disabled={busy[n.id]} onclick={() => addApp(n, a)}><Icon name="plus" /> Add</button>
              {#if store.can('plugins')}
                <button class="mini" disabled={busy[n.id]} aria-label="Dismiss {a.name}" onclick={() => act(n, () => dismissApp(n, a))}>Dismiss</button>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
      {#if acts.length}
        <div class="acts">
          {#each acts as a (a.label)}
            <button class="mini" class:primary={a.primary} title={a.title} aria-label={a.label} disabled={busy[n.id]} onclick={a.run}>
              {#if a.icon}<Icon name={a.icon} />{/if}{a.label}
            </button>
          {/each}
          {#if busy[n.id]}<span class="muted small">Working…</span>{/if}
        </div>
      {/if}
    </div>
  </li>
{/snippet}

<div class="bell" bind:this={box}>
  <button
    class="icon-btn"
    class:active={open}
    title={bellLabel}
    aria-label={bellLabel}
    aria-expanded={open}
    onclick={() => {
      open = !open
      if (open) load()
    }}
  >
    <Icon name="bell" />
    {#if counts.open}<span class="count" class:calm={!counts.problems}>{badge}</span>
    {:else if counts.unread}<span class="news" aria-hidden="true"></span>{/if}
  </button>
  {#if open}
    <div class="panel" role="dialog" aria-label="Notifications">
      <div class="head">
        <strong>Notifications</strong>
        <span class="spacer"></span>
        {#if counts.unread}<button class="link" onclick={() => read([])}>Mark all read</button>{/if}
        {#if earlier.length}<button class="link" onclick={clear}>Clear</button>{/if}
        <button class="link" title="Choose what is notified, and send it to Discord or a webhook" aria-label="Notification settings" onclick={() => ((open = false), settings('notify'))}><Icon name="gear" /></button>
      </div>
      <div class="scroll">
        {#if !list.length}
          <p class="empty">Nothing yet. Apps going down, AI requests waiting for you, new apps found and expiring tokens show up here.</p>
        {:else}
          {#if openList.length}
            <h4>Open <span class="muted">· {openList.length}</span></h4>
            <ul>{#each openList as n (n.id)}{@render entry(n)}{/each}</ul>
          {:else}
            <p class="allgood"><Icon name="check" /> Nothing open: everything is fine.</p>
          {/if}
          {#if earlier.length}
            <h4>Earlier</h4>
            <ul>{#each earlier as n (n.id)}{@render entry(n)}{/each}</ul>
          {/if}
        {/if}
      </div>
      <div class="foot">
        <button class="link" onclick={() => ((open = false), settings('notify/log'))}>See all in the log</button>
      </div>
    </div>
  {/if}
</div>

{#if notes}
  {@const nt = notes}
  <Modal title={nt.title} onclose={() => (notes = null)} width={640} sheet>
    {#if nt.sub}<p class="muted small">{nt.sub}</p>{/if}
    {#if nt.err}
      <p class="err-text small">{nt.err}</p>
    {:else if nt.text === undefined}
      <p class="muted small">Loading…</p>
    {:else if nt.text.trim()}
      <div class="note">{@html markdown(nt.text)}</div>
    {:else}
      <p class="muted small">No release notes.</p>
    {/if}
    {#snippet footer()}
      {#if nt.url}<a class="btn" href={nt.url} target="_blank" rel="noopener noreferrer">Release page</a>{/if}
      {#if nt.n.source === 'releases'}
        <button class="btn primary" onclick={() => ((notes = null), (open = false), settings('about'))}>Update on the About page</button>
      {:else if nt.seen && nt.n.state !== 'done'}
        <button
          class="btn primary"
          onclick={async () => {
            const seen = nt.seen!
            notes = null
            await act(nt.n, seen)
          }}><Icon name="check" /> Mark seen</button
        >
      {/if}
    {/snippet}
  </Modal>
{/if}

<style>
  .bell {
    position: relative;
  }
  .count {
    position: absolute;
    top: -5px;
    right: -5px;
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 9px;
    background: var(--crit);
    color: #fff;
    font-size: 11px;
    font-weight: 600;
    line-height: 18px;
    text-align: center;
  }
  /* open, but no problem (an AI request waiting): not red */
  .count.calm {
    background: var(--accent);
  }
  .news {
    position: absolute;
    top: -1px;
    right: -1px;
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: var(--accent);
    border: 2px solid var(--glass-strong);
  }
  .panel {
    position: absolute;
    right: 0;
    top: 46px;
    z-index: 60;
    width: min(420px, calc(100vw - 24px));
    max-height: min(600px, 80vh);
    display: flex;
    flex-direction: column;
    border-radius: 14px;
    border: 1px solid var(--glass-border);
    background: var(--glass-strong);
    box-shadow: var(--shadow);
    overflow: hidden;
  }
  /* phones: under the header, the full width, whatever button the bell is */
  @media (max-width: 600px) {
    .panel {
      position: fixed;
      top: calc(64px + env(safe-area-inset-top));
      left: max(10px, env(safe-area-inset-left));
      right: max(10px, env(safe-area-inset-right));
      width: auto;
      max-height: calc(100dvh - 90px - env(safe-area-inset-top));
    }
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--glass-border);
  }
  .spacer {
    flex: 1;
  }
  .link {
    background: none;
    border: 0;
    color: var(--accent);
    cursor: pointer;
    font: inherit;
    padding: 2px;
    display: grid;
    place-items: center;
  }
  .link :global(svg) {
    width: 16px;
    height: 16px;
    color: var(--text-dim);
  }
  .foot {
    display: flex;
    justify-content: center;
    padding: 8px 12px;
    border-top: 1px solid var(--glass-border);
  }
  .scroll {
    overflow-y: auto;
    padding: 2px 4px 6px;
  }
  .empty,
  .allgood {
    margin: 0;
    padding: 14px;
    color: var(--text-dim);
  }
  .allgood {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .allgood :global(svg) {
    width: 16px;
    height: 16px;
    color: var(--ok);
  }
  h4 {
    margin: 8px 10px 2px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-dim);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    gap: 10px;
    padding: 9px 10px;
    border-radius: 10px;
    border-left: 3px solid transparent;
  }
  li:hover {
    background: var(--glass-hover);
  }
  /* severity as colour and word, never colour alone */
  .tag {
    flex: none;
    align-self: flex-start;
    min-width: 62px;
    margin-top: 1px;
    padding: 1px 6px;
    border-radius: 6px;
    font-size: 11px;
    font-weight: 600;
    text-align: center;
    background: color-mix(in srgb, var(--accent) 18%, transparent);
    color: var(--text);
  }
  .sev-critical .tag {
    background: var(--crit);
    color: #fff;
  }
  .sev-problem .tag {
    background: color-mix(in srgb, var(--warn) 30%, transparent);
  }
  .sev-ok .tag {
    background: color-mix(in srgb, var(--ok) 25%, transparent);
  }
  .st-done .tag {
    background: var(--input);
    color: var(--text-dim);
  }
  /* past problems (news, from before 0.21): the word stays, the alarm goes */
  .st-info.sev-problem .tag,
  .st-info.sev-critical .tag {
    background: none;
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--warn) 45%, transparent);
    color: var(--text-dim);
  }
  li.st-open.sev-critical {
    border-left-color: var(--crit);
  }
  li.st-open.sev-problem {
    border-left-color: var(--warn);
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    flex: 1;
  }
  .title {
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .title:hover {
    text-decoration: underline;
  }
  li:not(.unread) .title {
    font-weight: 500;
  }
  li:not(.unread):not(.st-open) .title {
    font-weight: 400;
  }
  .times {
    margin-left: 4px;
    padding: 0 5px;
    border-radius: 6px;
    background: var(--input);
    font-size: 11px;
    font-weight: 600;
  }
  .body {
    color: var(--text-dim);
    overflow-wrap: anywhere;
    white-space: pre-line;
    display: -webkit-box;
    -webkit-line-clamp: 4;
    line-clamp: 4;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .at {
    color: var(--text-dim);
    font-size: 12px;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 6px;
  }
  .mini {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-height: 30px;
    padding: 4px 10px;
    border-radius: 8px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    color: inherit;
    font: inherit;
    font-size: 13px;
    cursor: pointer;
  }
  .mini:hover:not(:disabled) {
    background: var(--glass-hover);
  }
  .mini.primary {
    background: var(--accent);
    border-color: transparent;
    color: var(--accent-text, #fff);
  }
  .mini:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .mini :global(svg) {
    width: 14px;
    height: 14px;
  }
  .found {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 6px;
  }
  .found li {
    padding: 0;
    align-items: center;
    gap: 6px;
    border: 0;
  }
  .found li:hover {
    background: none;
  }
  .fname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .note {
    font-size: 14px;
    line-height: 1.5;
    overflow-wrap: anywhere;
  }
  .note :global(h1),
  .note :global(h2),
  .note :global(h3),
  .note :global(h4) {
    font-size: 15px;
    margin: 12px 0 4px;
  }
  .note :global(ul),
  .note :global(ol) {
    padding-left: 20px;
  }
  .note :global(code) {
    font-size: 12px;
    padding: 1px 4px;
    border-radius: 4px;
    background: var(--input);
  }
  .note :global(pre) {
    overflow-x: auto;
  }
</style>
