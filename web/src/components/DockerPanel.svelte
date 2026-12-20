<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  import { onMount } from 'svelte'
  import { api, type Container, type EndpointContainers, type ScanStatus, type Suggestion, type Suggestions } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { dayText, every } from '../lib/util'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'
  import SuggestionList, { type Sug } from './SuggestionList.svelte'

  let { onclose }: { onclose: () => void } = $props()

  let eps = $state<EndpointContainers[] | null>(null)
  let suggestions = $state<Suggestion[]>([])
  let dismissed = $state(0)
  let busy = $state<Record<string, string>>({})
  let filter = $state('')
  let scan = $state<ScanStatus | null>(null)
  let network = $state('')
  let otherNet = $state(false)

  async function load() {
    try {
      const [a, b, c] = await Promise.all([
        api.get<EndpointContainers[]>('/api/docker'),
        api.get<Suggestions>('/api/suggestions'),
        api.get<ScanStatus>('/api/scan'),
      ])
      eps = a
      suggestions = b.items
      dismissed = b.dismissed
      scan = c
    } catch (e) {
      store.toast((e as Error).message, 'err')
      eps = []
    }
  }

  onMount(() => {
    load()
    const slow = every(load, 8000)
    // while a scan runs, look more often
    const fast = every(() => scan?.running && load(), 2000)
    return () => {
      slow()
      fast()
    }
  })

  async function startScan() {
    try {
      scan = await api.post<ScanStatus>('/api/scan', { network: otherNet ? network.trim() : '' })
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }

  const ago = (s: string) => {
    const m = Math.round((Date.now() - new Date(s).getTime()) / 60000)
    return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : dayText(s)
  }

  async function act(ep: string, c: Container, action: string) {
    busy[c.id] = action
    try {
      await api.post(`/api/docker/${ep}/${c.id}/${action}`)
      store.toast(`${c.name}: ${action} ok`)
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    delete busy[c.id]
    load()
  }

  // Manager URL without a per-stack part: "https://x.lan/compose/{stack}" -> "https://x.lan".
  function manageHome(u: string): string {
    if (!u.includes('{stack}')) return u
    try {
      return new URL(u.replaceAll('{stack}', 'x')).origin
    } catch {
      return u
    }
  }

  function stacks(cs: Container[]) {
    const q = filter.toLowerCase()
    const m = new Map<string, Container[]>()
    for (const c of cs) {
      if (q && !c.name.toLowerCase().includes(q) && !c.image.toLowerCase().includes(q) && !(c.project ?? '').includes(q)) continue
      const k = c.project || '(standalone)'
      if (!m.has(k)) m.set(k, [])
      m.get(k)!.push(c)
    }
    return [...m.entries()]
  }

  // Docker's suggestions and those of plugins (web pages a plugin found on a device)
  let sugs = $derived<Sug[]>(
    suggestions.map((s) => ({
      id: `${s.source}|${s.widget ?? s.from}|${s.key ?? s.container}|${s.url}`,
      name: s.name,
      url: s.url,
      icon: s.icon,
      description: s.description,
      group: s.group,
      from: s.source === 'network' ? `found by the network scan${s.description ? ', ' + s.description : ''}` : s.from,
      dismiss: () => dismiss(s),
    })),
  )

  async function restore() {
    try {
      await api.del('/api/suggestions/dismissed')
      await load()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }

  async function dismiss(s: Suggestion) {
    try {
      await api.post('/api/suggestions/dismiss', { widget: s.widget, key: s.key })
      suggestions = suggestions.filter((x) => x !== s)
      dismissed++
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }

  function stateClass(c: Container) {
    if (c.state === 'running') return c.status.includes('unhealthy') ? 'down' : 'up'
    return c.state === 'exited' || c.state === 'dead' ? 'down' : ''
  }
</script>

<Modal title="Detected apps" {onclose} side width={560}>
  {#if eps === null}
    <p class="muted">Loading…</p>
  {:else}
    <SuggestionList items={sugs} title="Not on your dashboard yet" />
    <p class="muted small hint">
      {#if sugs.length}Press + to add an app (you can rename it first), × to stop suggesting it.{:else}Nothing new to add: apps found in Docker, by plugins (for example a device-finder plugin) and by a network scan show here.{/if}
      {#if dismissed}<button class="link" onclick={restore}>Show {dismissed} dismissed again</button>{/if}
    </p>
    <div class="scan">
      <div class="scanrow">
        <button class="btn small" disabled={scan?.running} onclick={startScan}><Icon name="search" /> {scan?.running ? 'Scanning…' : 'Scan network'}</button>
        <span class="muted small">
          {#if scan?.running}
            Looking for web pages on {scan.networks?.join(', ')} (up to a minute and a half)…
          {:else if scan?.finished}
            Last scan {ago(scan.finished)}: {scan.found} web page{scan.found === 1 ? '' : 's'} on {scan.networks?.join(', ')}.
            {#if scan.error}<span class="err-text">{scan.error}</span>{/if}
          {:else}
            Finds routers, NAS boxes, printers and other web pages outside Docker.
          {/if}
        </span>
      </div>
      <label class="muted small other"><input type="checkbox" bind:checked={otherNet} /> Scan another network</label>
      {#if otherNet}
        <input type="text" class="netinput" bind:value={network} placeholder="192.168.1.0/24" />
        <p class="muted small">Use this when CasaDash runs in Docker without host networking: then it only sees its container network.</p>
      {/if}
      <p class="muted small">CasaDash checks common web ports on private addresses of that network, only when you click.</p>
    </div>
    {#if eps.length === 0}
      <p class="muted small">Docker: no endpoints yet. Add one under <strong>Settings → Docker</strong> (run the CasaDash agent on each Docker host) to see and control containers here.</p>
    {:else}
    <input type="search" placeholder="Filter containers…" bind:value={filter} class="filter" />

    {#each eps as ep (ep.id)}
      <section class="ep">
        <h3>
          {ep.name}
          <span class="muted small">{ep.containers.filter((c) => c.state === 'running').length}/{ep.containers.length} running</span>
          {#if ep.manageUrl}
            <a class="btn small" href={manageHome(ep.manageUrl)} target="_blank" rel="noopener noreferrer"><Icon name="external" /> Manage</a>
          {/if}
        </h3>
        {#if ep.error}<p class="err-text">{ep.error}</p>{/if}
        {#each stacks(ep.containers) as [stack, cs] (stack)}
          <div class="stack">
            <div class="stackhead">
              <span>{stack}</span>
              {#if ep.manageUrl?.includes('{stack}') && stack !== '(standalone)'}
                <a href={ep.manageUrl.replaceAll('{stack}', encodeURIComponent(stack))} target="_blank" rel="noopener noreferrer" class="muted small">open stack ↗</a>
              {/if}
            </div>
            {#each cs as c (c.id)}
              <div class="ct">
                <span class="dot {stateClass(c)}"></span>
                <div class="info">
                  <div class="cname">{c.name}</div>
                  <div class="muted small">{c.status} · {c.image}</div>
                </div>
                {#if c.ports.some((p) => p.public) && ep.hostAddr}
                  {@const p = c.ports.find((p) => p.public)!}
                  <a class="btn small" href="http://{ep.hostAddr}:{p.public}" target="_blank" rel="noopener noreferrer" title="Open port {p.public}">:{p.public}</a>
                {/if}
                {#if busy[c.id]}
                  <span class="muted small">{busy[c.id]}…</span>
                {:else if c.state === 'running'}
                  <button class="act" title="Restart" onclick={() => act(ep.id, c, 'restart')}><Icon name="restart" /></button>
                  <button class="act" title="Stop" onclick={async () => (await ask({ text: `Stop ${c.name}?`, ok: 'Stop', danger: true })) && act(ep.id, c, 'stop')}><Icon name="stop" /></button>
                {:else}
                  <button class="act" title="Start" onclick={() => act(ep.id, c, 'start')}><Icon name="play" /></button>
                {/if}
              </div>
            {/each}
          </div>
        {/each}
      </section>
    {/each}
  {/if}
  {/if}
</Modal>

<style>
  h3 {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 15px;
    margin: 18px 0 8px;
  }
  h3 .btn {
    margin-left: auto;
  }
  :global(.body) h3 :global(svg) {
    width: 14px;
    height: 14px;
  }
  .small {
    font-size: 12px;
    font-weight: 400;
  }
  .hint {
    margin: 8px 0 0;
  }
  .scan {
    margin: 12px 0 0;
    padding: 10px 12px;
    border: 1px solid var(--glass-border);
    border-radius: 12px;
  }
  .scan p {
    margin: 6px 0 0;
  }
  .scanrow {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .scanrow :global(svg) {
    width: 13px;
    height: 13px;
  }
  .other {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-top: 8px;
  }
  .netinput {
    margin-top: 6px;
    max-width: 220px;
  }
  .filter {
    margin: 10px 0 0;
  }
  .stack {
    margin-bottom: 10px;
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    overflow: hidden;
  }
  .stackhead {
    display: flex;
    justify-content: space-between;
    padding: 6px 12px;
    font-size: 12.5px;
    font-weight: 650;
    background: var(--input);
  }
  .stackhead a {
    font-weight: 400;
    text-decoration: none;
  }
  .ct {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border-top: 1px solid var(--glass-border);
  }
  .info {
    flex: 1;
    min-width: 0;
  }
  .info > div {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cname {
    font-size: 14px;
    font-weight: 550;
  }
  .act {
    width: 30px;
    height: 30px;
    display: grid;
    place-items: center;
    border-radius: 9px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    cursor: pointer;
  }
  .act:hover {
    background: var(--accent);
    color: #fff;
  }
  .act :global(svg) {
    width: 14px;
    height: 14px;
  }
</style>
