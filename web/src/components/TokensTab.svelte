<script lang="ts">
  // API tokens let AI assistants (MCP clients such as Claude Code) read the
  // dashboard through /mcp. A token is shown once; the server keeps a hash.
  import { onMount } from 'svelte'
  import { api, type ApiToken } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { dayText } from '../lib/util'
  import Icon from './Icon.svelte'

  let tokens = $state<ApiToken[] | null>(null)
  let name = $state('Claude Code')
  let days = $state(90)
  let made = $state<{ token: string; name: string } | null>(null)
  let busy = $state(false)

  async function load() {
    try {
      tokens = await api.get<ApiToken[]>('/api/tokens')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(load)

  async function create() {
    busy = true
    try {
      const r = await api.post<{ token: string; info: ApiToken }>('/api/tokens', { name, days })
      made = { token: r.token, name: r.info.name }
      await load()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
  }

  async function revoke(t: ApiToken) {
    if (!confirm(`Revoke "${t.name}"? Programs using it lose access at once. This can't be undone.`)) return
    try {
      await api.del(`/api/tokens/${t.id}`)
      if (made && t.prefix && made.token.startsWith(t.prefix)) made = null
      store.toast('Token revoked')
      await load()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      store.toast('Copied')
    } catch {
      store.toast('Copy failed: select the text and copy it by hand', 'err')
    }
  }

  const endpoint = `${location.origin}/mcp`
  const command = (tok: string) => `claude mcp add --transport http casadash ${endpoint} --header "Authorization: Bearer ${tok}"`
  const expired = (t: ApiToken) => !!t.expires && new Date(t.expires).getTime() <= Date.now()
  const ago = (s?: string) => {
    if (!s) return 'never used'
    const m = Math.round((Date.now() - new Date(s).getTime()) / 60000)
    return 'used ' + (m < 2 ? 'just now' : m < 60 ? `${m} min ago` : m < 2880 ? `${Math.round(m / 60)} h ago` : dayText(s))
  }
</script>

<p class="muted small first">
  AI assistants such as Claude Code and Claude Desktop can read your dashboard through CasaDash's MCP server at
  <code>{endpoint}</code>: apps, health checks, Docker containers, widgets and detected apps. Tokens are read-only and
  never see passwords or other secrets.
</p>

<h4>New token</h4>
<div class="new">
  <label class="field grow"><span>Name</span><input type="text" bind:value={name} maxlength="60" placeholder="e.g. Claude Code on my laptop" /></label>
  <label class="field"
    ><span>Expires</span>
    <select bind:value={days}>
      <option value={30}>in 30 days</option>
      <option value={90}>in 90 days</option>
      <option value={365}>in a year</option>
      <option value={0}>never</option>
    </select>
  </label>
  <button class="btn primary" disabled={busy || !name.trim()} onclick={create}><Icon name="plus" /> Create</button>
</div>

{#if made}
  <div class="card made">
    <p><strong>Token for “{made.name}”</strong>. Copy it now: it won't be shown again.</p>
    <div class="row nowrap">
      <input type="text" readonly value={made.token} onfocus={(e) => (e.currentTarget as HTMLInputElement).select()} />
      <button class="btn small" onclick={() => copy(made!.token)}><Icon name="copy" /> Copy</button>
    </div>
    <p class="small">Add CasaDash to Claude Code (run this on the computer where you use it):</p>
    <pre>{command(made.token)}</pre>
    <div class="row">
      <button class="btn small" onclick={() => copy(command(made!.token))}><Icon name="copy" /> Copy command</button>
      <span class="spacer"></span>
      <button class="btn small" onclick={() => (made = null)}>Done</button>
    </div>
    <p class="muted small">
      Then ask Claude, for example, “Which of my apps are down?”. Claude keeps the token in its own settings file, so treat that
      file like a password. For Claude Desktop and other clients, see the <a href="https://github.com/robogrikis/casadash/blob/main/docs/mcp.md" target="_blank" rel="noreferrer">MCP guide <Icon name="external" /></a>.
    </p>
  </div>
{/if}

<h4>Tokens</h4>
{#if !tokens}
  <p class="muted">Loading…</p>
{:else if tokens.length === 0}
  <p class="muted small">No tokens yet, so the MCP server lets nobody in.</p>
{:else}
  <ul class="list">
    {#each tokens as t (t.id)}
      <li class:expired={expired(t)}>
        <div class="grow">
          <div><strong>{t.name}</strong> <code class="small">{t.prefix}…</code></div>
          <div class="muted small">
            made {dayText(t.created)} ·
            {#if expired(t)}<span class="err-text">expired {dayText(t.expires!)}</span>{:else if t.expires}expires {dayText(t.expires)}{:else}never expires{/if}
            · {ago(t.lastUsed)}
          </div>
        </div>
        <button class="btn small danger" onclick={() => revoke(t)}><Icon name="trash" /> Revoke</button>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .first {
    margin-top: 4px;
  }
  .new {
    display: flex;
    gap: 8px;
    align-items: flex-end;
    flex-wrap: wrap;
  }
  .new .field {
    margin: 0;
  }
  .new .btn {
    margin-bottom: 1px;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .card {
    margin-top: 12px;
    padding: 12px 14px;
    border-radius: 12px;
    border: 1px solid var(--accent);
    background: var(--glass);
  }
  .card p {
    margin: 0 0 8px;
  }
  .card pre {
    white-space: pre-wrap;
    word-break: break-all;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }
  .nowrap input {
    flex: 1;
    min-width: 0;
    font-family: ui-monospace, monospace;
  }
  .spacer {
    flex: 1;
  }
  .list {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .list li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--glass-border);
  }
  .list li.expired strong {
    opacity: 0.6;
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
