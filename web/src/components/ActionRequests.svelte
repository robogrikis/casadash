<script lang="ts">
  // Changes an AI assistant asked for through MCP (see docs/mcp.md). Nothing
  // happens until the admin approves a card here; rejected or ignored
  // requests do nothing (they expire after 10 minutes).
  import { onMount } from 'svelte'
  import { api, type ActionRequest } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { every } from '../lib/util'
  import Icon from './Icon.svelte'

  let items = $state<ActionRequest[]>([])
  let busy = $state<Record<string, boolean>>({})
  let now = $state(Date.now())

  async function load() {
    if (!store.state?.authed) {
      items = []
      return
    }
    try {
      items = await api.get<ActionRequest[]>('/api/actions')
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
    const r = await store.run(() => api.post<ActionRequest>(`/api/actions/${a.id}/${approve ? 'approve' : 'reject'}`))
    if (r?.status === 'done') store.toast('Done: ' + a.summary)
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
  const details = (a: ActionRequest) => Object.entries(a.details ?? {}).filter(([k, v]) => k !== 'warning' && v !== '' && v !== null)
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
          <button class="btn small {a.destructive ? 'danger' : 'primary'}" disabled={busy[a.id]} onclick={() => decide(a, true)}
            ><Icon name="check" /> Approve</button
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
    bottom: 20px;
    z-index: 90;
    width: min(380px, calc(100vw - 40px));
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
