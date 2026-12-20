<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // API tokens let AI assistants (MCP clients such as Claude Code) read the
  // dashboard through /mcp and, if allowed, ask for changes that the admin
  // approves on the dashboard. A token is shown once; the server keeps a hash.
  import { onMount } from 'svelte'
  import { api, type ApiToken } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { dayText } from '../lib/util'
  import Icon from './Icon.svelte'

  let tokens = $state<ApiToken[] | null>(null)
  let name = $state('Claude Code')
  let days = $state(90)
  /** read: only read; ask: changes wait for approval here; direct: changes run at once */
  let perm = $state<'read' | 'ask' | 'direct'>('read')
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
      const r = await api.post<{ token: string; info: ApiToken }>('/api/tokens', { name, days, actions: perm !== 'read', direct: perm === 'direct' })
      made = { token: r.token, name: r.info.name }
      await load()
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
  }

  // editing a token in place: same token, so clients keep working
  let editing = $state<{ id: number; name: string; perm: 'read' | 'ask' | 'direct'; days: number }>({ id: 0, name: '', perm: 'read', days: -1 })
  const permOf = (t: ApiToken): 'read' | 'ask' | 'direct' =>
    !t.scopes.includes('actions') ? 'read' : t.scopes.includes('direct') ? 'direct' : 'ask'

  function startEdit(t: ApiToken) {
    editing = { id: t.id, name: t.name, perm: permOf(t), days: -1 }
  }

  async function saveEdit() {
    const e = editing
    busy = true
    try {
      await api.put(`/api/tokens/${e.id}`, {
        name: e.name,
        actions: e.perm !== 'read',
        direct: e.perm === 'direct',
        ...(e.days >= 0 ? { days: e.days } : {}),
      })
      store.toast('Token saved: the AI app keeps working with it')
      editing = { id: 0, name: '', perm: 'read', days: -1 }
      await load()
    } catch (err) {
      store.toast((err as Error).message, 'err')
    }
    busy = false
  }

  async function revoke(t: ApiToken) {
    if (!(await ask({ text: `Revoke "${t.name}"? Programs using it lose access at once. This can't be undone.`, ok: 'Revoke', danger: true }))) return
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
  const permText = (t: ApiToken) =>
    !t.scopes.includes('actions') ? 'read only' : t.scopes.includes('direct') ? 'changes without approval' : 'changes need your approval'
  const expired = (t: ApiToken) => !!t.expires && new Date(t.expires).getTime() <= Date.now()
  const ago = (s?: string) => {
    if (!s) return 'never used'
    const m = Math.round((Date.now() - new Date(s).getTime()) / 60000)
    return 'used ' + (m < 2 ? 'just now' : m < 60 ? `${m} min ago` : m < 2880 ? `${Math.round(m / 60)} h ago` : dayText(s))
  }
</script>

<p class="muted small first">
  AI assistants such as Claude Code and Claude Desktop can read your dashboard through CasaDash's MCP server at
  <code>{endpoint}</code>: apps, health checks, Docker containers, widgets and detected apps. Tokens never see passwords or
  other secrets.
</p>
<p class="muted small">
  A token can also be allowed to <strong>ask for changes</strong>: apps, groups and pages, set up your whole dashboard,
  the wallpaper and theme, plugin widgets (never their API keys), network scans, and starting, stopping or restarting
  containers. Installing a plugin always needs your approval. Each request then waits as a card on
  your dashboard until you approve or reject it. You can change a token's permission and expiry later with <strong>Edit</strong>,
  without connecting your AI app again.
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
  <label class="field"
    ><span>It may</span>
    <select bind:value={perm}>
      <option value="read">only read</option>
      <option value="ask">ask for changes (you approve here)</option>
      <option value="direct">change things without asking you</option>
    </select>
  </label>
  <button class="btn primary" disabled={busy || !name.trim()} onclick={create}><Icon name="plus" /> Create</button>
</div>
{#if perm === 'direct'}
  <p class="small warn-text">
    Changes from this token run at once. The only check left is your AI app's own “allow this tool?” prompt, which can be
    switched to “always allow”. Choose this only for an assistant you watch.
  </p>
{/if}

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
          <div><strong>{t.name}</strong> <code class="small">{t.prefix}…</code> <span class="perm" class:can={t.scopes.includes('actions')}>{permText(t)}</span></div>
          <div class="muted small">
            made {dayText(t.created)} ·
            {#if expired(t)}<span class="err-text">expired {dayText(t.expires!)}</span>{:else if t.expires}expires {dayText(t.expires)}{:else}never expires{/if}
            · {ago(t.lastUsed)}
          </div>
        </div>
        <button class="btn small" onclick={() => (editing.id === t.id ? (editing.id = 0) : startEdit(t))}><Icon name="edit" /> Edit</button>
        <button class="btn small danger" onclick={() => revoke(t)}><Icon name="trash" /> Revoke</button>
      </li>
      {#if editing.id === t.id}
        <li class="edit">
          <div class="new">
            <label class="field grow"><span>Name</span><input type="text" bind:value={editing.name} maxlength="60" /></label>
            <label class="field"
              ><span>It may</span>
              <select bind:value={editing.perm}>
                <option value="read">only read</option>
                <option value="ask">ask for changes (you approve here)</option>
                <option value="direct">change things without asking you</option>
              </select>
            </label>
            <label class="field"
              ><span>Expires</span>
              <select bind:value={editing.days}>
                <option value={-1}>{t.expires ? `keep (${dayText(t.expires)})` : 'keep (never)'}</option>
                <option value={30}>in 30 days</option>
                <option value={90}>in 90 days</option>
                <option value={365}>in a year</option>
                <option value={0}>never</option>
              </select>
            </label>
          </div>
          {#if editing.perm === 'direct'}
            <p class="small warn-text">Changes from this token will run at once, checked only by your AI app's own prompt.</p>
          {/if}
          <p class="muted small">The token stays the same, so your AI app keeps working: no need to connect it again.</p>
          <div class="row">
            <button class="btn small primary" disabled={busy} onclick={saveEdit}><Icon name="check" /> Save</button>
            <button class="btn small" onclick={() => (editing.id = 0)}>Cancel</button>
          </div>
        </li>
      {/if}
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
  .new .grow {
    flex-basis: 100%;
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
  .perm {
    font-size: 11px;
    padding: 1px 7px;
    border-radius: 999px;
    border: 1px solid var(--glass-border);
    opacity: 0.8;
    white-space: nowrap;
  }
  .perm.can {
    border-color: var(--accent);
  }
  .warn-text {
    color: var(--warn, #e0a030);
    margin: 8px 0 0;
  }
  .list li.edit {
    display: block;
    padding: 10px 0 12px;
  }
  .list li.edit .row {
    margin: 8px 0 0;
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
