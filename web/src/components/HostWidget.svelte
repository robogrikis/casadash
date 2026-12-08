<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type HostStats } from '../lib/api'
  import { bytes, level, pct, rate, uptime } from '../lib/util'
  import Icon from './Icon.svelte'

  let s = $state<HostStats | null>(null)
  let err = $state('')

  async function tick() {
    try {
      s = await api.get<HostStats>('/api/widgets/host')
      err = ''
    } catch (e) {
      err = (e as Error).message
    }
  }

  onMount(() => {
    tick()
    const t = setInterval(tick, 3000)
    return () => clearInterval(t)
  })

  let mem = $derived(s ? pct(s.memUsed, s.memTotal) : 0)
  let disk = $derived(s ? pct(s.diskUsed, s.diskTotal) : 0)
</script>

<section class="glass widget">
  <header>
    <Icon name="cpu" />
    <h3>{s?.hostname || 'Docker host'}</h3>
    {#if s}<span class="muted small">up {uptime(s.uptime)}</span>{/if}
  </header>
  {#if err}
    <p class="err-text">{err}</p>
  {:else if s}
    <div class="metric">
      <div class="label"><span>CPU</span><span>{s.cpuPercent.toFixed(0)}% · {s.cpuCores} cores</span></div>
      <div class="bar"><i class={level(s.cpuPercent)} style="width:{s.cpuPercent}%"></i></div>
    </div>
    <div class="metric">
      <div class="label"><span>RAM</span><span>{bytes(s.memUsed)} / {bytes(s.memTotal)}</span></div>
      <div class="bar"><i class={level(mem)} style="width:{mem}%"></i></div>
    </div>
    <div class="metric">
      <div class="label"><span>Disk</span><span>{bytes(s.diskUsed)} / {bytes(s.diskTotal)}</span></div>
      <div class="bar"><i class={level(disk)} style="width:{disk}%"></i></div>
    </div>
    <div class="net">
      <span>↓ {rate(s.netRxRate)}</span>
      <span>↑ {rate(s.netTxRate)}</span>
      <span class="muted">load {s.load1.toFixed(2)}</span>
    </div>
  {:else}
    <p class="muted">Loading…</p>
  {/if}
</section>
