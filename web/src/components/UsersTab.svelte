<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // Users, their groups and how they sign in. A group is a set of switches;
  // nobody can give out switches they don't have, and only the owner hands
  // on ownership. Sign-in settings are the owner's alone. Proxy login and
  // single sign-on are off until the owner turns them on; the password
  // always works.
  import { onMount } from 'svelte'
  import { api, type Perm, type SignInSettings, type User, type UserGroup } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'

  const MASK = '••••••••'
  let users = $state<User[] | null>(null)
  let groups = $state<UserGroup[]>([])
  // groups people new to CasaDash may join by signing in: none that manage
  // users, the system or tokens (the server refuses those too)
  let newcomerGroups = $derived(
    groups.filter((g) => g.id !== 'owner' && g.id !== 'admin' && !g.perms.some((p) => p === 'users' || p === 'system' || p === 'tokens')),
  )
  let si = $state<SignInSettings | null>(null)
  let callbackUrl = $state('')
  let yourAddress = $state('')
  let trustedText = $state('')
  let busy = $state(false)

  async function load() {
    try {
      users = await api.get<User[]>('/api/users')
      groups = (await api.get<{ groups: UserGroup[] }>('/api/usergroups')).groups
      if (store.isOwner) {
        const r = await api.get<{ signin: SignInSettings; callbackUrl: string; yourAddress: string }>('/api/signin')
        si = r.signin
        callbackUrl = r.callbackUrl
        yourAddress = r.yourAddress
        trustedText = si.proxy.trusted.join('\n')
      }
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(load)

  const permInfo: [Perm, string, string][] = [
    ['own_pages', 'Own pages', 'Make their own pages with links, notes and embeds, and share them'],
    ['edit', 'Edit the dashboard', 'Shared pages, groups, apps, the title and appearance'],
    ['containers', 'Docker containers', 'Start, stop and restart containers'],
    ['plugins', 'Plugins', 'Install, remove and set up plugins and their widgets'],
    ['users', 'Users', 'Add and change users and groups (never giving more than they have)'],
    ['system', 'System', 'Settings, Docker hosts, updates, backups, notifications, AI requests; sees every page'],
    ['tokens', 'API tokens', 'Connect AI assistants (needs System)'],
  ]
  const groupName = (id: string) => groups.find((g) => g.id === id)?.name ?? id
  const assignable = $derived(groups.filter((g) => g.assignable && g.id !== 'owner'))

  // ---- users ----
  let nu = $state({ name: '', group: 'user', password: '' })
  async function add() {
    busy = true
    const r = await store.run(() => api.post('/api/users', nu), `${nu.name} added`)
    if (r) nu = { name: '', group: 'user', password: '' }
    await load()
    busy = false
  }
  let editing = $state<{ id: number; name: string; group: string; password: string; clear: boolean } | null>(null)
  async function save() {
    const e = editing!
    const body: Record<string, unknown> = { name: e.name, group: e.group }
    if (e.password) body.password = e.password
    else if (e.clear) body.password = ''
    busy = true
    if (await store.run(() => api.put(`/api/users/${e.id}`, body), 'User saved')) editing = null
    await load()
    busy = false
  }
  async function remove(u: User) {
    if (!(await ask({ text: `Remove ${u.name}? They are signed out everywhere, and their own pages, widgets and API tokens are deleted.`, ok: 'Remove', danger: true }))) return
    await store.run(() => api.del(`/api/users/${u.id}`), `${u.name} removed`)
    await load()
  }
  let handing = $state<{ id: number; password: string } | null>(null)
  async function handOver() {
    const h = handing!
    const u = users?.find((x) => x.id === h.id)
    if (!u || !(await ask(`Make ${u.name} the owner? You become an admin, and only ${u.name} can hand it back.`))) return
    busy = true
    if (await store.run(() => api.post(`/api/users/${h.id}/owner`, { password: h.password }), `${u.name} is the owner now`)) {
      handing = null
      await store.load()
    }
    await load()
    busy = false
  }

  // ---- groups ----
  let eg = $state<{ id: string; name: string; perms: Perm[] } | null>(null)
  function togglePerm(p: Perm, on: boolean) {
    if (!eg) return
    eg.perms = on ? [...eg.perms, p] : eg.perms.filter((x) => x !== p)
    if (p === 'system' && !on) eg.perms = eg.perms.filter((x) => x !== 'tokens')
    if (p === 'tokens' && on && !eg.perms.includes('system')) eg.perms = [...eg.perms, 'system']
  }
  async function saveGroup() {
    const g = eg!
    busy = true
    const r = await store.run(() => (g.id ? api.put(`/api/usergroups/${g.id}`, g) : api.post('/api/usergroups', g)), 'Group saved')
    if (r) eg = null
    await load()
    busy = false
  }
  async function removeGroup(g: UserGroup) {
    if (!(await ask({ text: `Remove the group ${g.name}?`, ok: 'Remove', danger: true }))) return
    await store.run(() => api.del(`/api/usergroups/${g.id}`), 'Group removed')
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
</script>

{#if !users}
  <p class="muted">Loading…</p>
{:else}
  <p class="muted small">Everyone here logs in at this dashboard. What they can do depends on their group. Visitors who aren’t logged in see only public pages.</p>
  <ul class="list">
    {#each users as u (u.id)}
      <li>
        {#if u.avatar}<img class="avatar" src={u.avatar} alt="" />{:else}<span class="avatar blank">{(u.displayName || u.name).slice(0, 1).toUpperCase()}</span>{/if}
        <div class="grow">
          <strong>{u.displayName || u.name}</strong>
          {#if u.displayName}<span class="muted small">{u.name}</span>{/if}
          {#if u.you}<span class="muted small">(you)</span>{/if}
          <div class="muted small">{groupName(u.group)}{u.password ? '' : ' · no password (single sign-on or proxy only)'}</div>
        </div>
        {#if u.managed || u.you}
          <button class="btn small" onclick={() => (editing = editing?.id === u.id ? null : { id: u.id, name: u.name, group: u.group, password: '', clear: false })}><Icon name="edit" /> Edit</button>
        {/if}
        {#if store.isOwner && !u.you}
          <button class="btn small" title="Hand on ownership" onclick={() => (handing = handing?.id === u.id ? null : { id: u.id, password: '' })}><Icon name="lock" /> Owner</button>
        {/if}
        {#if u.managed && !u.you && u.group !== 'owner'}<button class="btn small danger" onclick={() => remove(u)}><Icon name="trash" /> Remove</button>{/if}
      </li>
      {#if editing?.id === u.id}
        <li class="edit">
          <label class="field"><span>Name</span><input type="text" bind:value={editing.name} autocapitalize="off" spellcheck="false" /></label>
          {#if u.group !== 'owner' && !u.you}
            <label class="field"
              ><span>Group</span>
              <select bind:value={editing.group}>
                {#each assignable as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
              </select>
            </label>
          {/if}
          <label class="field"><span>New password (8+ characters, empty keeps it)</span><input type="password" bind:value={editing.password} autocomplete="new-password" /></label>
          {#if u.group !== 'owner' && u.password}
            <label class="check"><input type="checkbox" role="switch" bind:checked={editing.clear} /> Remove the password (single sign-on or proxy only)</label>
          {/if}
          <div class="row">
            <button class="btn small primary" disabled={busy} onclick={save}>Save</button>
            <button class="btn small" onclick={() => (editing = null)}>Cancel</button>
          </div>
          <small class="muted">A new name or password signs them out everywhere.</small>
        </li>
      {/if}
      {#if handing?.id === u.id}
        <li class="edit">
          <p class="muted small">There is always exactly one owner. {u.name} becomes the owner and you become an admin; only they can hand it back. {u.password ? '' : 'Give them a password first: the owner always keeps one, as the way back in.'}</p>
          <label class="field"><span>Your password, to confirm</span><input type="password" bind:value={handing.password} autocomplete="current-password" /></label>
          <div class="row">
            <button class="btn small danger" disabled={busy || !handing.password || !u.password} onclick={handOver}>Make {u.name} the owner</button>
            <button class="btn small" onclick={() => (handing = null)}>Cancel</button>
          </div>
        </li>
      {/if}
    {/each}
  </ul>

  <h4>Add a user</h4>
  <div class="row wrap">
    <label class="field grow"><span>Name (or email)</span><input type="text" bind:value={nu.name} autocapitalize="off" spellcheck="false" placeholder="e.g. alex" /></label>
    <label class="field"
      ><span>Group</span>
      <select bind:value={nu.group}>
        {#each assignable as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
      </select>
    </label>
  </div>
  <label class="field"><span>Password (8+ characters; leave empty if they only use single sign-on or the proxy)</span><input type="password" bind:value={nu.password} autocomplete="new-password" /></label>
  <button class="btn" disabled={busy || !nu.name.trim()} onclick={add}><Icon name="plus" /> Add user</button>

  <h4>Groups</h4>
  <p class="muted small">Owner: everything, and only they hand on ownership. Admin: everything else. Manager: edits the dashboard, nothing system-level. User: their own pages, and the pages shared with them. Make your own groups from the same switches.</p>
  <ul class="list">
    {#each groups as g (g.id)}
      <li>
        <div class="grow">
          <strong>{g.name}</strong>
          <span class="muted small">{g.users} {g.users === 1 ? 'user' : 'users'}</span>
          <div class="muted small">{g.perms.length ? g.perms.map((p) => permInfo.find((x) => x[0] === p)?.[1] ?? p).join(' · ') : 'Sees the pages shared with them'}</div>
        </div>
        {#if !g.preset && g.assignable}
          <button class="btn small" onclick={() => (eg = eg?.id === g.id ? null : { id: g.id, name: g.name, perms: [...g.perms] })}><Icon name="edit" /> Edit</button>
          {#if g.users === 0}<button class="btn small danger" onclick={() => removeGroup(g)}><Icon name="trash" /></button>{/if}
        {/if}
      </li>
      {#if eg && eg.id === g.id}{@render groupForm()}{/if}
    {/each}
    {#if eg && !eg.id}{@render groupForm()}{/if}
  </ul>
  {#if !eg}<button class="btn" onclick={() => (eg = { id: '', name: '', perms: ['own_pages'] })}><Icon name="plus" /> New group</button>{/if}
{/if}

{#snippet groupForm()}
  {#if eg}
    <li class="edit">
      <label class="field"><span>Group name</span><input type="text" bind:value={eg.name} maxlength="40" placeholder="e.g. Family" /></label>
      {#each permInfo as [p, label, hint] (p)}
        {@const mine = store.can(p)}
        <label class="check" class:off={!mine}>
          <input type="checkbox" disabled={!mine} checked={eg.perms.includes(p)} onchange={(e) => togglePerm(p, e.currentTarget.checked)} />
          {label} <span class="muted small">{hint}</span>
        </label>
      {/each}
      <div class="row">
        <button class="btn small primary" disabled={busy || !eg.name.trim()} onclick={saveGroup}>Save group</button>
        <button class="btn small" onclick={() => (eg = null)}>Cancel</button>
      </div>
    </li>
  {/if}
{/snippet}

{#if users && si}
  <h4>Single sign-on (OpenID Connect)</h4>
  <p class="muted small">A “Sign in with …” button on the login form, for Authentik, Authelia, Keycloak, Pocket ID and other OpenID providers. People sign in as the CasaDash user with the same name. The password login keeps working, also when the provider is down.</p>
  <label class="check"><input type="checkbox" role="switch" bind:checked={si.oidc.enabled} /> Turn on single sign-on</label>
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
      <select bind:value={si.oidc.autoCreate}><option value="">Refuse</option>{#each newcomerGroups as g (g.id)}<option value={g.id}>Add to {g.name}</option>{/each}</select>
    </label>
  </div>
  <label class="check"><input type="checkbox" role="switch" bind:checked={si.oidc.admins} /> The owner and admins may sign in this way too</label>
  <p class="muted small">Off: people whose group has System use their password. Each CasaDash user is tied to the provider account that first signs in as them; changing the provider’s address unties everyone.</p>

  <h4>Login through a reverse proxy</h4>
  <p class="muted small">If an authentication proxy such as Authelia or Authentik (on its own, or behind a proxy like Nginx Proxy Manager or Traefik) signs people in before they reach CasaDash, it can pass the user name in a header. CasaDash believes that header only on connections that come straight from the addresses below.</p>
  <label class="check"><input type="checkbox" role="switch" bind:checked={si.proxy.enabled} /> Turn on proxy login</label>
  <label class="field"
    ><span>Your proxy’s addresses or networks, one per line</span>
    <textarea rows="2" bind:value={trustedText} placeholder="192.168.1.5&#10;172.18.0.0/16"></textarea>
  </label>
  {#if yourAddress}<p class="muted small">This page reached CasaDash from <code>{yourAddress}</code>. If you opened it through your proxy, that is the proxy’s address.</p>{/if}
  <div class="row wrap">
    <label class="field grow"><span>User name header</span><input type="text" bind:value={si.proxy.header} placeholder="Remote-User" /></label>
    <label class="field"
      ><span>Unknown names</span>
      <select bind:value={si.proxy.autoCreate}><option value="">Refuse</option>{#each newcomerGroups as g (g.id)}<option value={g.id}>Add to {g.name}</option>{/each}</select>
    </label>
  </div>
  <label class="field"><span>Log out address (optional, the proxy’s own logout)</span><input type="url" bind:value={si.proxy.logoutUrl} placeholder="https://auth.example.com/logout" /></label>
  <label class="check"><input type="checkbox" role="switch" bind:checked={si.proxy.admins} /> The owner and admins may sign in this way too</label>
  <p class="muted small">
    Make sure people can’t reach CasaDash around the proxy, and that the proxy <strong>overwrites or removes this header on every request</strong>, on every address that leads to CasaDash. A proxy host without forward authentication passes a visitor’s own header straight through. Authelia sends <code>Remote-User</code>; Authentik sends <code>X-authentik-username</code>.
    {#if si.proxy.admins}Your owner account is called <strong>{users.find((u) => u.group === 'owner')?.name}</strong>: whoever the proxy names that way is the owner.{:else}The owner and admins keep using their password.{/if}
  </p>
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
  .avatar {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    object-fit: cover;
    flex: none;
  }
  .avatar.blank {
    display: grid;
    place-items: center;
    background: var(--accent, #5b8def);
    color: #fff;
    font-weight: 600;
    font-size: 0.85rem;
  }
  .check.off {
    opacity: 0.5;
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
