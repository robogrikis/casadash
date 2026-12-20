<script lang="ts">
  // Settings → Notifications → Log: every notification the bell kept
  // (1000 entries, 90 days; open ones always), newest first, with the full
  // text, its state and times. The bell shows the latest 100 only.
  import { onMount } from 'svelte'
  import { api, type Notification } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { when } from '../lib/util'

  type Filter = 'all' | 'open' | 'problems'
  let filter = $state<Filter>('all')
  let list = $state<Notification[]>([])
  let more = $state(false)
  let loading = $state(false)
  let err = $state('')
  /** entries whose whole text is shown */
  let wide = $state<Record<number, boolean>>({})

  async function load(append = false) {
    loading = true
    err = ''
    try {
      const r = await api.get<{ list: Notification[]; more: boolean }>(`/api/notifications/log?filter=${filter}&offset=${append ? list.length : 0}`)
      list = append ? [...list, ...r.list] : r.list
      more = r.more
    } catch (e) {
      err = (e as Error).message
    }
    loading = false
  }
  onMount(() => {
    load()
  })
  function pick(f: Filter) {
    filter = f
    load()
  }
  async function done(n: Notification) {
    await store.run(() => api.post(`/api/notifications/${n.id}/done`))
    await load()
  }

  const sources: Record<string, string> = {
    health: 'Apps down',
    actions: 'AI request',
    ai: 'AI change',
    detected: 'Found apps',
    tokens: 'API token',
    releases: 'CasaDash and plugins',
    projects: 'Releases widget',
    reports: 'Problem report',
    update: 'Update',
  }
  const sevWord: Record<string, string> = { critical: 'Critical', problem: 'Problem', notice: 'Notice', ok: 'OK' }
  const stateWord = (n: Notification) =>
    n.state === 'open' ? 'Open' : n.state === 'resolved' ? 'Resolved' : n.state === 'done' ? 'Done' : ''
  const full = (s: string) => new Date(s).toLocaleString()
  const long = (n: Notification) => (n.body?.length ?? 0) > 220 || (n.body?.split('\n').length ?? 0) > 3
</script>

<p class="muted small">
  Everything the bell kept: the last 1000 notifications from 90 days, open ones always. Newest first; repeats are one line with a counter.
</p>

<div class="filters" role="group" aria-label="Show">
  {#each [['all', 'All'], ['open', 'Open'], ['problems', 'Problems']] as [k, l] (k)}
    <button class:active={filter === k} aria-pressed={filter === k} onclick={() => pick(k as Filter)}>{l}</button>
  {/each}
  <span class="spacer"></span>
  <button class="link" disabled={loading} onclick={() => load()}>Refresh</button>
</div>

{#if err}
  <p class="err-text small">{err}</p>
{:else if !list.length && !loading}
  <p class="muted">{filter === 'open' ? 'Nothing open: everything is fine.' : 'Nothing here yet.'}</p>
{/if}

<ul class="log">
  {#each list as n (n.id)}
    <li class="sev-{n.state === 'resolved' ? 'ok' : n.severity} st-{n.state}">
      <div class="top">
        <span class="tag">{sevWord[n.severity] ?? 'Notice'}</span>
        {#if stateWord(n)}<span class="tag state">{stateWord(n)}</span>{/if}
        <strong class="title">{n.title}</strong>
        {#if n.count > 1}<span class="times" title="{n.count} times">×{n.count}</span>{/if}
      </div>
      {#if n.body}
        <div class="body" class:clamp={!wide[n.id]}>{n.body}</div>
        {#if long(n)}<button class="link small" onclick={() => (wide[n.id] = !wide[n.id])}>{wide[n.id] ? 'Show less' : 'Show all'}</button>{/if}
      {/if}
      <div class="meta muted small">
        <span>{sources[n.source] ?? n.source}</span>
        <span title={full(n.at)}>{n.count > 1 ? 'first ' : ''}{when(n.at)}</span>
        {#if n.count > 1}<span title={full(n.lastAt)}>last {when(n.lastAt)}</span>{/if}
        {#if n.resolvedAt}<span title={full(n.resolvedAt)}>resolved {when(n.resolvedAt)}</span>{/if}
        {#if !n.read}<span class="new">new</span>{/if}
        {#if n.state === 'open' && n.kind !== 'request'}<button class="link small" onclick={() => done(n)}>Mark done</button>{/if}
      </div>
    </li>
  {/each}
</ul>

{#if more}
  <button class="btn" disabled={loading} onclick={() => load(true)}>{loading ? 'Loading…' : 'Show more'}</button>
{/if}

<style>
  .filters {
    display: flex;
    align-items: center;
    gap: 4px;
    margin: 8px 0 12px;
    flex-wrap: wrap;
  }
  .filters > button:not(.link) {
    border: 1px solid var(--glass-border);
    background: var(--input);
    color: inherit;
    font: inherit;
    font-size: 13px;
    padding: 6px 12px;
    border-radius: 9px;
    cursor: pointer;
  }
  .filters > button.active {
    background: var(--accent);
    border-color: transparent;
    color: #fff;
  }
  .spacer {
    flex: 1;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    color: var(--accent);
    font: inherit;
    cursor: pointer;
  }
  .link.small {
    font-size: 12px;
  }
  .log {
    list-style: none;
    margin: 0 0 12px;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .log li {
    padding: 10px 12px;
    border-bottom: 1px solid var(--glass-border);
    border-left: 3px solid transparent;
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  li.st-open.sev-critical {
    border-left-color: var(--crit);
  }
  li.st-open.sev-problem {
    border-left-color: var(--warn);
  }
  .top {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 6px;
  }
  .title {
    overflow-wrap: anywhere;
  }
  /* severity as a word and a colour, never colour alone */
  .tag {
    padding: 1px 6px;
    border-radius: 6px;
    font-size: 11px;
    font-weight: 600;
    background: color-mix(in srgb, var(--accent) 18%, transparent);
  }
  .sev-critical .tag:not(.state) {
    background: var(--crit);
    color: #fff;
  }
  .sev-problem .tag:not(.state) {
    background: color-mix(in srgb, var(--warn) 30%, transparent);
  }
  .sev-ok .tag:not(.state) {
    background: color-mix(in srgb, var(--ok) 25%, transparent);
  }
  .tag.state {
    background: var(--input);
    color: var(--text-dim);
  }
  .st-open .tag.state {
    color: var(--text);
    box-shadow: inset 0 0 0 1px var(--glass-border);
  }
  .times {
    padding: 0 5px;
    border-radius: 6px;
    background: var(--input);
    font-size: 11px;
    font-weight: 600;
  }
  .body {
    color: var(--text-dim);
    white-space: pre-line;
    overflow-wrap: anywhere;
    font-size: 14px;
  }
  .body.clamp {
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .meta {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    align-items: center;
  }
  .new {
    color: var(--accent);
    font-weight: 600;
  }
</style>
