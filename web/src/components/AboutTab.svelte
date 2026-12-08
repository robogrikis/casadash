<script lang="ts">
  // Versions, links, and whether a newer CasaDash is out. The server asks
  // GitHub only when this tab is opened (at most twice a day).
  import { onMount } from 'svelte'
  import { api, type AboutInfo } from '../lib/api'
  import Icon from './Icon.svelte'

  let info = $state<AboutInfo | null>(null)
  let err = $state('')
  let checking = $state(false)

  async function load(check = false) {
    checking = check
    try {
      info = await api.get<AboutInfo>('/api/about' + (check ? '?check=1' : ''))
      err = ''
    } catch (e) {
      err = (e as Error).message
    }
    checking = false
  }
  onMount(() => load())

  const day = (s: string) => (s ? new Date(s).toLocaleDateString() : '')
  const ago = (s: string) => {
    if (!s) return ''
    const m = Math.round((Date.now() - new Date(s).getTime()) / 60000)
    return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : `${Math.round(m / 60)} h ago`
  }
  const kinds: Record<string, string> = { native: 'Native', sandboxed: 'Sandboxed', light: 'Light' }
</script>

{#if err}
  <p class="err-text">{err}</p>
{:else if !info}
  <p class="muted">Loading…</p>
{:else}
  <div class="head">
    <img src="/favicon.svg" alt="" />
    <div>
      <strong>CasaDash {info.version}</strong>
      <div class="muted small">{info.go} · {info.os} · running since {day(info.started)}</div>
    </div>
  </div>

  <h4>Updates</h4>
  <div class="card" class:new={info.newer}>
    {#if info.newer && info.latest}
      <p><strong>CasaDash {info.latest.version} is out</strong> <span class="muted small">({day(info.latest.published)})</span></p>
      <p class="small">
        <a href={info.latest.url} target="_blank" rel="noreferrer">What's new <Icon name="external" /></a>
      </p>
      <p class="muted small">
        To update: on an LXC or VM run <code>install.sh</code> again (as you installed it); with Docker run
        <code>docker compose pull &amp;&amp; docker compose up -d</code>. Your settings stay.
      </p>
    {:else if info.latest}
      <p>You have the latest version{info.version === 'dev' ? ' (development build)' : ''}. <span class="muted small">Latest release: {info.latest.version}</span></p>
    {:else}
      <p class="muted">No release information yet.</p>
    {/if}
    {#if info.checkError}<p class="err-text small">Couldn't check: {info.checkError}</p>{/if}
    <div class="row">
      <span class="muted small">Checked {ago(info.checked)}</span>
      <span class="spacer"></span>
      <button class="btn small" disabled={checking} onclick={() => load(true)}><Icon name="refresh" /> {checking ? 'Checking…' : 'Check now'}</button>
    </div>
  </div>
  <p class="muted small">CasaDash looks for a new release only while this tab is open, at most twice a day. It asks GitHub for the latest version number and sends nothing about your dashboard.</p>

  <h4>Plugins</h4>
  <ul class="plugs">
    {#each info.plugins as p (p.id)}
      <li><span>{p.name}</span><span class="muted small">{p.version} · {kinds[p.kind] ?? p.kind}</span></li>
    {/each}
  </ul>
  <p class="muted small">Native plugins update with CasaDash; updates for the others show in the Plugins tab.</p>

  <h4>Links</h4>
  <ul class="links">
    <li><a href={info.repo} target="_blank" rel="noreferrer">CasaDash on GitHub <Icon name="external" /></a></li>
    <li><a href={info.releases} target="_blank" rel="noreferrer">Releases and changes <Icon name="external" /></a></li>
    <li><a href={info.pluginsRepo} target="_blank" rel="noreferrer">casadash-plugins (plugins and SDK) <Icon name="external" /></a></li>
    <li><a href={info.docs} target="_blank" rel="noreferrer">How plugins work <Icon name="external" /></a></li>
    <li><a href={info.review} target="_blank" rel="noreferrer">Checking a plugin before you trust it <Icon name="external" /></a></li>
    <li><a href={info.issues} target="_blank" rel="noreferrer">Report a problem <Icon name="external" /></a> <span class="muted small">(attach the diagnostics from Import / Backup)</span></li>
    <li><a href={info.credits} target="_blank" rel="noreferrer">Credits <Icon name="external" /></a></li>
  </ul>
  <p class="muted small">CasaDash is free software under the {info.license} license. Much of it was written with AI assistance; see the README.</p>
{/if}

<style>
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin: 6px 0 4px;
  }
  .head img {
    width: 40px;
    height: 40px;
  }
  .head strong {
    font-size: 17px;
  }
  .card {
    padding: 12px 14px;
    border-radius: 12px;
    border: 1px solid var(--glass-border);
    background: var(--glass);
  }
  .card.new {
    border-color: var(--accent);
  }
  .card p {
    margin: 0 0 8px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .spacer {
    flex: 1;
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .plugs li {
    display: flex;
    justify-content: space-between;
    padding: 5px 0;
    border-bottom: 1px solid var(--glass-border);
  }
  .links li {
    padding: 4px 0;
  }
  a {
    color: var(--accent);
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  a :global(svg),
  .btn :global(svg) {
    width: 13px;
    height: 13px;
  }
</style>
