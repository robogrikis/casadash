<script lang="ts">
  // Settings → Notifications: what goes into the bell, what is pushed to
  // Discord or a webhook, and quiet hours. Addresses and tokens come back
  // masked; leaving the mask keeps the stored value.
  import { api, ApiError, type NotifyDest, type NotifySettings } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { clockLabel, halfHours } from '../lib/time'
  import Icon from './Icon.svelte'

  // timeFormat: Appearance → time format, so quiet hours read like the clock
  let { n = $bindable(), timeFormat = '' }: { n: NotifySettings; timeFormat?: string } = $props()
  let times = $derived(halfHours([n.quiet.from, n.quiet.to]))

  type Src = 'health' | 'actions' | 'ai' | 'detected' | 'tokens' | 'releases' | 'projects' | 'reports'
  const sources: [Src, string, string][] = [
    ['health', 'An app is down', 'After 5 minutes without an answer to its health check; the same entry turns "resolved" when it is back (pushed as a short message). Down 3 times within an hour: one "keeps dropping" message, then quiet until it has been up for 30 minutes.'],
    ['actions', 'An AI assistant asks for approval', 'A change request through MCP is waiting for you. Approve or reject it right in the bell.'],
    ['ai', 'An AI assistant changed something without asking', 'Only tokens allowed to skip approval do that. Undo it in History.'],
    ['detected', 'New apps found', 'Docker containers, network scan results and plugin suggestions not seen before. Checked every 10 minutes.'],
    ['tokens', 'An API token expires soon', 'A week before. Extend it by 30 days right in the bell.'],
    ['releases', 'New CasaDash and plugin versions', 'CasaDash then asks GitHub every 12 hours on its own. Off unless you turn it on.'],
    ['projects', 'New releases in Releases widgets', 'CasaDash then checks the projects of your Releases widgets in the background (each at most every 6 hours). Off unless you turn it on.'],
    ['reports', 'Problem reports', 'A logged-in user sent a problem with the flag button, with recent log lines (addresses and passwords hidden). Stays open until you mark it done.'],
  ]

  // groups by page, in the dashboard's order
  let pages = $derived(
    (store.state?.pages ?? [])
      .map((p) => ({ id: p.id, name: p.name, groups: (store.state?.groups ?? []).filter((g) => g.pageId === p.id) }))
      .filter((p) => p.groups.length),
  )
  function skip(id: number, on: boolean) {
    n.healthSkip = on ? [...n.healthSkip, id] : n.healthSkip.filter((x) => x !== id)
  }

  function add(kind: NotifyDest['kind']) {
    n.dests = [...n.dests, { id: '', kind, name: kind === 'discord' ? 'Discord' : 'Webhook', url: '', token: '', enabled: true }]
  }
  function remove(i: number) {
    n.dests = n.dests.filter((_, j) => j !== i)
  }
  let testing = $state<Record<number, string>>({})
  async function test(i: number, d: NotifyDest) {
    testing[i] = 'Sending…'
    try {
      await api.post('/api/notifications/test', d)
      testing[i] = 'Sent. Check that it arrived.'
    } catch (e) {
      testing[i] = e instanceof ApiError ? e.message : 'Sending failed'
    }
  }
  let anyPush = $derived(sources.some(([k]) => n[k].on && n[k].push))
</script>

<p class="muted small">
  The <Icon name="bell" /> bell in the header collects what needs your attention. Only you see it, never visitors. Tick <strong>Push</strong> to also send it
  to Discord or a webhook below.
</p>
<p class="muted small">
  <strong>Open</strong> entries (an app that is down, a request waiting, a report) stay at the top until they are resolved or you mark them done; the number on the bell
  counts them, red when one is a problem. The same thing happening again counts up on its entry (×3) instead of adding lines. Each entry has buttons for what
  fits: open the app, check now, approve, undo, extend, add a found app, release notes. The bell keeps 1000 entries for 90 days; open ones are never deleted. All of them are in the <strong>Log</strong> tab above.
</p>

<table class="sources">
  <thead><tr><th></th><th>Bell</th><th>Push</th></tr></thead>
  <tbody>
    {#each sources as [k, label, hint] (k)}
      <tr>
        <td>
          <div>{label}</div>
          <div class="muted small">{hint}</div>
        </td>
        <td><input type="checkbox" aria-label="{label}: in the bell" bind:checked={n[k].on} /></td>
        <td><input type="checkbox" aria-label="{label}: push" disabled={!n[k].on} bind:checked={n[k].push} /></td>
      </tr>
    {/each}
  </tbody>
</table>

{#if n.health.on && pages.length}
  <h4>Apps that are down</h4>
  <p class="muted small">Untick a group to stop notifications about its apps (for example a console that is often off). Only apps with a health check are watched.</p>
  <div class="groups">
    {#each pages as p (p.id)}
      {#if pages.length > 1}<div class="page muted small">{p.name}</div>{/if}
      {#each p.groups as g (g.id)}
        <label class="check group" title={g.name}>
          <input type="checkbox" checked={!n.healthSkip.includes(g.id)} onchange={(e) => skip(g.id, !(e.target as HTMLInputElement).checked)} />
          <span class="name">{g.name}</span>
        </label>
      {/each}
    {/each}
  </div>
{/if}

<h4>Send to</h4>
{#if !n.dests.length}
  <p class="muted small">Nowhere yet: notifications stay in the bell.</p>
{/if}
{#each n.dests as d, i (i)}
  <div class="dest">
    <div class="row">
      <label class="check"><input type="checkbox" role="switch" bind:checked={d.enabled} /> <strong>{d.kind === 'discord' ? 'Discord' : 'Webhook'}</strong></label>
      <span class="spacer"></span>
      <button class="btn small" disabled={!d.url} onclick={() => test(i, d)}>Send a test</button>
      <button class="btn small danger" title="Remove" aria-label="Remove" onclick={() => remove(i)}><Icon name="trash" /></button>
    </div>
    <label class="field"><span>Name</span><input type="text" bind:value={d.name} maxlength="40" /></label>
    {#if d.kind === 'discord'}
      <label class="field">
        <span>Webhook address</span>
        <input type="password" bind:value={d.url} placeholder="https://discord.com/api/webhooks/…" autocomplete="off" />
      </label>
      <p class="muted small">In Discord: channel settings → Integrations → Webhooks → New Webhook → Copy Webhook URL. The address is a password: CasaDash keeps it on the server and leaves it out of backups.</p>
    {:else}
      <label class="field">
        <span>Address</span>
        <input type="password" bind:value={d.url} placeholder="https://example.com/hook" autocomplete="off" />
      </label>
      <label class="field">
        <span>Token (optional, sent as <code>Authorization: Bearer</code>)</span>
        <input type="password" bind:value={d.token} autocomplete="off" />
      </label>
      <p class="muted small">
        CasaDash POSTs JSON: <code>{'{"source":"casadash","kind","level","title","body","at","link"}'}</code>. Works with Home Assistant, n8n, Node-RED,
        Apprise and the like.
      </p>
    {/if}
    {#if testing[i]}<p class="small">{testing[i]}</p>{/if}
  </div>
{/each}
<div class="row">
  <button class="btn small" onclick={() => add('discord')}><Icon name="plus" /> Discord</button>
  <button class="btn small" onclick={() => add('webhook')}><Icon name="plus" /> Webhook</button>
</div>
{#if n.dests.length && !anyPush}
  <p class="muted small">Tick <strong>Push</strong> above for what should be sent.</p>
{/if}

<h4>Quiet hours</h4>
<label class="check"><input type="checkbox" role="switch" bind:checked={n.quiet.on} /> Don't push between</label>
<div class="row">
  <select bind:value={n.quiet.from} disabled={!n.quiet.on} aria-label="Quiet from">
    {#each times as t (t)}<option value={t}>{clockLabel(t, timeFormat)}</option>{/each}
  </select>
  <span>and</span>
  <select bind:value={n.quiet.to} disabled={!n.quiet.on} aria-label="Quiet until">
    {#each times as t (t)}<option value={t}>{clockLabel(t, timeFormat)}</option>{/each}
  </select>
</div>
<p class="muted small">In the dashboard's time zone. The bell still collects everything. Click <strong>Save</strong> after changing anything here.</p>

<style>
  .sources {
    width: 100%;
    border-collapse: collapse;
    margin: 6px 0 4px;
  }
  .sources th {
    font-weight: 500;
    font-size: 12px;
    color: var(--text-dim);
    text-align: center;
    width: 48px;
  }
  .sources th:first-child {
    width: auto;
  }
  .sources td {
    padding: 7px 0;
    border-top: 1px solid var(--glass-border);
    vertical-align: top;
  }
  .sources td + td {
    text-align: center;
  }
  /* one group per line; long names wrap, even without spaces, and
     anything still too wide scrolls inside the list, not the drawer */
  .groups {
    display: flex;
    flex-direction: column;
    max-height: 260px;
    overflow: auto;
    padding: 4px 8px;
    border-radius: 10px;
    border: 1px solid var(--glass-border);
  }
  .page {
    margin: 8px 0 4px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .page:first-child {
    margin-top: 2px;
  }
  .group {
    align-items: flex-start;
    margin-bottom: 6px;
    min-width: 0;
  }
  .group input {
    flex: none;
    margin-top: 1px;
  }
  .name {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .dest {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    margin-bottom: 8px;
    border-radius: 12px;
    border: 1px solid var(--glass-border);
    background: var(--input);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .spacer {
    flex: 1;
  }
  .dest code {
    overflow-wrap: anywhere;
  }
  .dest {
    min-width: 0;
  }
  .row select {
    width: auto;
  }
  p.muted :global(svg) {
    width: 14px;
    height: 14px;
    vertical-align: -2px;
  }
</style>
