<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // Change history: every change to the dashboard, by you or an AI
  // assistant, with Undo; and restore points to go back to a whole earlier
  // state. Admin only (internal/api/history.go).
  import { onMount } from 'svelte'
  import { api, ApiError, type HistoryEntry, type RestorePoint } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'
  import { when } from '../lib/util'

  let { onchanged }: { onchanged?: () => void } = $props()
  let entries = $state<HistoryEntry[] | null>(null)
  let points = $state<RestorePoint[]>([])
  let more = $state(false)
  let busy = $state(false)
  /** an undo that later changes got in the way of */
  let blocked = $state<{ id: number; error: string; conflicts: { id: number; actor: string; summary: string }[] } | null>(null)
  let open = $state<Record<number, boolean>>({})

  async function load() {
    try {
      const r = await api.get<{ entries: HistoryEntry[]; more: boolean; restorePoints: RestorePoint[] }>('/api/history')
      entries = r.entries
      more = r.more
      points = r.restorePoints
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(load)

  async function older() {
    if (!entries?.length) return
    const r = await api.get<{ entries: HistoryEntry[]; more: boolean }>(`/api/history?before=${entries[entries.length - 1].id}`)
    entries = [...entries, ...r.entries]
    more = r.more
  }

  function warn(w?: string[]) {
    for (const t of w ?? []) store.toast(t, 'err')
  }

  async function undo(e: HistoryEntry, withLater = false) {
    busy = true
    try {
      const r = await api.post<{ entry: HistoryEntry; warnings?: string[] }>(`/api/history/${e.id}/undo`, { withLater })
      blocked = null
      store.toast(r.entry.summary)
      warn(r.warnings)
      await store.load()
      onchanged?.()
      await load()
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.data?.conflicts !== undefined) {
        blocked = { id: e.id, error: err.message, conflicts: err.data.conflicts ?? [] }
      } else {
        store.toast((err as Error).message, 'err')
      }
    }
    busy = false
  }

  async function restore(p: RestorePoint) {
    if (!(await ask(`Put the dashboard back as it was ${when(p.at)}? This is itself recorded, so you can undo it.`))) return
    busy = true
    try {
      const r = await api.post<{ entry: HistoryEntry; warnings?: string[] }>(`/api/history/points/${p.id}/restore`)
      store.toast(r.entry?.summary || 'Nothing to change: the dashboard is already like that')
      warn(r.warnings)
      await store.load()
      onchanged?.()
      await load()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
  }

  async function savePoint() {
    await store.run(() => api.post('/api/history/points'), 'Restore point saved')
    await load()
  }

  // "you" is the owner; other people are named; AI assistants by their token's name
  const me = $derived(store.state?.user)
  const mine = (e: HistoryEntry) => (e.actor === 'you' ? store.isOwner : e.source !== 'mcp' && e.actor === me?.name)
  const who = (e: HistoryEntry) =>
    mine(e) ? 'You' : e.actor === 'you' ? 'The owner' : e.source === 'mcp' ? `${e.actor} (AI)` : e.actor || 'CasaDash'
  // editors undo their own changes; the owner undoes any
  const mayUndo = (e: HistoryEntry) => store.isAdmin || mine(e)
</script>

<p class="muted small">
  Every change to your pages, groups, apps, widgets and appearance, made by you or by an AI assistant. <strong>Undo</strong> takes a
  change back; if something changed the same things later, CasaDash asks first. Passwords, tokens and plugin secrets are never kept
  here, and the history is not in backups.
</p>

{#if entries === null}
  <p class="muted">Loading…</p>
{:else if entries.length === 0}
  <p class="muted">No changes yet.</p>
{:else}
  <ul class="list">
    {#each entries as e (e.id)}
      <li class:undone={!!e.undoneBy}>
        <div class="row">
          <div class="grow">
            <div class="sum">{e.summary}</div>
            <div class="muted small">
              {who(e)} · {when(e.at)}
              {#if e.undoneBy}· <span class="tag">undone</span>{/if}
              {#if !e.undoable}· <span class="tag">can't be undone</span>{/if}
            </div>
          </div>
          {#if e.undoable && !e.undoneBy && mayUndo(e)}
            <button class="btn small" disabled={busy} onclick={() => undo(e)}><Icon name="undo" /> Undo</button>
          {/if}
        </div>
        {#if e.lines.length && !e.summary.toLowerCase().endsWith(e.lines.join('; ').toLowerCase())}
          <button class="link small" onclick={() => (open[e.id] = !open[e.id])}>{open[e.id] ? 'Hide details' : `Details (${e.lines.length})`}</button>
          {#if open[e.id]}
            <ul class="lines small">
              {#each e.lines as l, i (i)}<li>{l}</li>{/each}
            </ul>
          {/if}
        {/if}
        {#if blocked?.id === e.id}
          <div class="blocked small">
            <p>{blocked.error}.</p>
            {#if blocked.conflicts.length}
              <ul class="lines">
                {#each blocked.conflicts as c (c.id)}<li>{c.summary} <span class="muted">({c.actor === 'you' ? (store.isOwner ? 'you' : 'the owner') : c.actor})</span></li>{/each}
              </ul>
            {/if}
            <div class="row">
              {#if store.isAdmin}
                <button class="btn small danger" disabled={busy} onclick={() => undo(e, true)}>
                  {blocked.conflicts.length ? `Undo this and ${blocked.conflicts.length} later` : 'Undo anyway'}
                </button>
              {/if}
              <button class="btn small" onclick={() => (blocked = null)}>Cancel</button>
            </div>
          </div>
        {/if}
      </li>
    {/each}
  </ul>
  {#if more}<button class="btn small" onclick={older}>Show older</button>{/if}
{/if}

<h4>Restore points</h4>
<p class="muted small">
  A snapshot of the whole dashboard, taken before the first change of each day and before risky changes (deleting a page, an import, an
  AI setup proposal, an undo). Going back is recorded like any change.
</p>
{#if points.length === 0}
  <p class="muted small">None yet.</p>
{:else}
  <ul class="list">
    {#each points as p (p.id)}
      <li class="row">
        <div class="grow">
          <div>{p.reason}</div>
          <div class="muted small">{when(p.at)}</div>
        </div>
        {#if store.isAdmin}<button class="btn small" disabled={busy} onclick={() => restore(p)}>Go back</button>{/if}
      </li>
    {/each}
  </ul>
{/if}
<p><button class="btn small" onclick={savePoint}><Icon name="plus" /> Save a restore point now</button></p>

<style>
  .list {
    list-style: none;
    padding: 0;
    margin: 8px 0 12px;
    display: grid;
    gap: 6px;
  }
  .list > li {
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--card-2, rgba(255, 255, 255, 0.04));
  }
  .row {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .sum {
    overflow-wrap: anywhere;
  }
  .undone .sum {
    text-decoration: line-through;
    opacity: 0.6;
  }
  .tag {
    font-size: 0.85em;
    opacity: 0.8;
  }
  .lines {
    margin: 4px 0 0;
    padding-left: 18px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    color: var(--accent);
    cursor: pointer;
  }
  .blocked {
    margin-top: 8px;
    padding: 8px;
    border-radius: 6px;
    background: rgba(255, 170, 0, 0.1);
  }
  .blocked p {
    margin: 0 0 4px;
  }
</style>
