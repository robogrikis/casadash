<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type PulseData, type PulseResource } from '../lib/api'
  import { bytes, level, uptime } from '../lib/util'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let data = $state<PulseData | null>(null)
  let err = $state('')
  let tab = $state(localStorage.getItem('casadash.pulseTab') ?? 'guests')
  let showStopped = $state(false)

  async function tick() {
    try {
      data = await api.get<PulseData>('/api/widgets/pulse')
      err = ''
    } catch (e) {
      err = (e as Error).message
    }
  }

  onMount(() => {
    tick()
    const t = setInterval(tick, 10000)
    return () => clearInterval(t)
  })

  const LABEL: Record<string, string> = {
    node: 'Nodes', host: 'Hosts', 'docker-host': 'Docker hosts', pbs: 'Backup', vm: 'VMs', lxc: 'LXC',
    docker: 'Containers', storage: 'Storage', other: 'Other',
  }
  const INFRA = ['node', 'host', 'docker-host', 'pbs']
  const TABS: { id: string; label: string; kinds: string[] }[] = [
    { id: 'guests', label: 'VMs & LXC', kinds: ['vm', 'lxc'] },
    { id: 'docker', label: 'Docker', kinds: ['docker'] },
    { id: 'storage', label: 'Storage', kinds: ['storage'] },
    { id: 'other', label: 'Other', kinds: ['other'] },
  ]

  let infra = $derived((data?.resources ?? []).filter((r) => INFRA.includes(r.kind)))
  let tabs = $derived(TABS.filter((t) => t.kinds.some((k) => data?.counts[k]?.total)))
  let activeTab = $derived(tabs.find((t) => t.id === tab) ?? tabs[0])
  let inTab = $derived((data?.resources ?? []).filter((r) => activeTab?.kinds.includes(r.kind)))
  let listed = $derived(inTab.filter((r) => showStopped || r.up))
  let total = $derived(Object.values(data?.counts ?? {}).reduce((a, c) => a + c.total, 0))
  let upCount = $derived(Object.values(data?.counts ?? {}).reduce((a, c) => a + c.up, 0))
  let crit = $derived((data?.alerts ?? []).filter((a) => a.level === 'critical').length)

  function setTab(id: string) {
    tab = id
    localStorage.setItem('casadash.pulseTab', id)
  }

  function pctText(r: PulseResource) {
    return r.memTotal ? `${bytes(r.memUsed, 0)} / ${bytes(r.memTotal, 0)}` : `${r.memPct.toFixed(0)}%`
  }
</script>

<section class="glass widget">
  <header>
    <AppIcon icon="pulse" name="Pulse" size={20} />
    <h3>Pulse</h3>
    {#if data}<span class="muted small">{upCount}/{total} up</span>{/if}
    {#if data?.url}
      <a class="open" href={data.url} target="_blank" rel="noopener noreferrer" title="Open Pulse"><Icon name="external" /></a>
    {/if}
  </header>

  {#if err}
    <p class="err-text">{err}</p>
  {:else if !data}
    <p class="muted">Loading…</p>
  {:else if total === 0}
    <p class="muted small">Pulse answered, but reported nothing to show. Check that Pulse has finished its first poll.</p>
  {:else}
    {#if data.alerts.length}
      <div class="alerts" class:crit>
        {#each data.alerts.slice(0, 4) as a (a.id)}
          <div class="alert {a.level}" title={a.message}>
            <span class="lvl"></span>
            <strong>{a.resource}</strong>
            <span class="msg">{a.message}</span>
          </div>
        {/each}
        {#if data.alerts.length > 4}
          <a class="muted small more" href={data.url} target="_blank" rel="noopener noreferrer">+{data.alerts.length - 4} more alerts in Pulse ↗</a>
        {/if}
      </div>
    {/if}

    <div class="chips">
      {#each Object.entries(LABEL).filter(([k]) => data!.counts[k]?.total) as [k, label] (k)}
        {@const c = data.counts[k]}
        <span class="chip" class:bad={c.up < c.total && INFRA.includes(k)} title="{c.up} of {c.total} up">
          <b>{c.up}</b>/{c.total} {label}
        </span>
      {/each}
    </div>

    {#each infra as r (r.id)}
      <div class="node">
        <div class="row nodehead">
          <span class="dot" class:up={r.up} class:down={!r.up}></span>
          <strong>{r.name}</strong>
          <span class="muted small">{LABEL[r.kind]?.replace(/s$/, '')}</span>
          <span class="spacer"></span>
          {#if r.uptime}<span class="muted small">up {uptime(r.uptime)}</span>{/if}
        </div>
        {#if r.up}
          {#if r.cpu >= 0}
            <div class="metric">
              <div class="label"><span>CPU</span><span>{r.cpu.toFixed(0)}%</span></div>
              <div class="bar"><i class={level(r.cpu)} style="width:{Math.min(100, r.cpu)}%"></i></div>
            </div>
          {/if}
          {#if r.memPct > 0}
            <div class="metric">
              <div class="label"><span>RAM</span><span>{pctText(r)}</span></div>
              <div class="bar"><i class={level(r.memPct)} style="width:{r.memPct}%"></i></div>
            </div>
          {/if}
          {#if r.diskPct > 0}
            <div class="metric">
              <div class="label"><span>Disk</span><span>{r.diskTotal > 1e6 ? `${bytes(r.diskUsed, 0)} / ${bytes(r.diskTotal, 0)}` : `${r.diskPct.toFixed(0)}%`}</span></div>
              <div class="bar"><i class={level(r.diskPct)} style="width:{r.diskPct}%"></i></div>
            </div>
          {/if}
        {/if}
      </div>
    {/each}

    {#if tabs.length}
      <div class="tabs">
        {#each tabs as t (t.id)}
          <button class:active={activeTab?.id === t.id} onclick={() => setTab(t.id)}>{t.label}</button>
        {/each}
      </div>
      <div class="list">
        {#each listed as r (r.id)}
          <div class="item" title="{r.type}{r.parent ? ' on ' + r.parent : ''} · {r.status}{r.uptime ? ' · up ' + uptime(r.uptime) : ''}">
            <span class="dot" class:up={r.up}></span>
            {#if r.kind === 'vm' || r.kind === 'lxc'}<span class="badge {r.kind}">{r.kind === 'vm' ? 'VM' : 'CT'}</span>{/if}
            <span class="iname">{r.name}</span>
            {#if r.up}
              {#if r.kind === 'storage'}
                <span class="muted small num">{r.diskPct.toFixed(0)}%</span>
              {:else}
                <span class="muted small num">{r.cpu >= 0 ? r.cpu.toFixed(0) + '%' : ''}</span>
                <span class="muted small num mem">{r.memUsed ? bytes(r.memUsed, 0) : r.memPct ? r.memPct.toFixed(0) + '%' : ''}</span>
              {/if}
            {:else}
              <span class="muted small">{r.status || 'off'}</span>
            {/if}
          </div>
        {:else}
          <p class="muted small">Nothing running here.</p>
        {/each}
      </div>
      {#if inTab.length > listed.length || showStopped}
        <button class="btn small toggle" onclick={() => (showStopped = !showStopped)}>
          {showStopped ? 'Hide stopped' : `Show ${inTab.length - listed.length} stopped`}
        </button>
      {/if}
    {/if}
  {/if}
</section>

<style>
  .open {
    display: grid;
    place-items: center;
    opacity: 0.7;
  }
  .open:hover {
    opacity: 1;
  }
  .open :global(svg) {
    width: 15px;
    height: 15px;
  }
  .alerts {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-bottom: 12px;
  }
  .alert {
    display: flex;
    align-items: baseline;
    gap: 7px;
    font-size: 12.5px;
    padding: 6px 9px;
    border-radius: 9px;
    background: color-mix(in srgb, var(--warn) 16%, transparent);
  }
  .alert.critical {
    background: color-mix(in srgb, var(--crit) 18%, transparent);
  }
  .lvl {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--warn);
    flex: none;
    align-self: center;
  }
  .critical .lvl {
    background: var(--crit);
  }
  .msg {
    color: var(--text-dim);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .more {
    text-decoration: none;
    padding-left: 4px;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
    margin-bottom: 12px;
  }
  .chip {
    font-size: 11.5px;
    padding: 2px 8px;
    border-radius: 99px;
    background: var(--input);
    color: var(--text-dim);
  }
  .chip b {
    color: var(--text);
  }
  .chip.bad b {
    color: var(--crit);
  }
  .node {
    padding-bottom: 10px;
    margin-bottom: 10px;
    border-bottom: 1px solid var(--glass-border);
  }
  .nodehead {
    margin-bottom: 8px;
    font-size: 14px;
  }
  .tabs {
    display: flex;
    gap: 3px;
    padding: 3px;
    border-radius: 10px;
    background: var(--input);
    margin-bottom: 6px;
  }
  .tabs button {
    flex: 1;
    border: none;
    background: none;
    padding: 4px 6px;
    border-radius: 8px;
    cursor: pointer;
    font-size: 12px;
  }
  .tabs button.active {
    background: var(--accent);
    color: #fff;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 1px;
    max-height: 300px;
    overflow-y: auto;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 2px;
    font-size: 13px;
  }
  .iname {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .num {
    font-variant-numeric: tabular-nums;
    min-width: 32px;
    text-align: right;
  }
  .mem {
    min-width: 50px;
  }
  .badge {
    font-size: 10px;
    font-weight: 700;
    padding: 1px 5px;
    border-radius: 5px;
    background: rgba(79, 140, 255, 0.25);
  }
  .badge.lxc {
    background: rgba(62, 207, 142, 0.22);
  }
  .toggle {
    margin-top: 8px;
  }
</style>
