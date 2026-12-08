<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type Container, type EndpointContainers, type Suggestion } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'

  let { onclose }: { onclose: () => void } = $props()

  let eps = $state<EndpointContainers[] | null>(null)
  let suggestions = $state<Suggestion[]>([])
  let busy = $state<Record<string, string>>({})
  let filter = $state('')

  async function load() {
    try {
      const [a, b] = await Promise.all([
        api.get<EndpointContainers[]>('/api/docker'),
        api.get<Suggestion[]>('/api/docker/suggestions'),
      ])
      eps = a
      suggestions = b
    } catch (e) {
      store.toast((e as Error).message, 'err')
      eps = []
    }
  }

  onMount(() => {
    load()
    const t = setInterval(load, 8000)
    return () => clearInterval(t)
  })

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

  function addSuggestion(s: Suggestion) {
    const group = s.group ? store.state?.groups.find((g) => g.name.toLowerCase() === s.group!.toLowerCase()) : undefined
    store.tileEditor = {
      tile: { name: s.name, url: s.url, icon: s.icon, description: s.description, newTab: true, ping: true, groupId: group?.id },
    }
  }

  function stateClass(c: Container) {
    if (c.state === 'running') return c.status.includes('unhealthy') ? 'down' : 'up'
    return c.state === 'exited' || c.state === 'dead' ? 'down' : ''
  }
</script>

<Modal title="Docker" {onclose} side width={560}>
  {#if eps === null}
    <p class="muted">Loading…</p>
  {:else if eps.length === 0}
    <p class="muted">No Docker endpoints yet. Add one under <strong>Settings → Docker</strong> (run the CasaDash agent on each Docker host).</p>
    <button class="btn" onclick={() => { onclose(); store.settingsOpen = true }}>Open settings</button>
  {:else}
    {#if suggestions.length}
      <section class="sugs">
        <h4><Icon name="sparkle" /> Detected apps not on the dashboard</h4>
        <div class="suglist">
          {#each suggestions as s (s.endpoint + s.container + s.url)}
            <button class="sug" onclick={() => addSuggestion(s)} title="{s.url} ({s.endpoint})">
              <AppIcon icon={s.icon} name={s.name} size={26} />
              <span>{s.name}</span>
              <Icon name="plus" />
            </button>
          {/each}
        </div>
      </section>
    {/if}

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
                  <button class="act" title="Stop" onclick={() => confirm(`Stop ${c.name}?`) && act(ep.id, c, 'stop')}><Icon name="stop" /></button>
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
  h4 {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 4px 0 8px;
    font-size: 13px;
    font-weight: 600;
  }
  :global(.body) h3 :global(svg),
  h4 :global(svg),
  .sug :global(svg) {
    width: 14px;
    height: 14px;
  }
  .small {
    font-size: 12px;
    font-weight: 400;
  }
  .filter {
    margin: 10px 0 0;
  }
  .sugs {
    padding: 12px;
    border-radius: 14px;
    background: color-mix(in srgb, var(--accent) 14%, transparent);
    border: 1px solid color-mix(in srgb, var(--accent) 40%, transparent);
  }
  .suglist {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .sug {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px 4px 5px;
    border-radius: 10px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    cursor: pointer;
    font-size: 13px;
  }
  .sug:hover {
    background: var(--glass-hover);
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
