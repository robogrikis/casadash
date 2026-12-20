<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // Settings as a full page (#settings/<section>[/<tab>]): a list of
  // sections on the left (on phones: the list, then one section), the
  // section on the right. Appearance stays in the side drawer, next to the
  // dashboard it changes (SettingsDrawer.svelte).
  import { onMount } from 'svelte'
  import { api, type BgTask, type Settings } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { when } from '../lib/util'
  import AboutTab from './AboutTab.svelte'
  import AppIcon from './AppIcon.svelte'
  import HistoryTab from './HistoryTab.svelte'
  import Icon from './Icon.svelte'
  import MediaTab from './MediaTab.svelte'
  import NotifyLog from './NotifyLog.svelte'
  import NotifyTab from './NotifyTab.svelte'
  import PluginsTab from './PluginsTab.svelte'
  import TokensTab from './TokensTab.svelte'
  import UsersTab from './UsersTab.svelte'

  let { route }: { route: string } = $props()

  type Section = { id: string; label: string; icon: string; group: string; words: string; open: () => boolean }
  const canDefault = store.can('edit') || store.isAdmin
  const sections: Section[] = [
    { id: 'account', label: 'Account', icon: 'user', group: 'You', words: 'profile name picture avatar password log out sign out session', open: () => true },
    { id: 'appearance', label: 'Appearance', icon: 'brush', group: 'Dashboard', words: 'wallpaper theme accent colour clock weather search tile size blur dim logo title greeting', open: () => canDefault || store.can('own_pages') },
    { id: 'apps', label: 'Apps', icon: 'list', group: 'Dashboard', words: 'tiles links bookmarks health check status every app', open: () => store.canEdit },
    { id: 'widgets', label: 'Widgets', icon: 'grid', group: 'Dashboard', words: 'add widget picker host stats docker notes links embed releases preview', open: () => store.canEdit || store.can('plugins') },
    { id: 'media', label: 'Media', icon: 'image', group: 'Dashboard', words: 'uploads files wallpapers logos icons pictures videos', open: () => store.can('edit') || store.isAdmin },
    { id: 'plugins', label: 'Plugins and connections', icon: 'plug', group: 'Services', words: 'plugins install catalog repositories connections status error secret api key update', open: () => store.can('plugins') },
    { id: 'docker', label: 'Docker', icon: 'box', group: 'Services', words: 'docker agent containers hosts token', open: () => store.isAdmin },
    { id: 'users', label: 'Users and groups', icon: 'users', group: 'People', words: 'users groups permissions sign-in single sign-on oidc proxy owner invite', open: () => store.can('users') },
    { id: 'tokens', label: 'API tokens', icon: 'key', group: 'People', words: 'mcp ai assistant claude token', open: () => store.can('tokens') },
    { id: 'history', label: 'History', icon: 'history', group: 'System', words: 'changes undo restore points', open: () => store.canEdit || store.isAdmin },
    { id: 'notify', label: 'Notifications', icon: 'bell', group: 'System', words: 'bell push discord webhook quiet hours alerts', open: () => store.isAdmin },
    { id: 'backup', label: 'Import and backup', icon: 'archive', group: 'System', words: 'backup restore import homepage diagnostics export', open: () => store.isAdmin },
    { id: 'tasks', label: 'Background tasks', icon: 'clock', group: 'System', words: 'background tasks schedule health checks refresh run now jobs', open: () => store.isAdmin },
    { id: 'logs', label: 'Logs', icon: 'terminal', group: 'System', words: 'logs errors log lines', open: () => store.isAdmin },
    { id: 'about', label: 'About', icon: 'info', group: 'System', words: 'version update release licence', open: () => store.isAdmin },
  ]
  const visible = sections.filter((x) => x.open())
  // old tab names (links from the bell, bookmarks) still work
  const aliases: Record<string, string> = { import: 'backup', look: 'appearance' }

  let parts = $derived(route.split('/').slice(1))
  let asked = $derived(aliases[parts[0] ?? ''] ?? parts[0] ?? '')
  let current = $derived(visible.find((x) => x.id === asked && x.id !== 'appearance') ?? null)
  // desktop shows the first section when none is named; phones show the list
  let shown = $derived(current ?? visible.find((x) => x.id !== 'appearance') ?? visible[0])
  let tab = $derived(parts[1] ?? '')

  let q = $state('')
  let found = $derived.by(() => {
    const t = q.trim().toLowerCase()
    return t ? visible.filter((x) => `${x.label} ${x.words}`.toLowerCase().includes(t)) : visible
  })
  let groups = $derived([...new Set(found.map((x) => x.group))])

  function go(id: string) {
    if (id === 'appearance') return openAppearance()
    location.hash = `settings/${id}`
    document.querySelector('.settings-main')?.scrollTo({ top: 0 })
  }
  async function openAppearance() {
    if (dirty && !(await ask('Leave without saving your changes here?'))) return
    store.openSettings('look')
  }
  async function leave() {
    if (dirty && !(await ask('Leave Settings without saving your changes?'))) return
    store.load() // drop anything previewed and not saved
    location.hash = store.backHash
    if (!store.backHash) history.replaceState(null, '', location.pathname + location.search)
  }

  // ---- the settings document: Widgets, Docker, Media, History and
  // Notifications change it, kept with Save ----
  let s = $state<Settings | null>(null)
  let savedJSON = $state('')
  let saving = $state(false)
  let dirty = $derived(!!s && canDefault && JSON.stringify(s) !== savedJSON)
  async function loadSettings() {
    try {
      s = canDefault ? await api.get<Settings>('/api/settings') : ($state.snapshot(store.state!.settings) as Settings)
      savedJSON = JSON.stringify(s)
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(() => {
    store.settingsOpen = false // the Appearance drawer, if it was left open
    loadSettings()
  })
  async function save() {
    if (!s) return
    saving = true
    const r = await store.run(() => api.put<Settings>('/api/settings', s), 'Settings saved')
    if (r) {
      s = r
      savedJSON = JSON.stringify(r)
    }
    saving = false
  }
  function discard() {
    if (savedJSON) s = JSON.parse(savedJSON)
  }

  // ---- account ----
  const groupLabel = (g: string) => ({ owner: 'Owner', admin: 'Admin', manager: 'Manager', user: 'User' })[g] ?? 'custom group'
  let profile = $state({ displayName: store.state?.user?.displayName ?? '', avatar: store.state?.user?.avatar ?? '' })
  let avatarInput = $state<HTMLInputElement>()!
  async function uploadAvatar(e: Event) {
    const input = e.target as HTMLInputElement
    const f = input.files?.[0]
    input.value = ''
    if (!f) return
    if (!f.type.startsWith('image/') || f.size > 2 << 20) return store.toast('Choose an image of at most 2 MB', 'err')
    const fd = new FormData()
    fd.append('file', f)
    const r = await fetch('/api/upload', { method: 'POST', body: fd, headers: { 'X-CasaDash': '1' } })
    const data = (await r.json().catch(() => ({}))) as { url?: string; error?: string }
    if (r.status === 201 && data.url) profile.avatar = data.url
    else store.toast(data.error || `Upload failed (${r.status})`, 'err')
  }
  async function saveProfile() {
    if (await store.run(() => api.put('/api/profile', profile), 'Profile saved')) await store.load()
  }
  let pwCur = $state('')
  let pwNew = $state('')
  async function changePw() {
    if (await store.run(() => api.post('/api/auth/password', { current: pwCur, new: pwNew }), 'Password changed')) pwCur = pwNew = ''
  }
  async function logout() {
    await api.post('/api/auth/logout')
    // signed in by the proxy: only the proxy can sign you out
    const u = store.state?.user
    if (u?.via === 'proxy') {
      if (u.logoutUrl) return void (location.href = u.logoutUrl)
      store.toast('Your reverse proxy signed you in; log out there.', 'err')
    }
    store.editing = false
    savedJSON = JSON.stringify(s) // nothing to keep
    leave()
    await store.load()
  }

  // ---- apps: every app on every page this user may change ----
  let appQ = $state('')
  const pageName = (id: number) => store.state?.pages.find((p) => p.id === id)?.name ?? ''
  let apps = $derived.by(() => {
    const st = store.state
    if (!st) return []
    const t = appQ.trim().toLowerCase()
    return st.groups
      .filter((g) => store.editsPage(st.pages.find((p) => p.id === g.pageId)))
      .flatMap((g) => g.tiles.filter((x) => !x.widget).map((x) => ({ t: x, g, where: `${pageName(g.pageId)} · ${g.name}` })))
      .filter((a) => !t || `${a.t.name} ${a.t.url} ${a.t.description} ${a.where}`.toLowerCase().includes(t))
  })
  function statusOf(id: number) {
    const h = store.health[String(id)]
    if (!h) return ''
    return h.up ? 'up' : 'down'
  }

  // ---- docker ----
  let shownToken = $state<Record<number, string>>({})
  let testMsg = $state<Record<number, string>>({})
  function newToken(): string {
    const b = new Uint8Array(24)
    crypto.getRandomValues(b)
    return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
  }
  async function generate(i: number) {
    if (!s) return
    if (s.docker[i].hasToken && !(await ask('Replace the saved token? The agent on that host must then be restarted with the new one.'))) return
    const t = newToken()
    s.docker[i].token = t
    shownToken[i] = t
  }
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      store.toast('Copied')
    } catch {
      store.toast('Copy failed: select the text and copy it by hand', 'err')
    }
  }
  function agentCompose(token: string): string {
    return `services:
  casadash-agent:
    image: ghcr.io/robogrikis/casadash:latest
    command: ["agent"]
    restart: unless-stopped
    user: "0:0" # needs read/write access to the Docker socket
    ports:
      - "9380:9380"
    environment:
      CASADASH_AGENT_TOKEN: "${token || '<paste the token here>'}"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock`
  }
  async function testDocker(i: number) {
    if (!s) return
    testMsg[i] = 'Testing…'
    try {
      const r = await api.post<{ containers: number }>('/api/test/docker', s.docker[i])
      testMsg[i] = `✓ ${r.containers} container(s)`
    } catch (e) {
      testMsg[i] = '✗ ' + (e as Error).message
    }
  }

  // ---- import and backup ----
  let services = $state('')
  let bookmarks = $state('')
  async function readInto(e: Event, which: 'services' | 'bookmarks') {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    const t = await f.text()
    if (which === 'services') services = t
    else bookmarks = t
  }
  async function importHomepage() {
    const r = await store.run(() => api.post<{ groups: number; tiles: number }>('/api/import/homepage', { services, bookmarks, pageId: store.pageId }))
    if (r) {
      store.toast(`Imported ${r.tiles} apps in ${r.groups} groups`)
      services = bookmarks = ''
      store.loadHealth()
    }
  }
  async function restore(e: Event) {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    if (!(await ask('Replace ALL groups, apps and settings with this backup?'))) return
    let data
    try {
      data = JSON.parse(await f.text())
    } catch {
      return store.toast('Not a JSON file', 'err')
    }
    if (await store.run(() => api.post('/api/import/backup', data), 'Backup restored')) await loadSettings()
  }

  // ---- background tasks ----
  let tasks = $state<BgTask[] | null>(null)
  let running = $state('')
  async function loadTasks() {
    try {
      tasks = (await api.get<{ tasks: BgTask[] }>('/api/tasks')).tasks
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  async function runTask(t: BgTask) {
    running = t.id
    try {
      tasks = (await api.post<{ tasks: BgTask[] }>(`/api/tasks/${encodeURIComponent(t.id)}/run`)).tasks
      store.toast(`${t.name}: done`)
      if (t.kind === 'widget') store.widgetRev++
      if (t.id === 'health') setTimeout(() => (store.loadHealth(), loadTasks()), 3000)
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    running = ''
  }
  const zero = (t?: string) => !t || t.startsWith('0001')
  function soon(t?: string) {
    if (zero(t)) return ''
    const m = Math.round((new Date(t!).getTime() - Date.now()) / 60000)
    if (m <= 0) return 'due now'
    if (m < 60) return `in ${m} min`
    const h = Math.round(m / 60)
    return h < 48 ? `in ${h} h` : `in ${Math.round(h / 24)} days`
  }

  // ---- logs ----
  let lines = $state<string[] | null>(null)
  let logQ = $state('')
  let logEl = $state<HTMLPreElement>()
  async function loadLogs() {
    try {
      lines = (await api.get<{ lines: string[] }>('/api/logs')).lines
      setTimeout(() => logEl?.scrollTo({ top: logEl.scrollHeight }), 0)
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  let shownLines = $derived((lines ?? []).filter((l) => !logQ.trim() || l.toLowerCase().includes(logQ.trim().toLowerCase())))

  // load what the open section needs, and keep tasks fresh while shown
  $effect(() => {
    const id = current?.id ?? shown?.id
    if (id === 'tasks') {
      loadTasks()
      const t = setInterval(loadTasks, 15000)
      return () => clearInterval(t)
    }
    if (id === 'logs') loadLogs()
  })

  // arrow keys, Home and End in a tab list (the plugin and notification tabs)
  function tabKeys(e: KeyboardEvent, keys: string[], cur: string, section = 'plugins') {
    const i = keys.indexOf(cur)
    const n = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: keys.length - 1 }[e.key]
    if (n === undefined) return
    e.preventDefault()
    const k = keys[(n + keys.length) % keys.length]
    location.hash = `settings/${section}/${k}`
    document.getElementById(`${section === 'plugins' ? 'ptab' : 'ntab'}-${k}`)?.focus()
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && !store.tileEditor && !store.dockerOpen && !document.querySelector('dialog[open]')) leave()
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="settings" class:detail={!!current}>
  <aside class="nav glass">
    <div class="navtop">
      <button class="btn small" onclick={leave} title="Back to the dashboard (Esc)"><Icon name="left" /> Dashboard</button>
    </div>
    <h1>Settings</h1>
    <input type="search" bind:value={q} placeholder="Search settings…" aria-label="Search settings" />
    <nav aria-label="Settings sections">
      {#each groups as g (g)}
        <div class="gname">{g}</div>
        {#each found.filter((x) => x.group === g) as x (x.id)}
          <button class="item" class:active={shown?.id === x.id && x.id !== 'appearance'} class:chosen={current?.id === x.id} aria-current={shown?.id === x.id ? 'page' : undefined} onclick={() => go(x.id)}>
            <Icon name={x.icon} />
            <span>{x.label}</span>
            {#if x.id === 'appearance'}<span class="muted small side">side panel</span>{/if}
          </button>
        {/each}
      {:else}
        <p class="muted small">Nothing matches “{q}”.</p>
      {/each}
    </nav>
  </aside>

  <main class="settings-main glass" class:dirty>
    <div class="phonebar">
      <button class="btn small" onclick={() => (location.hash = 'settings')}><Icon name="left" /> Settings</button>
    </div>
    {#if shown}
      <h2>{shown.label}</h2>
    {/if}
    {#if !s}
      <p class="muted">Loading…</p>
    {:else if shown?.id === 'account'}
      {@const u = store.state?.user}
      {#if u}
        <p class="muted small">
          Signed in as <strong>{u.name}</strong> ({groupLabel(u.group)}){u.via === 'proxy' ? ' through your reverse proxy' : ''}.
          {#if !store.canEdit}You see the pages shared with you; an admin can let you do more.{/if}
        </p>
        <h4>Profile</h4>
        <div class="row profile">
          {#if profile.avatar}<img class="avatar" src={profile.avatar} alt="" />{:else}<span class="avatar blank"><Icon name="user" /></span>{/if}
          <label class="field grow"><span>Display name (optional)</span><input type="text" bind:value={profile.displayName} maxlength="40" placeholder={u.name} /></label>
        </div>
        <div class="row">
          {#if store.canEdit || store.isAdmin}
            <button class="btn small" onclick={() => avatarInput.click()}><Icon name="upload" /> Picture</button>
            <input type="file" accept="image/*" hidden bind:this={avatarInput} onchange={uploadAvatar} />
          {/if}
          {#if profile.avatar}<button class="btn small" onclick={() => (profile.avatar = '')}>Remove picture</button>{/if}
          <button class="btn small primary" onclick={saveProfile}><Icon name="check" /> Save profile</button>
        </div>
      {/if}
      {#if !u || u.password}
        <h4>Change password</h4>
        <div class="narrow">
          <label class="field"><span>Current password</span><input type="password" bind:value={pwCur} autocomplete="current-password" /></label>
          <label class="field"><span>New password (8+ characters)</span><input type="password" bind:value={pwNew} autocomplete="new-password" /></label>
          <button class="btn" disabled={!pwCur || pwNew.length < 8} onclick={changePw}>Change password</button>
        </div>
      {:else}
        <p class="muted small">Your account signs in through single sign-on or the proxy. The owner can give it a password.</p>
      {/if}
      {#if store.can('users')}
        <p class="muted small">How people sign in (single sign-on, reverse proxy) is under <button class="link" onclick={() => go('users')}>Users and groups</button>.</p>
      {/if}
      <h4>Session</h4>
      <button class="btn danger" onclick={logout}>Log out</button>
    {:else if shown?.id === 'apps'}
      <p class="muted small">Every app on the pages you can change. Edit one here, or rearrange them on the dashboard in edit mode.</p>
      <div class="row nowrap">
        <input type="search" class="grow" bind:value={appQ} placeholder="Find an app, address or group…" aria-label="Find an app" />
        <button class="btn primary" onclick={() => (store.tileEditor = { tile: {} })}><Icon name="plus" /> Add app</button>
      </div>
      <p class="muted small">{apps.length} app{apps.length === 1 ? '' : 's'}</p>
      <ul class="apps">
        {#each apps as a (a.t.id)}
          {@const st = statusOf(a.t.id)}
          <li>
            <span class="ai"><AppIcon icon={a.t.icon} name={a.t.name} size={26} /></span>
            <span class="at">
              <strong>{a.t.name}</strong>
              {#if a.t.private}<span class="muted" title="Private: hidden from visitors"><Icon name="lock" /></span>{/if}
              <span class="muted small ellipsis">{a.where}{a.t.url ? ` · ${a.t.url}` : ''}</span>
            </span>
            {#if st}<span class="dot {st}" title={st === 'up' ? 'Online' : 'Not answering'}></span>{/if}
            <button class="icon-btn" title="Edit" aria-label="Edit {a.t.name}" onclick={() => (store.tileEditor = { tile: a.t, groupId: a.g.id })}><Icon name="edit" /></button>
          </li>
        {:else}
          <li class="muted small">{appQ ? `No app matches “${appQ}”.` : 'No apps yet.'}</li>
        {/each}
      </ul>
    {:else if shown?.id === 'widgets'}
      {#key 'widgets'}<PluginsTab bind:s={s!} goto={go} view="widgets" />{/key}
    {:else if shown?.id === 'plugins'}
      {@const tabs = [['installed', 'Installed'], ['connections', 'Connections'], ['catalog', 'Get plugins'], ['repos', 'Repositories']]}
      {@const t = tabs.some(([k]) => k === tab) ? tab : 'installed'}
      <!-- tabs: only the chosen one is a Tab stop, arrow keys move between them -->
      <div class="tabs" role="tablist" aria-label="Plugins" tabindex="-1" onkeydown={(e) => tabKeys(e, tabs.map(([k]) => k), t)}>
        {#each tabs as [k, l] (k)}
          <button
            role="tab"
            id="ptab-{k}"
            aria-selected={t === k}
            aria-controls="ptab-panel"
            tabindex={t === k ? 0 : -1}
            class:active={t === k}
            onclick={() => (location.hash = `settings/plugins/${k}`)}>{l}</button
          >
        {/each}
      </div>
      <div id="ptab-panel" role="tabpanel" aria-labelledby="ptab-{t}">
        {#key t}<PluginsTab bind:s={s!} goto={go} view={t as 'installed'} />{/key}
      </div>
    {:else if shown?.id === 'media'}
      <MediaTab bind:s={s!} />
    {:else if shown?.id === 'docker'}
      <label class="check"><input type="checkbox" role="switch" bind:checked={s.widgets.docker} /> Show Docker button in the top bar</label>
      <p class="muted small">One entry per Docker host. Each runs the small <strong>CasaDash agent</strong>, which can only list, start, stop and restart containers.</p>
      {#each s.docker as ep, i (i)}
        <div class="ep">
          <div class="two">
            <label class="field"><span>Name</span><input type="text" bind:value={ep.name} placeholder="Docker host 1" /></label>
            <label class="field"><span>Agent URL</span><input type="text" bind:value={ep.url} placeholder="http://192.168.1.x:9380" /></label>
            <label class="field"><span>Host address for port links</span><input type="text" bind:value={ep.hostAddr} placeholder="192.168.1.x" /></label>
            <label class="field"><span>Manager URL (optional)</span><input type="text" bind:value={ep.manageUrl} placeholder={'https://manager.lan/compose/{stack}'} /><small>Dockge, Portainer… <code>{'{stack}'}</code> becomes the stack name.</small></label>
          </div>
          <label class="field">
            <span>Agent token</span>
            <div class="row nowrap">
              <input type="password" bind:value={ep.token} placeholder={ep.hasToken ? 'Saved (leave as is to keep)' : "Generate one, or paste the agent's token"} autocomplete="off" />
              <button class="btn small" onclick={() => generate(i)}>Generate</button>
            </div>
            <small>Not needed for a local <code>unix:///var/run/docker.sock</code>.</small>
          </label>
          <details class="guide" open={!ep.hasToken && !!shownToken[i]}>
            <summary>How to set up the agent on this host</summary>
            <ol class="small">
              <li>Click <strong>Generate</strong> above (shown only until you save), then <strong>Save</strong>.</li>
              <li>
                On that host, create a compose stack <code>casadash-agent</code> (in Dockge, Portainer, or a folder with <code>docker compose up -d</code>) with:
                <pre>{agentCompose(shownToken[i] ?? '')}</pre>
                <button class="btn small" onclick={() => copy(agentCompose(shownToken[i] ?? ''))}><Icon name="copy" /> Copy</button>
              </li>
              <li>Set <strong>Agent URL</strong> to <code>http://&lt;that host's IP&gt;:9380</code> and click <strong>Test</strong>.</li>
            </ol>
            <p class="muted small">
              Prefer no Docker image? Run <code>bash install.sh --agent</code> on the host instead: it installs the agent as a systemd service and prints a token to
              paste here. The agent controls containers, so only let the CasaDash machine reach port 9380 (firewall), keep the token secret, and use one token per host.
            </p>
          </details>
          <div class="row">
            <button class="btn small" onclick={() => testDocker(i)}>Test</button>
            <span class="small">{testMsg[i] ?? ''}</span>
            <span class="spacer"></span>
            <button class="btn small danger" onclick={() => s!.docker.splice(i, 1)}><Icon name="trash" /> Remove</button>
          </div>
        </div>
      {/each}
      <button class="btn" onclick={() => s!.docker.push({ id: '', name: `Docker ${s!.docker.length + 1}`, url: 'http://', token: '', hostAddr: '', manageUrl: '' })}><Icon name="plus" /> Add Docker host</button>
    {:else if shown?.id === 'users'}
      <UsersTab />
    {:else if shown?.id === 'tokens'}
      <TokensTab />
    {:else if shown?.id === 'history'}
      <!-- an undo may change the settings: reload, so Save doesn't put the old ones back -->
      <HistoryTab
        onchanged={async () => {
          const days = s?.history.days
          await loadSettings()
          if (s && days) s.history.days = days
        }}
      />
      {#if store.isAdmin}
        <label class="field narrow">
          <span>Keep the history for</span>
          <select bind:value={s.history.days}>
            <option value={7}>7 days</option>
            <option value={30}>30 days</option>
            <option value={90}>90 days</option>
            <option value={365}>a year</option>
          </select>
        </label>
        <p class="muted small">At most the last 500 changes. Restore points are kept 30 days. Click <strong>Save</strong> after changing this.</p>
      {/if}
    {:else if shown?.id === 'notify'}
      {@const tabs = [['settings', 'Settings'], ['log', 'Log']]}
      {@const t = tab === 'log' ? 'log' : 'settings'}
      <div class="tabs" role="tablist" aria-label="Notifications" tabindex="-1" onkeydown={(e) => tabKeys(e, tabs.map(([k]) => k), t, 'notify')}>
        {#each tabs as [k, l] (k)}
          <button
            role="tab"
            id="ntab-{k}"
            aria-selected={t === k}
            aria-controls="ntab-panel"
            tabindex={t === k ? 0 : -1}
            class:active={t === k}
            onclick={() => (location.hash = `settings/notify/${k}`)}>{l}</button
          >
        {/each}
      </div>
      <div id="ntab-panel" role="tabpanel" aria-labelledby="ntab-{t}">
        {#if t === 'log'}<NotifyLog />{:else}<NotifyTab bind:n={s.notify} timeFormat={s.appearance.timeFormat} />{/if}
      </div>
    {:else if shown?.id === 'backup'}
      <h4>Import from homepage (gethomepage.dev)</h4>
      <p class="muted small">Added to the page you had open{store.state?.pages && store.state.pages.length > 1 ? ` (${pageName(store.pageId) || 'Home'})` : ''}. Groups with the same name merge.</p>
      <div class="two">
        <label class="btn filebtn"><Icon name="upload" /> services.yaml {services ? '✓' : ''}<input type="file" accept=".yaml,.yml" hidden onchange={(e) => readInto(e, 'services')} /></label>
        <label class="btn filebtn"><Icon name="upload" /> bookmarks.yaml {bookmarks ? '✓' : ''}<input type="file" accept=".yaml,.yml" hidden onchange={(e) => readInto(e, 'bookmarks')} /></label>
      </div>
      <textarea rows="6" class="mono" bind:value={services} placeholder="…or paste services.yaml here" aria-label="services.yaml"></textarea>
      <div class="row" style="margin-top:10px"><button class="btn primary" disabled={!services && !bookmarks} onclick={importHomepage}>Import</button></div>

      <h4>Backup</h4>
      <div class="row">
        <a class="btn" href="/api/export" download><Icon name="download" /> Download backup</a>
        <label class="btn"><Icon name="upload" /> Restore…<input type="file" accept=".json" hidden onchange={restore} /></label>
      </div>
      <p class="muted small">Without tokens, passwords or other secrets.</p>

      <h4>Diagnostics</h4>
      <div class="row"><a class="btn" href="/api/diagnostics" download><Icon name="download" /> Download diagnostics</a></div>
      <p class="muted small">For bug reports. App names, addresses and keys are replaced by placeholders; check it before you share it.</p>
    {:else if shown?.id === 'tasks'}
      <p class="muted small">What CasaDash does by itself, when it last ran and when it runs next. <strong>Run now</strong> does it at once; checks that are switched off stay off.</p>
      {#if !tasks}
        <p class="muted">Loading…</p>
      {:else}
        {#each [['system', 'CasaDash'], ['widget', 'Plugin widgets']] as [kind, label] (kind)}
          {@const list = tasks.filter((t) => t.kind === kind)}
          {#if list.length}
            <h4>{label}</h4>
            {#if kind === 'widget'}<p class="muted small">Plugin widgets fetch new data while someone looks at them, at most as often as the plugin says.</p>{/if}
            <ul class="tasks">
              {#each list as t (t.id)}
                <li class:off={!t.on}>
                  <div class="tt">
                    <strong>{t.name}</strong>
                    {#if !t.on}<span class="badge">Off</span>{:else if t.lastError}<span class="badge bad">Error</span>{/if}
                    <div class="muted small">
                      {t.every}{#if !zero(t.lastRun)} · last {when(t.lastRun!)}{/if}{#if soon(t.nextRun)} · next {soon(t.nextRun)}{/if}
                    </div>
                    {#if t.detail}<div class="muted small">{t.detail}</div>{/if}
                    {#if t.lastError}<div class="err-text small">{t.lastError}</div>{/if}
                  </div>
                  <button class="btn small" disabled={!t.canRun || running !== ''} title={t.canRun ? '' : 'Turn it on first'} onclick={() => runTask(t)}>
                    <Icon name="play" />{running === t.id ? 'Running…' : 'Run now'}
                  </button>
                </li>
              {/each}
            </ul>
          {/if}
        {/each}
      {/if}
    {:else if shown?.id === 'logs'}
      <p class="muted small">The last lines CasaDash wrote to its log since it started. Passwords and keys are hidden.</p>
      <div class="row nowrap">
        <input type="search" class="grow" bind:value={logQ} placeholder="Filter lines…" aria-label="Filter log lines" />
        <button class="btn" onclick={loadLogs}><Icon name="refresh" /> Refresh</button>
      </div>
      {#if !lines}
        <p class="muted">Loading…</p>
      {:else if !shownLines.length}
        <p class="muted small">{lines.length ? 'No line matches.' : 'Nothing logged yet.'}</p>
      {:else}
        <pre class="log" bind:this={logEl}>{shownLines.join('\n')}</pre>
        <p class="muted small">{shownLines.length} of {lines.length} lines. For a bug report, use <button class="link" onclick={() => go('backup')}>Download diagnostics</button>: it hides addresses too.</p>
      {/if}
    {:else if shown?.id === 'about'}
      <AboutTab />
    {/if}

    {#if dirty}
      <div class="savebar glass" role="status">
        <span class="small">You have unsaved changes.</span>
        <span class="spacer"></span>
        <button class="btn small" onclick={discard}>Discard</button>
        <button class="btn small primary" disabled={saving} onclick={save}><Icon name="check" /> Save</button>
      </div>
    {/if}
  </main>
</div>

<style>
  .settings {
    display: grid;
    grid-template-columns: 260px minmax(0, 1fr);
    gap: 16px;
    max-width: 1280px;
    margin: 0 auto;
    padding: calc(18px + env(safe-area-inset-top)) max(20px, env(safe-area-inset-right)) calc(20px + env(safe-area-inset-bottom)) max(20px, env(safe-area-inset-left));
    height: 100dvh;
    box-sizing: border-box;
  }
  .nav,
  .settings-main {
    border-radius: 18px;
    min-height: 0;
    overflow-y: auto;
  }
  .nav {
    padding: 14px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .navtop {
    padding: 0 4px;
  }
  .nav h1 {
    font-size: 20px;
    margin: 8px 6px 4px;
  }
  .nav input {
    margin: 0 4px 6px;
    width: auto;
  }
  .gname {
    margin: 10px 10px 2px;
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    opacity: 0.6;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 8px 10px;
    border: none;
    border-radius: 10px;
    background: none;
    color: inherit;
    font: inherit;
    font-size: 14px;
    text-align: left;
    cursor: pointer;
  }
  .item :global(svg) {
    width: 17px;
    height: 17px;
    flex: none;
    opacity: 0.85;
  }
  .item:hover {
    background: var(--input);
  }
  .item.active {
    background: var(--accent);
    color: #fff;
  }
  .side {
    margin-left: auto;
    font-size: 11px;
  }
  .settings-main {
    padding: 20px 26px 26px;
    position: relative;
  }
  .settings-main h2 {
    margin: 0 0 14px;
    font-size: 20px;
  }
  .phonebar {
    display: none;
  }
  h4 {
    margin: 22px 0 10px;
    font-size: 14px;
  }
  .small {
    font-size: 12.5px;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .nowrap {
    flex-wrap: nowrap;
  }
  .narrow {
    max-width: 420px;
  }
  .two {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0 12px;
  }
  .mono {
    font-family: ui-monospace, monospace;
    font-size: 12px;
    width: 100%;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    color: var(--accent);
    cursor: pointer;
    font: inherit;
  }
  .profile {
    align-items: flex-end;
  }
  .avatar {
    width: 40px;
    height: 40px;
    border-radius: 50%;
    object-fit: cover;
    flex: none;
    margin-bottom: 8px;
  }
  .avatar.blank {
    display: grid;
    place-items: center;
    background: var(--input);
  }
  .tabs {
    display: flex;
    gap: 4px;
    margin-bottom: 18px;
    padding: 4px;
    border-radius: 12px;
    background: var(--input);
    overflow-x: auto;
    scrollbar-width: none;
  }
  .tabs button {
    flex: 1 0 auto;
    border: none;
    background: none;
    color: inherit;
    padding: 7px 12px;
    border-radius: 9px;
    cursor: pointer;
    font-size: 13px;
    white-space: nowrap;
  }
  .tabs button.active {
    background: var(--accent);
    color: #fff;
  }
  .apps,
  .tasks {
    list-style: none;
    padding: 0;
    margin: 6px 0 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .apps li,
  .tasks li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 10px;
    background: var(--input);
    min-width: 0;
  }
  .ai {
    flex: none;
    display: inline-flex;
    width: 26px;
    height: 26px;
  }
  .at,
  .tt {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 6px;
  }
  .tt {
    display: block;
  }
  .at :global(svg) {
    width: 12px;
    height: 12px;
  }
  .ellipsis {
    flex-basis: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dot {
    flex: none;
    width: 9px;
    height: 9px;
    border-radius: 50%;
  }
  .dot.up {
    background: var(--ok, #3ecf8e);
  }
  .dot.down {
    background: var(--crit, #e5484d);
  }
  .tasks li.off {
    opacity: 0.7;
  }
  .tasks .btn {
    flex: none;
  }
  .tasks .btn :global(svg) {
    width: 13px;
    height: 13px;
  }
  .badge {
    display: inline-block;
    margin-left: 4px;
    padding: 0 7px;
    border-radius: 999px;
    font-size: 11px;
    line-height: 18px;
    border: 1px solid var(--glass-border);
  }
  .badge.bad {
    color: #e5484d;
    border-color: currentColor;
  }
  .log {
    margin: 10px 0;
    padding: 12px;
    border-radius: 10px;
    background: var(--input);
    font-size: 11.5px;
    line-height: 1.5;
    max-height: 60vh;
    overflow: auto;
    white-space: pre-wrap;
    word-break: break-word;
  }
  .ep {
    padding: 12px;
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    margin-bottom: 10px;
  }
  .filebtn {
    justify-content: center;
    margin-bottom: 10px;
  }
  .guide {
    margin: 4px 0 10px;
  }
  .guide summary {
    cursor: pointer;
    font-size: 13px;
    color: var(--accent);
  }
  .guide ol {
    padding-left: 18px;
  }
  .guide pre {
    margin: 6px 0;
    padding: 10px;
    border-radius: 8px;
    background: var(--input);
    font-size: 11.5px;
    overflow-x: auto;
  }
  .btn :global(svg) {
    width: 15px;
    height: 15px;
  }
  .savebar {
    position: sticky;
    bottom: 0;
    margin: 20px -12px -12px;
    padding: 10px 14px;
    border-radius: 14px;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  /* phones: the list of sections, then one section with a way back */
  @media (max-width: 760px) {
    .settings {
      grid-template-columns: minmax(0, 1fr);
      height: auto;
      min-height: 100dvh;
      padding-left: max(10px, env(safe-area-inset-left));
      padding-right: max(10px, env(safe-area-inset-right));
    }
    .nav,
    .settings-main {
      overflow: visible;
    }
    .settings.detail .nav,
    .settings:not(.detail) .settings-main {
      display: none;
    }
    .settings-main {
      padding: 14px 14px 18px;
    }
    .settings-main.dirty {
      padding-bottom: 80px; /* room for the save bar */
    }
    .phonebar {
      display: block;
      margin-bottom: 10px;
    }
    .item {
      padding: 12px 10px;
    }
    /* the list on its own: nothing is open yet */
    .item.active:not(.chosen) {
      background: none;
      color: inherit;
    }
    .two {
      grid-template-columns: minmax(0, 1fr);
    }
    .savebar {
      position: fixed;
      left: 10px;
      right: 10px;
      bottom: calc(10px + env(safe-area-inset-bottom));
      margin: 0;
      z-index: 5;
    }
  }
</style>
