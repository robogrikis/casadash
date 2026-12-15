<script lang="ts">
  // Changes an AI assistant asked for through MCP (see docs/mcp.md). Nothing
  // happens until the admin approves a card here; rejected or ignored
  // requests do nothing (they expire after 10 minutes).
  import { onMount } from 'svelte'
  import { api, type ActionRequest } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { every } from '../lib/util'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  /** one tick box of a proposed setup (propose_setup) */
  interface Item {
    id: string
    kind: 'group' | 'app'
    group?: string
    name: string
    page?: string
    new?: boolean
    url?: string
    icon?: string
    description?: string
    healthCheck?: boolean
    duplicate?: boolean
    ticked: boolean
  }

  let items = $state<ActionRequest[]>([])
  let busy = $state<Record<string, boolean>>({})
  let now = $state(Date.now())
  /** ticked parts of proposals, by request id and item id */
  let picked = $state<Record<string, Record<string, boolean>>>({})

  const itemsOf = (a: ActionRequest) => (a.details?.items ?? []) as Item[]
  // set when a request first shows up (not while rendering)
  const picks = (a: ActionRequest): Record<string, boolean> => picked[a.id] ?? {}
  function toggleGroup(a: ActionRequest, g: Item, on: boolean) {
    const p = picked[a.id]
    p[g.id] = on
    for (const i of itemsOf(a)) if (i.group === g.id && !i.duplicate) p[i.id] = on
  }
  const chosen = (a: ActionRequest) => Object.entries(picks(a)).filter(([, v]) => v).map(([k]) => k)
  const chosenApps = (a: ActionRequest) => itemsOf(a).filter((i) => i.kind === 'app' && picks(a)[i.id]).length

  async function load() {
    if (!store.state?.authed) {
      items = []
      return
    }
    try {
      items = await api.get<ActionRequest[]>('/api/actions')
      for (const a of items) {
        if (a.selectable && !picked[a.id]) picked[a.id] = Object.fromEntries(itemsOf(a).map((i) => [i.id, i.ticked]))
      }
    } catch {
      /* logged out or offline: try again next round */
    }
    now = Date.now()
  }

  onMount(() => {
    load()
    return every(load, 3000)
  })

  async function decide(a: ActionRequest, approve: boolean) {
    busy[a.id] = true
    const body = approve && a.selectable ? { select: chosen(a) } : undefined
    const r = await store.run(() => api.post<ActionRequest>(`/api/actions/${a.id}/${approve ? 'approve' : 'reject'}`, body))
    if (r?.status === 'done' && a.selectable) {
      const res = r.result as { groupsCreated?: string[]; appsAdded?: string[] }
      store.toast(`Added ${res.appsAdded?.length ?? 0} apps, ${res.groupsCreated?.length ?? 0} new groups`)
    } else if (r?.status === 'done') store.toast('Done: ' + a.summary)
    else if (r?.status === 'failed') store.toast(`It didn't work: ${r.error}`, 'err')
    else if (r?.status === 'rejected') store.toast('Rejected')
    busy[a.id] = false
    await load()
  }

  const left = (a: ActionRequest) => {
    const m = Math.max(0, Math.ceil((new Date(a.expires).getTime() - now) / 60000))
    return m <= 1 ? 'expires in a minute' : `expires in ${m} min`
  }
  const show = (v: unknown) => (Array.isArray(v) ? v.join('; ') : typeof v === 'object' && v ? JSON.stringify(v) : String(v))
  const details = (a: ActionRequest) =>
    Object.entries(a.details ?? {}).filter(([k, v]) => k !== 'warning' && k !== 'items' && k !== 'note' && v !== '' && v !== null)
</script>

{#if items.length}
  <div class="requests" role="region" aria-label="Changes waiting for your approval">
    {#each items as a (a.id)}
      <div class="req glass" class:destructive={a.destructive}>
        <div class="head">
          <Icon name="sparkle" />
          <span><strong>{a.token}</strong> asks to:</span>
        </div>
        <p class="summary">{a.summary}</p>
        {#if a.details?.warning}<p class="warn small">{a.details.warning}</p>{/if}
        {#if a.details?.note}<p class="note small">“{a.details.note}”</p>{/if}
        {#if a.selectable}
          <div class="items">
            {#each itemsOf(a) as it (it.id)}
              {#if it.kind === 'group'}
                <label class="grp">
                  <input type="checkbox" checked={picks(a)[it.id]} onchange={(e) => toggleGroup(a, it, e.currentTarget.checked)} />
                  <strong>{it.name}</strong>
                  <span class="tag">{it.new ? 'new group' : 'existing group'}</span>
                  {#if it.page}<span class="muted small">on {it.page}</span>{/if}
                </label>
              {:else}
                <label class="app" class:dup={it.duplicate} title={it.url}>
                  <input type="checkbox" checked={picks(a)[it.id]} onchange={(e) => (picked[a.id][it.id] = e.currentTarget.checked)} />
                  <AppIcon icon={it.icon ?? ''} name={it.name} size={20} />
                  <span class="aname">{it.name}<span class="muted small url">{it.url}</span></span>
                  {#if it.duplicate}<span class="tag">already there</span>{/if}
                </label>
              {/if}
            {/each}
          </div>
        {/if}
        {#if details(a).length}
          <details>
            <summary class="small muted">Details</summary>
            <dl class="small">
              {#each details(a) as [k, v] (k)}<dt>{k}</dt><dd>{show(v)}</dd>{/each}
            </dl>
          </details>
        {/if}
        <div class="row">
          <span class="muted small">{left(a)}</span>
          <span class="spacer"></span>
          <button class="btn small" disabled={busy[a.id]} onclick={() => decide(a, false)}><Icon name="x" /> Reject</button>
          <button
            class="btn small {a.destructive ? 'danger' : 'primary'}"
            disabled={busy[a.id] || (a.selectable && chosen(a).length === 0)}
            onclick={() => decide(a, true)}
            ><Icon name="check" /> {a.selectable ? `Add ${chosenApps(a)} selected` : 'Approve'}</button
          >
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .requests {
    position: fixed;
    right: 20px;
    bottom: calc(20px + env(safe-area-inset-bottom));
    z-index: 90;
    width: min(420px, calc(100vw - 40px));
    max-height: calc(100vh - 40px);
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .req {
    padding: 12px 14px;
    border-radius: 14px;
    background: var(--glass-strong);
    border: 1px solid var(--accent);
    animation: up 0.2s ease;
  }
  .req.destructive {
    border-color: var(--warn);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 13px;
  }
  .head :global(svg),
  .btn :global(svg) {
    width: 13px;
    height: 13px;
  }
  .summary {
    margin: 6px 0;
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .warn {
    color: var(--warn);
    margin: 0 0 6px;
  }
  .note {
    margin: 0 0 6px;
    font-style: italic;
    opacity: 0.85;
  }
  .items {
    max-height: 45vh;
    overflow-y: auto;
    margin: 6px 0;
    padding-right: 4px;
  }
  .grp,
  .app {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 3px 0;
    font-size: 13px;
    cursor: pointer;
  }
  .grp {
    margin-top: 6px;
  }
  .app {
    padding-left: 20px;
  }
  .app.dup {
    opacity: 0.6;
  }
  .aname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .url {
    margin-left: 6px;
  }
  .tag {
    font-size: 10px;
    padding: 0 6px;
    border-radius: 999px;
    border: 1px solid var(--glass-border);
    white-space: nowrap;
  }
  dl {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 2px 10px;
    margin: 6px 0;
  }
  dt {
    opacity: 0.7;
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 8px;
  }
  .spacer {
    flex: 1;
  }
  @keyframes up {
    from {
      transform: translateY(10px);
      opacity: 0;
    }
  }
</style>
