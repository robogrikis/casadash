<script lang="ts">
  // Users and how they sign in (owner only). Editors change the dashboard,
  // viewers only see what logged-in users see. Proxy login and single
  // sign-on are off until the owner turns them on; the password always works.
  import { onMount } from 'svelte'
  import { api, type Role, type SignInSettings, type User } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'

  const MASK = '••••••••'
  let users = $state<User[] | null>(null)
  let si = $state<SignInSettings | null>(null)
  let callbackUrl = $state('')
  let yourAddress = $state('')
  let trustedText = $state('')
  let busy = $state(false)

  async function load() {
    try {
      users = await api.get<User[]>('/api/users')
      const r = await api.get<{ signin: SignInSettings; callbackUrl: string; yourAddress: string }>('/api/signin')
      si = r.signin
      callbackUrl = r.callbackUrl
      yourAddress = r.yourAddress
      trustedText = si.proxy.trusted.join('\n')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(load)

  // ---- users ----
  let nu = $state<{ name: string; role: Role; password: string }>({ name: '', role: 'viewer', password: '' })
  async function add() {
    busy = true
    const r = await store.run(() => api.post('/api/users', nu), `${nu.name} added`)
    if (r) nu = { name: '', role: 'viewer', password: '' }
    await load()
    busy = false
  }
  let editing = $state<{ id: number; name: string; role: Role; password: string; clear: boolean } | null>(null)
  async function save() {
    const e = editing!
    const body: Record<string, unknown> = { name: e.name, role: e.role }
    if (e.password) body.password = e.password
    else if (e.clear) body.password = ''
    busy = true
    if (await store.run(() => api.put(`/api/users/${e.id}`, body), 'User saved')) editing = null
    await load()
    busy = false
  }
  async function remove(u: User) {
    if (!confirm(`Remove ${u.name}? They are signed out everywhere.`)) return
    await store.run(() => api.del(`/api/users/${u.id}`), `${u.name} removed`)
    await load()
  }

  // ---- sign-in ----
  async function saveSignIn() {
    if (!si) return
    busy = true
    si.proxy.trusted = trustedText.split(/[\s,]+/).filter(Boolean)
    const r = await store.run(() => api.put<SignInSettings>('/api/signin', si), 'Sign-in settings saved')
    if (r) await load()
    busy = false
  }
  const roleHint: Record<Role, string> = {
    owner: 'Everything, including users, plugins, Docker, tokens and backups',
    editor: 'Pages, groups, apps, the appearance and CasaDash’s own widgets',
    viewer: 'Sees what logged-in users see (private pages too), changes nothing',
  }
</script>

{#if !users || !si}
  <p class="muted">Loading…</p>
{:else}
  <p class="muted small">Everyone here logs in at this dashboard. Viewers see private pages and apps; editors also change the dashboard; only the owner (you) manages users, plugins, Docker, tokens and backups.</p>
  <ul class="list">
    {#each users as u (u.id)}
      <li>
        <div class="grow">
          <strong>{u.name}</strong>
          {#if u.you}<span class="muted small">(you)</span>{/if}
          <div class="muted small">{u.role}: {roleHint[u.role]}{u.password ? '' : ' · no password (single sign-on or proxy only)'}</div>
        </div>
        <button class="btn small" onclick={() => (editing = editing?.id === u.id ? null : { id: u.id, name: u.name, role: u.role, password: '', clear: false })}><Icon name="edit" /> Edit</button>
        {#if u.role !== 'owner'}<button class="btn small danger" onclick={() => remove(u)}><Icon name="trash" /> Remove</button>{/if}
      </li>
      {#if editing?.id === u.id}
        <li class="edit">
          <label class="field"><span>Name</span><input type="text" bind:value={editing.name} autocapitalize="off" spellcheck="false" /></label>
          {#if u.role !== 'owner'}
            <label class="field"
              ><span>Role</span>
              <select bind:value={editing.role}><option value="viewer">Viewer</option><option value="editor">Editor</option></select>
            </label>
          {/if}
          <label class="field"><span>New password (8+ characters, empty keeps it)</span><input type="password" bind:value={editing.password} autocomplete="new-password" /></label>
          {#if u.role !== 'owner' && u.password}
            <label class="check"><input type="checkbox" bind:checked={editing.clear} /> Remove the password (single sign-on or proxy only)</label>
          {/if}
          <div class="row">
            <button class="btn small primary" disabled={busy} onclick={save}>Save</button>
            <button class="btn small" onclick={() => (editing = null)}>Cancel</button>
          </div>
          <small class="muted">A new name or password signs them out everywhere.</small>
        </li>
      {/if}
    {/each}
  </ul>

  <h4>Add a user</h4>
  <div class="row wrap">
    <label class="field grow"><span>Name (or email)</span><input type="text" bind:value={nu.name} autocapitalize="off" spellcheck="false" placeholder="e.g. alex" /></label>
    <label class="field"
      ><span>Role</span>
      <select bind:value={nu.role}><option value="viewer">Viewer</option><option value="editor">Editor</option></select>
    </label>
  </div>
  <label class="field"><span>Password (8+ characters; leave empty if they only use single sign-on or the proxy)</span><input type="password" bind:value={nu.password} autocomplete="new-password" /></label>
  <button class="btn" disabled={busy || !nu.name.trim()} onclick={add}><Icon name="plus" /> Add user</button>

  <h4>Single sign-on (OpenID Connect)</h4>
  <p class="muted small">A “Sign in with …” button on the login form, for Authentik, Authelia, Keycloak, Pocket ID and other OpenID providers. People sign in as the CasaDash user with the same name. The password login keeps working, also when the provider is down.</p>
  <label class="check"><input type="checkbox" bind:checked={si.oidc.enabled} /> Turn on single sign-on</label>
  <label class="field"><span>Provider address (issuer)</span><input type="url" bind:value={si.oidc.issuer} placeholder="https://auth.example.com/application/o/casadash" /></label>
  <div class="row wrap">
    <label class="field grow"><span>Client ID</span><input type="text" bind:value={si.oidc.clientId} autocapitalize="off" spellcheck="false" /></label>
    <label class="field grow"><span>Client secret</span><input type="password" bind:value={si.oidc.clientSecret} autocomplete="off" placeholder={si.oidc.clientSecret === MASK ? '' : 'empty for a public client'} /></label>
  </div>
  <label class="field"><span>This dashboard’s address, as people open it</span><input type="url" bind:value={si.oidc.publicUrl} placeholder="https://dash.example.com" /></label>
  {#if si.oidc.publicUrl}
    <p class="muted small">Redirect URI to enter at the provider: <code>{callbackUrl || si.oidc.publicUrl.replace(/\/$/, '') + '/api/auth/oidc/callback'}</code> (save first if you changed the address)</p>
  {/if}
  <div class="row wrap">
    <label class="field grow"><span>Button label</span><input type="text" bind:value={si.oidc.label} maxlength="40" placeholder="Authentik" /></label>
    <label class="field"
      ><span>Match users by</span>
      <select bind:value={si.oidc.claim}><option value="preferred_username">User name</option><option value="email">Verified email</option></select>
    </label>
    <label class="field"
      ><span>Unknown people</span>
      <select bind:value={si.oidc.autoCreate}><option value="">Refuse</option><option value="viewer">Add as viewer</option><option value="editor">Add as editor</option></select>
    </label>
  </div>

  <h4>Login through a reverse proxy</h4>
  <p class="muted small">If Authelia, Authentik or Nginx Proxy Manager with an auth provider signs people in before they reach CasaDash, it can pass the user name in a header. CasaDash believes that header only on connections that come straight from the addresses below.</p>
  <label class="check"><input type="checkbox" bind:checked={si.proxy.enabled} /> Turn on proxy login</label>
  <label class="field"
    ><span>Your proxy’s addresses or networks, one per line</span>
    <textarea rows="2" bind:value={trustedText} placeholder="192.168.1.5&#10;172.18.0.0/16"></textarea>
  </label>
  {#if yourAddress}<p class="muted small">This page reached CasaDash from <code>{yourAddress}</code>. If you opened it through your proxy, that is the proxy’s address.</p>{/if}
  <div class="row wrap">
    <label class="field grow"><span>User name header</span><input type="text" bind:value={si.proxy.header} placeholder="Remote-User" /></label>
    <label class="field"
      ><span>Unknown names</span>
      <select bind:value={si.proxy.autoCreate}><option value="">Refuse</option><option value="viewer">Add as viewer</option><option value="editor">Add as editor</option></select>
    </label>
  </div>
  <label class="field"><span>Log out address (optional, the proxy’s own logout)</span><input type="url" bind:value={si.proxy.logoutUrl} placeholder="https://auth.example.com/logout" /></label>
  <p class="muted small">Make sure people can’t reach CasaDash around the proxy, or anyone could send that header. Authelia sends <code>Remote-User</code>; Authentik sends <code>X-authentik-username</code>. Your owner account is called <strong>{users.find((u) => u.role === 'owner')?.name}</strong>: the proxy signs in as the owner only for that name.</p>
  <button class="btn primary" disabled={busy} onclick={saveSignIn}><Icon name="check" /> Save sign-in settings</button>
{/if}

<style>
  .list {
    list-style: none;
    padding: 0;
    margin: 0 0 8px;
  }
  .list li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line, rgba(127, 127, 127, 0.2));
  }
  .list li.edit {
    display: block;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .row {
    display: flex;
    gap: 8px;
    align-items: flex-end;
  }
  .wrap {
    flex-wrap: wrap;
  }
  textarea {
    width: 100%;
    font-family: ui-monospace, monospace;
  }
  code {
    word-break: break-all;
  }
</style>
