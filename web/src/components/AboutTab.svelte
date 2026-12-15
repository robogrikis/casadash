<script lang="ts">
  // Versions, links, and whether a newer CasaDash is out. The server asks
  // GitHub only when this tab is opened (at most twice a day).
  import { onMount } from 'svelte'
  import { onDestroy } from 'svelte'
  import { api, ApiError, type AboutInfo, type UpdateInfo } from '../lib/api'
  import { dayText } from '../lib/util'
  import Icon from './Icon.svelte'

  let info = $state<AboutInfo | null>(null)
  let err = $state('')
  let checking = $state(false)

  // ---- updating from here (install.sh installs; see internal/updater) ----
  let confirming = $state(false)
  let upd = $state<UpdateInfo | null>(null)
  let updErr = $state('')
  let asked = $state(0) // when the admin started an update (ms)
  let away = $state(false) // CasaDash isn't answering: it's restarting
  let timer: ReturnType<typeof setTimeout> | undefined
  onDestroy(() => clearTimeout(timer))

  async function startUpdate() {
    if (!info?.latest) return
    updErr = ''
    try {
      upd = await api.post<UpdateInfo>('/api/update', { version: info.latest.version })
      asked = Date.now()
      confirming = false
      poll()
    } catch (e) {
      updErr = e instanceof ApiError ? e.message : 'Asking for the update failed'
    }
  }
  /** follows the update, also while CasaDash restarts, for up to 15 minutes */
  async function poll() {
    try {
      upd = await api.get<UpdateInfo>('/api/update')
      away = false
    } catch {
      away = true
    }
    const st = upd?.status
    const finished = st?.finished && new Date(st.finished).getTime() >= asked - 5000
    if (finished && st?.state === 'done') {
      // the new version serves a new page: load it
      timer = setTimeout(() => location.reload(), 2500)
      return
    }
    if (finished || Date.now() - asked > 15 * 60_000) return
    timer = setTimeout(poll, 2000)
  }
  let following = $derived(asked > 0)
  let st = $derived(upd?.status ?? info?.update?.status ?? null)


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
  onMount(async () => {
    await load()
    // an update still running (e.g. the drawer was reopened): follow it
    if (info?.update?.running) {
      asked = Date.now() - 60_000
      poll()
    }
  })

  const day = (s: string) => (s ? dayText(s) : '')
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
      {#if info.latest.notes}
        <details class="notes">
          <summary>Release notes</summary>
          <div class="notes-text">{info.latest.notes}</div>
        </details>
      {/if}
      {#if following}
        <!-- shown below -->
      {:else if info.update.kind === 'script'}
        {#if !confirming}
          <button class="btn primary small" disabled={info.update.running} onclick={() => (confirming = true)}>
            <Icon name="refresh" /> {info.update.running ? 'Updating…' : `Update to ${info.latest.version}`}
          </button>
        {:else}
          <div class="confirm">
            <p class="small"><strong>Update to {info.latest.version}?</strong> Read the release notes above first.</p>
            <ul class="small">
              <li>CasaDash stops for about a minute while the new version is downloaded, checked and started.</li>
              <li>The database is backed up and the old version kept. If the new one doesn't start, the old one is put back by itself.</li>
              <li><strong>The first time,</strong> keep a way back you control: if CasaDash runs in a VM or container (Proxmox, Unraid, TrueNAS…), take a snapshot first; otherwise back up its data folder.</li>
            </ul>
            <div class="row">
              <button class="btn primary small" onclick={startUpdate}>Update now</button>
              <button class="btn small" onclick={() => (confirming = false)}>Cancel</button>
            </div>
          </div>
        {/if}
        {#if updErr}<p class="err-text small">{updErr}</p>{/if}
      {:else if info.update.kind === 'docker'}
        <p class="muted small">This CasaDash runs in Docker. Update it by pulling the new image, next to your compose file:</p>
        <pre class="cmd">docker compose pull &amp;&amp; docker compose up -d</pre>
        <p class="muted small">Your settings stay.</p>
      {:else}
        <p class="muted small">
          To update, run <code>install.sh</code> again the way you installed CasaDash. Your settings stay. Running it once with this version also lets you update from
          here next time.
        </p>
      {/if}
    {:else if info.latest}
      <p>You have the latest version{info.version === 'dev' ? ' (development build)' : ''}. <span class="muted small">Latest release: {info.latest.version}</span></p>
    {:else}
      <p class="muted">No release information yet.</p>
    {/if}
    {#if following || (st && st.state !== 'running' && st.finished && Date.now() - new Date(st.finished).getTime() < 24 * 3600_000)}
      <div class="progress" class:bad={st?.state === 'failed' || st?.state === 'rolledback'}>
        {#if following && (!st || !st.finished || new Date(st.finished).getTime() < asked - 5000)}
          <p class="small"><strong>Updating…</strong> {away ? 'CasaDash is restarting' : st?.state === 'running' ? st.step : 'Waiting for the updater to start'}</p>
          <p class="muted small">Keep this open; the page reloads when the new version is up.</p>
        {:else if st?.state === 'done'}
          <p class="small"><strong>Updated to {st.to}</strong> (from {st.from}).{#if following} Reloading…{/if}</p>
        {:else if st}
          <p class="small"><strong>{st.state === 'rolledback' ? `The update to ${st.to} didn't work` : `The update to ${st.to} failed`}</strong></p>
          <p class="small">{st.message}</p>
        {/if}
      </div>
    {/if}
    {#if info.checkError}<p class="err-text small">Couldn't check: {info.checkError}</p>{/if}
    <div class="row">
      <span class="muted small">Checked {ago(info.checked)}</span>
      <span class="spacer"></span>
      <button class="btn small" disabled={checking} onclick={() => load(true)}><Icon name="refresh" /> {checking ? 'Checking…' : 'Check now'}</button>
    </div>
  </div>
  <p class="muted small">Checked on GitHub while this tab is open, at most twice a day.</p>

  <h4>Plugins</h4>
  <ul class="plugs">
    {#each info.plugins as p (p.id)}
      <li><span>{p.name}</span><span class="muted small">{p.version} · {kinds[p.kind] ?? p.kind}</span></li>
    {/each}
  </ul>
  <p class="muted small">Native plugins update with CasaDash; others in the Plugins tab.</p>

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
  .notes {
    margin: 0 0 10px;
  }
  .notes summary {
    cursor: pointer;
    color: var(--accent);
  }
  /* plain text, never HTML: the notes come from GitHub */
  .notes-text {
    white-space: pre-wrap;
    max-height: 260px;
    overflow: auto;
    margin-top: 6px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--input);
    font-size: 12px;
  }
  .confirm {
    padding: 10px 12px;
    border-radius: 10px;
    border: 1px solid var(--glass-border);
    background: var(--input);
  }
  .confirm ul {
    margin: 0 0 8px;
    padding-left: 18px;
  }
  .cmd {
    margin: 0 0 6px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--input);
    white-space: pre-wrap;
    user-select: all;
  }
  .progress {
    margin: 4px 0 8px;
    padding: 8px 12px;
    border-radius: 10px;
    border: 1px solid var(--accent);
  }
  .progress.bad {
    border-color: var(--warn);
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
