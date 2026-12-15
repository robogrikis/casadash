<script lang="ts">
  // Settings → Notifications: what goes into the bell, what is pushed to
  // Discord or a webhook, and quiet hours. Addresses and tokens come back
  // masked; leaving the mask keeps the stored value.
  import { api, ApiError, type NotifyDest, type NotifySettings } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'

  let { n = $bindable() }: { n: NotifySettings } = $props()

  type Src = 'health' | 'actions' | 'ai' | 'detected' | 'tokens' | 'releases'
  const sources: [Src, string, string][] = [
    ['health', 'An app is down', 'After 5 minutes without an answer to its health check, and again when it is back.'],
    ['actions', 'An AI assistant asks for approval', 'A change request through MCP is waiting for you.'],
    ['ai', 'An AI assistant changed something without asking', 'Only tokens allowed to skip approval do that. Undo it in History.'],
    ['detected', 'New apps found', 'Docker containers, network scan results and plugin suggestions not seen before. Checked every 10 minutes.'],
    ['tokens', 'An API token expires soon', 'A week before.'],
    ['releases', 'New CasaDash and plugin versions', 'CasaDash then asks GitHub every 12 hours on its own. Off unless you turn it on.'],
  ]

  let groups = $derived(
    (store.state?.groups ?? []).map((g) => ({
      id: g.id,
      name: g.name,
      page: store.state?.pages.find((p) => p.id === g.pageId)?.name ?? '',
    })),
  )
  let multiPage = $derived((store.state?.pages.length ?? 0) > 1)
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

{#if n.health.on && groups.length}
  <h4>Apps that are down</h4>
  <p class="muted small">Untick a group to stop notifications about its apps (for example a console that is often off). Only apps with a health check are watched.</p>
  <div class="groups">
    {#each groups as g (g.id)}
      <label class="check">
        <input type="checkbox" checked={!n.healthSkip.includes(g.id)} onchange={(e) => skip(g.id, !(e.target as HTMLInputElement).checked)} />
        {g.name}{#if multiPage}<span class="muted"> · {g.page}</span>{/if}
      </label>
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
      <label class="check"><input type="checkbox" bind:checked={d.enabled} /> <strong>{d.kind === 'discord' ? 'Discord' : 'Webhook'}</strong></label>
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
<label class="check"><input type="checkbox" bind:checked={n.quiet.on} /> Don't push between</label>
<div class="row">
  <input type="time" bind:value={n.quiet.from} disabled={!n.quiet.on} aria-label="Quiet from" />
  <span>and</span>
  <input type="time" bind:value={n.quiet.to} disabled={!n.quiet.on} aria-label="Quiet until" />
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
  .groups {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 2px 12px;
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
  input[type='time'] {
    width: auto;
  }
  :global(.muted) :global(svg) {
    width: 14px;
    height: 14px;
    vertical-align: -2px;
  }
</style>
