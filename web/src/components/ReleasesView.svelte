<script lang="ts">
  // The Releases widget's body: "N new of M tracked", then New and Up to
  // date for signed-in users (per user: what they marked as viewed, and the
  // installed version), or just the latest versions for visitors. A row
  // opens its release notes, rendered through the Notes widget's escaping
  // Markdown (lib/markdown.ts).
  import { api, type ReleaseRow, type ReleasesData, type WidgetResult } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { markdown } from '../lib/markdown'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'

  let { widget, data, onresult }: { widget: string; data: ReleasesData; onresult: (r: WidgetResult) => void } = $props()

  let fresh = $derived(data.projects.filter((p) => p.status === 'new'))
  let rest = $derived(data.personal ? data.projects.filter((p) => p.status !== 'new') : data.projects)
  let busy = $state(false)
  let showAll = $state(false)
  // with many new ones, the up-to-date list folds away
  const fold = 6
  let restShown = $derived(showAll || !fresh.length || rest.length <= fold ? rest : [])

  type Notes = { name: string; link: string; version: string; title?: string; url?: string; published?: string; pre?: boolean; notes: string }
  let open = $state<{ row: ReleaseRow; notes: Notes | null; err: string } | null>(null)

  const base = () => `/api/widgets/plugin/${encodeURIComponent(widget)}`

  async function viewed(keys: string[]) {
    if (busy) return
    busy = true
    try {
      onresult(await api.post<WidgetResult>(`${base()}/viewed`, { keys }))
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
  }
  async function refresh() {
    busy = true
    try {
      onresult(await api.post<WidgetResult>(`${base()}/refresh`, {}))
      store.toast('Checked again')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
  }
  async function show(row: ReleaseRow) {
    if (!row.version) {
      window.open(row.link, '_blank', 'noopener,noreferrer')
      return
    }
    open = { row, notes: null, err: '' }
    if (!row.notes) return
    try {
      const n = await api.get<Notes>(`${base()}/notes?i=${row.i}`)
      if (open?.row.key === row.key) open.notes = n
    } catch (e) {
      if (open) open.err = (e as Error).message
    }
  }

  function ago(iso?: string): string {
    if (!iso) return ''
    const t = Date.parse(iso)
    if (!isFinite(t) || t <= 0) return ''
    const d = (Date.now() - t) / 86_400_000
    if (d < 1) return 'today'
    if (d < 2) return 'yesterday'
    if (d < 30) return `${Math.floor(d)} days ago`
    if (d < 365) return `${Math.floor(d / 30)} mo ago`
    return `${Math.floor(d / 365)} y ago`
  }
  const date = (iso?: string) => (iso && Date.parse(iso) > 0 ? new Date(iso).toLocaleDateString() : '')
  const canRefresh = $derived(store.can('edit') || store.can('plugins'))
  // the notes open over the whole page: widgets are glass (backdrop-filter),
  // which would hold a fixed panel inside the widget
  function portal(node: HTMLElement) {
    document.body.appendChild(node)
    return { destroy: () => node.remove() }
  }
</script>

<div class="rel">
  <div class="head">
    <span class="count">
      {#if data.personal}
        <strong class:hot={data.new > 0}>{data.new} new</strong> <span class="muted">of {data.tracked} tracked</span>
      {:else}
        <span class="muted">{data.tracked} tracked</span>
      {/if}
    </span>
    {#if data.personal && data.new > 0}
      <button class="link small" disabled={busy} onclick={() => viewed([])} title="Mark every new release as viewed">Mark all viewed</button>
    {/if}
    {#if canRefresh}
      <button class="link" disabled={busy} onclick={refresh} title="Check again now" aria-label="Check again now">↻</button>
    {/if}
  </div>

  {#if !data.tracked}
    <p class="muted small">No projects yet. Add some in the widget's settings.</p>
  {/if}

  {#snippet row(p: ReleaseRow)}
    <li class:new={p.status === 'new'}>
      <button class="main" onclick={() => show(p)} title={p.version ? 'Release notes' : 'Open the project'}>
        <AppIcon icon={p.icon} name={p.name} size={20} />
        <span class="name">{p.name}</span>
        <span class="ver">
          {#if p.version}
            <span class="v">{p.version}</span>
            {#if p.pre}<span class="badge">pre</span>{/if}
          {:else if p.error}
            <span class="err-text small" title={p.error}>{p.error === 'unavailable' ? 'unavailable' : 'can’t check'}</span>
          {:else}
            <span class="muted small">…</span>
          {/if}
        </span>
      </button>
      <span class="meta muted small">
        {ago(p.published)}{#if p.installed}{p.published ? ' · ' : ''}<span title={p.from === 'container' ? 'From the container’s image tag' : 'Typed in the widget'}>runs {p.installed}</span>{/if}
      </span>
      {#if p.status === 'new'}
        <button class="seen" disabled={busy} onclick={() => viewed([p.key])} title="Mark as viewed" aria-label="Mark {p.name} as viewed"><Icon name="check" /></button>
      {/if}
    </li>
  {/snippet}

  {#if data.personal && fresh.length}
    <h4>New</h4>
    <ul>{#each fresh as p (p.i)}{@render row(p)}{/each}</ul>
  {/if}
  {#if rest.length}
    {#if data.personal}
      <h4>
        Up to date
        {#if fresh.length && rest.length > fold}
          <button class="link small" onclick={() => (showAll = !showAll)}>{showAll ? 'hide' : `show ${rest.length}`}</button>
        {/if}
      </h4>
    {/if}
    {#if restShown.length}
      <ul>{#each restShown as p (p.i)}{@render row(p)}{/each}</ul>
    {/if}
  {/if}
</div>

{#if open}
  {@const r = open.row}
  <div use:portal>
  <Modal title="{r.name} {r.version ?? ''}" onclose={() => (open = null)} width={640} sheet>
    <p class="muted small sub">
      {#if open.notes?.title && open.notes.title !== r.version}<strong>{open.notes.title}</strong> · {/if}
      {date(r.published)}{#if r.pre} · pre-release{/if}{#if r.installed} · runs {r.installed} here{/if}
    </p>
    {#if open.err}
      <p class="err-text small">{open.err}</p>
    {:else if r.notes && !open.notes}
      <p class="muted small">Loading…</p>
    {:else if open.notes?.notes.trim()}
      <div class="note">{@html markdown(open.notes.notes)}</div>
    {:else}
      <p class="muted small">No release notes{r.provider === 'dockerhub' || r.provider === 'ghcr' ? ': container images only have tags' : ''}.</p>
    {/if}
    {#snippet footer()}
      {#if r.url}<a class="btn" href={r.url} target="_blank" rel="noopener noreferrer">Release page</a>{/if}
      <a class="btn" href={r.link} target="_blank" rel="noopener noreferrer">Project</a>
      {#if r.status === 'new'}
        <button
          class="btn primary"
          disabled={busy}
          onclick={async () => {
            await viewed([r.key])
            open = null
          }}><Icon name="check" /> Mark as viewed</button
        >
      {/if}
    {/snippet}
  </Modal>
  </div>
{/if}

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 8px;
    margin-bottom: 6px;
    font-size: 13px;
  }
  .count {
    flex: 1 0 auto;
    white-space: nowrap;
  }
  .link {
    background: none;
    border: none;
    color: var(--accent);
    cursor: pointer;
    padding: 0 2px;
    font-size: 12.5px;
  }
  .link:disabled {
    opacity: 0.5;
  }
  .hot {
    color: var(--accent);
  }
  h4 {
    margin: 10px 0 2px;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-dim);
    display: flex;
    gap: 8px;
    align-items: baseline;
  }
  h4 .link {
    text-transform: none;
    letter-spacing: 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-areas: 'main seen' 'meta seen';
    align-items: center;
    column-gap: 4px;
    padding: 4px 6px;
    margin: 0 -6px;
    border-radius: 8px;
  }
  li:hover {
    background: var(--glass-hover, rgba(255, 255, 255, 0.06));
  }
  .main {
    grid-area: main;
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    min-height: 28px;
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    font-size: 13px;
    text-align: left;
    cursor: pointer;
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ver {
    flex: none;
    display: flex;
    gap: 4px;
    align-items: center;
    max-width: 50%;
  }
  .v {
    font-variant-numeric: tabular-nums;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  li.new .v {
    color: var(--accent);
    font-weight: 600;
  }
  .badge {
    font-size: 10px;
    padding: 0 5px;
    border-radius: 6px;
    border: 1px solid var(--glass-border);
    color: var(--warn);
  }
  .meta {
    grid-area: meta;
    padding-left: 28px;
    line-height: 1.2;
  }
  .meta:empty {
    display: none;
  }
  .seen {
    grid-area: seen;
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    padding: 0;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }
  .seen:hover {
    color: var(--accent);
    background: var(--glass-hover, rgba(255, 255, 255, 0.08));
  }
  .seen :global(svg) {
    width: 15px;
    height: 15px;
  }
  .sub {
    margin-top: 0;
  }
  a.btn {
    text-decoration: none;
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
