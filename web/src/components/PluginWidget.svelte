<script lang="ts">
  // Renders one plugin widget (list or stats). Data comes from the server,
  // which fetches and caches it; this only polls the cached result.
  import { onMount } from 'svelte'
  import { api, type WidgetResult, type WidgetSummary } from '../lib/api'
  import { level } from '../lib/util'
  import AppIcon from './AppIcon.svelte'

  let { w }: { w: WidgetSummary } = $props()
  let res = $state<WidgetResult | null>(null)
  let err = $state('')

  async function tick() {
    try {
      res = await api.get<WidgetResult>(`/api/widgets/plugin/${encodeURIComponent(w.id)}`)
      err = ''
    } catch (e) {
      err = (e as Error).message
    }
  }

  onMount(() => {
    tick()
    const t = setInterval(tick, 60_000)
    return () => clearInterval(t)
  })

  let title = $derived(w.title || res?.title || w.plugin)
</script>

<section class="glass widget plugin">
  <header>
    {#if w.icon}<span class="pi"><AppIcon icon={w.icon} name={title} size={18} /></span>{/if}
    <h3 title={title}>
      {#if res?.link}<a href={res.link} target="_blank" rel="noopener noreferrer">{title}</a>{:else}{title}{/if}
    </h3>
  </header>
  {#if err || res?.error}
    <p class="err-text small">{err || res?.error}</p>
  {:else if !res}
    <p class="muted small">Loading…</p>
  {:else}
    {#if res.stats?.length}
      <div class="stats">
        {#each res.stats as st, i (i)}
          <div class="stat">
            <div class="v">{st.value || '–'}</div>
            <div class="muted small">{st.label}</div>
          </div>
        {/each}
      </div>
    {/if}
    {#if res.meters?.length}
      <div class="meters">
        {#each res.meters as mt, i (i)}
          <div class="metric">
            <div class="label"><span>{mt.label}</span><span>{mt.value ?? `${mt.percent.toFixed(0)}%`}</span></div>
            <div class="bar"><i class={level(mt.percent)} style="width: {mt.percent}%"></i></div>
          </div>
        {/each}
      </div>
    {/if}
    {#if res.type === 'list' && !res.items?.length}
      <p class="muted small">Nothing yet.</p>
    {:else if res.items?.length}
      <ul>
        {#each res.items as it, i (i)}
          <li>
            {#if it.link}
              <a href={it.link} target="_blank" rel="noopener noreferrer">{it.title}</a>
            {:else}
              <span>{it.title}</span>
            {/if}
            {#if it.meta}<span class="muted small">{it.meta}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>

<style>
  .pi {
    display: inline-flex;
    width: 18px;
    height: 18px;
  }
  h3 a {
    text-decoration: none;
  }
  h3 a:hover {
    text-decoration: underline;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 6px 0;
    border-top: 1px solid var(--glass-border);
    font-size: 13px;
    line-height: 1.35;
  }
  li:first-child {
    border-top: none;
    padding-top: 0;
  }
  li a {
    text-decoration: none;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  li a:hover {
    color: var(--accent);
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(90px, 1fr));
    gap: 10px;
  }
  .stats + .meters,
  .stats + ul,
  .meters + ul {
    margin-top: 12px;
  }
  .stat .v {
    font-size: 20px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
</style>
