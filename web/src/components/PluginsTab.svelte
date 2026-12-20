<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  import LinksEditor from './LinksEditor.svelte'
  import ConnectionsPanel from './ConnectionsPanel.svelte'
  import ProjectsEditor from './ProjectsEditor.svelte'
  import { onMount } from 'svelte'
  import { api, type CatalogEntry, type ConnList, type PluginKind, type PluginList, type PluginAction, type PluginField, type PluginManifest, type PluginView, type PluginWidget, type ReleaseProject, type ReleasesData, type RepoCatalog, type Settings, type WidgetResult } from '../lib/api'
  import { markdown } from '../lib/markdown'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'
  import WidgetView from './PluginWidget.svelte'
  import { when } from '../lib/util'

  // view: which part of Settings shows (widgets and the picker, or a tab of Plugins)
  type View = 'widgets' | 'installed' | 'connections' | 'catalog' | 'repos'
  let { s = $bindable(), goto, view = 'widgets' }: { s: Settings; goto: (section: string) => void; view?: View } = $props()

  const MASK = '••••••••'
  let data = $state<PluginList | null>(null)
  let readme = $state<string | null>(null) // plugin id whose README is open
  let installUrl = $state('')
  let busy = $state(false)

  // inline widget editor
  // connection: '' own settings, 'new' make one from the settings, or a connection id
  let edit = $state<{ id: string; plugin: PluginManifest; title: string; visible: boolean; values: Record<string, unknown>; dismissed?: number; connection: string } | null>(null)
  let conns = $state<ConnList | null>(null)
  let preview = $state<WidgetResult | null>(null)
  let previewErr = $state('')

  async function load() {
    try {
      data = await api.get<PluginList>('/api/plugins')
      if (store.can('plugins')) conns = await api.get<ConnList>('/api/connections')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  // plugin repositories: the official one first, then the admin's own
  let repos = $state<RepoCatalog[] | null>(null)
  let catalogErr = $state('')
  let newRepo = $state('')
  async function loadCatalog() {
    try {
      repos = (await api.get<{ repos: RepoCatalog[] }>('/api/plugins/catalog')).repos
      catalogErr = ''
    } catch (e) {
      catalogErr = (e as Error).message
    }
  }
  onMount(() => {
    load()
    if (store.can('plugins')) loadCatalog()
  })
  const REVIEW = 'https://github.com/robogrikis/casadash/blob/main/docs/plugin-review.md'
  const OFFICIAL = 'https://raw.githubusercontent.com/robogrikis/casadash-plugins/dist/'
  const officialRoot = $derived(repos?.[0]?.url.replace(/[^/]*$/, '') ?? OFFICIAL)
  const isVerified = (url: string) => url.startsWith(officialRoot)

  // ---- the widget picker ----
  let picking = $state(false)
  let pickQ = $state('')
  let kindFilter = $state<PluginKind | ''>('')
  const pickable = $derived.by(() => {
    const all = [
      ...(data?.builtin ?? []).filter((m) => m.id !== 'releases' || store.can('edit') || store.can('plugins')),
      ...(data?.installed ?? []).filter((p) => !p.missing && p.manifest.widget !== undefined).map((p) => p.manifest),
    ]
    const q = pickQ.trim().toLowerCase()
    return q ? all.filter((m) => `${m.name} ${m.description ?? ''} ${m.id}`.toLowerCase().includes(q)) : all
  })
  /** "needs a Pi-hole connection" / "uses Pi-hole (host)" */
  function connHint(id: string) {
    const k = connKindOf(id)
    if (!k) return ''
    const have = connsOf(id)
    const needed = k.fields.some((f) => f.required)
    if (!have.length) return needed ? `Needs a ${k.name} connection: you can make it while adding the widget` : `Can use a ${k.name} connection (optional)`
    return `Uses ${have.length === 1 ? `the connection “${have[0].name}”` : `one of ${have.length} ${k.name} connections`}`
  }

  // ---- status badges ----
  type Badge = { label: string; cls: string; title: string }
  function secretSet(w: PluginWidget, key: string) {
    if (w.connection) return !!conns?.connections.find((c) => c.id === w.connection)?.secrets?.[key]
    return !!w.settings[key]
  }
  const missingSecret = (m: PluginManifest, w: PluginWidget) => (m.settings ?? []).some((f) => f.type === 'secret' && f.required && !secretSet(w, f.key))
  /** one widget: only problems, so a long list stays calm */
  function widgetStatus(m: PluginManifest, w: PluginWidget): Badge | null {
    if (!store.can('plugins')) return null
    if (missingSecret(m, w)) return { label: 'Missing secret', cls: 'warn', title: 'A required password or key is not set' }
    const r = data?.runs?.[w.id]
    if (w.enabled && r?.failsInRow) return { label: 'Error', cls: 'bad', title: r.lastError ?? '' }
    return null
  }
  function pluginStatus(p: PluginView): Badge {
    if (p.missing) return { label: 'Error', cls: 'bad', title: "This plugin's files are missing" }
    const ws = widgetsOf(p.manifest.id)
    if (!ws.length) return { label: 'No widgets', cls: '', title: 'Installed, but no widget uses it yet' }
    if (!ws.some((w) => w.enabled)) return { label: 'Disabled', cls: '', title: 'All its widgets are hidden from the dashboard' }
    if (ws.some((w) => missingSecret(p.manifest, w))) return { label: 'Missing secret', cls: 'warn', title: 'A widget is missing a required password or key' }
    const bad = ws.find((w) => w.enabled && data?.runs?.[w.id]?.failsInRow)
    if (bad) return { label: 'Error', cls: 'bad', title: data?.runs?.[bad.id]?.lastError ?? '' }
    if (!ws.some((w) => w.enabled && data?.runs?.[w.id])) return { label: 'Not run yet', cls: '', title: 'Its widgets run when someone looks at them' }
    return { label: 'OK', cls: 'ok', title: 'Its widgets ran without errors' }
  }
  function lastRunOf(id: string) {
    const ts = widgetsOf(id)
      .map((w) => data?.runs?.[w.id]?.lastRun ?? '')
      .filter((t) => t && !t.startsWith('0001'))
      .sort()
    return ts[ts.length - 1] ?? ''
  }

  const kinds: Record<PluginKind, { name: string; hint: string }> = {
    light: { name: 'Light', hint: 'No code: settings and a template. The safest and lightest kind.' },
    sandboxed: { name: 'Sandboxed', hint: 'Code in a sandbox: safe even from strangers, but each one uses some memory, which adds up with many.' },
    native: { name: 'Native', hint: "Compiled into CasaDash: the fastest. Runs with CasaDash's own access, so it is only as safe as its review." },
  }

  const installedFrom = (id: string) => data?.installed.find((p) => p.manifest.id === id)
  const repoAvailable = (r: RepoCatalog) => r.plugins.filter((c) => !installedFrom(c.id))
  const repoOf = (src: string) => repos?.find((r) => src.startsWith(r.url.replace(/[^/]*$/, '')))
  /** The catalog entry of the repository p came from, if it lists p. */
  function entryFor(p: PluginView) {
    if (p.native) return null
    const r = repoOf(p.source)
    return r?.plugins.find((c) => c.id === p.manifest.id) ?? null
  }
  /** An update only when the server says the entry is newer (semantic
   * version compare) and runs on this CasaDash: never a downgrade. */
  function updateFor(p: PluginView) {
    const c = entryFor(p)
    return c?.update && c.manifest ? c : null
  }
  /** A newer release this CasaDash is too old for. */
  function laterFor(p: PluginView) {
    const c = entryFor(p)
    if (!c) return null
    if (c.later) return c.later
    return c.needs && c.version !== p.manifest.version ? { version: c.version, needs: c.needs } : null
  }
  function sourceText(p: PluginView) {
    if (p.native) return 'built in'
    const r = repoOf(p.source)
    return r ? `from ${r.name}` : 'from a link'
  }
  /** Ask before installing anything the CasaDash project hasn't checked. */
  async function okUnverified(name: string, url: string) {
    if (isVerified(url)) return true
    return (await ask(`${name} is not verified: nobody from CasaDash has checked it. It may break, stop working or misbehave, ` +
        `and it can contact the hosts it lists and the addresses you give it.\n\n` +
        `Before you install it, read "How to check a plugin" (linked under Plugin repositories).\n\nInstall anyway?`,))
  }
  async function installEntry(c: CatalogEntry, update = false) {
    if (!update && !(await okUnverified(c.name, c.manifest))) return
    const r = await act(() => api.post<{ id: string; updated: boolean }>('/api/plugins', { url: c.manifest }))
    if (r) store.toast(update ? `Updated ${c.name} to ${c.version}` : `Installed ${c.name}`)
  }
  async function saveRepos(list: string[]) {
    const r = await act(() => api.put<{ repos: string[] }>('/api/plugins/repos', { repos: list }))
    if (r) {
      newRepo = ''
      await loadCatalog()
    }
  }
  async function addRepo() {
    const u = newRepo.trim()
    if (!u || !data) return
    if (!(await ask('Plugins from this repository are not verified: nobody from CasaDash has checked them. Add it?'))) return
    saveRepos([...data.repos, u])
  }
  const removeRepo = (u: string) => data && saveRepos(data.repos.filter((x) => x !== u))

  async function act<T>(fn: () => Promise<T>, msg?: string) {
    busy = true
    const r = await store.run(fn, msg) // also reloads the dashboard
    await load()
    busy = false
    return r
  }

  /** A plugin that searches the local network asks first, and the grant is stored. */
  async function install(m: PluginManifest) {
    const grants: string[] = []
    if (m.permissions?.lan) {
      const ok = (await ask(`${m.name} searches your local network.\n\n` +
          `It may ask CasaDash to look for devices (a broadcast on your LAN), and to check ports and web pages ` +
          `of private addresses (192.168.x.x, 10.x.x.x, 172.16–31.x.x) that it found or that you enter. ` +
          `Nothing leaves your network, and it can't reach anything else.\n\nAllow and install?`,))
      if (!ok) return
      grants.push('lan')
    }
    act(() => api.post('/api/plugins', { id: m.id, grants }), 'Plugin installed')
  }
  async function installFromUrl() {
    if (!(await okUnverified('This plugin', installUrl.trim()))) return
    const r = await act(() => api.post<{ id: string; updated: boolean }>('/api/plugins', { url: installUrl.trim() }))
    if (r) {
      store.toast(r.updated ? `Updated ${r.id}` : `Installed ${r.id}`)
      installUrl = ''
    }
  }
  async function uninstall(p: PluginView) {
    const n = widgetsOf(p.manifest.id).length
    if (!(await ask({ text: `Remove ${p.manifest.name}${n ? ` and its ${n} widget(s)` : ''}?`, ok: 'Remove', danger: true }))) return
    act(() => api.del(`/api/plugins/${encodeURIComponent(p.manifest.id)}`), 'Plugin removed')
  }

  const widgetsOf = (id: string) => data?.widgets.filter((w) => w.plugin === id) ?? []
  // single-repository GitHub releases widgets that one Releases widget can replace
  let oldReleases = $derived(data?.widgets.filter((w) => w.plugin === 'github-releases' && !w.owner && w.settings.repo) ?? [])
  async function mergeReleases() {
    const n = oldReleases.length
    if (!(await ask(`Replace ${n} GitHub releases widget${n === 1 ? '' : 's'} with one Releases widget?`))) return
    if (await act(() => api.post('/api/releases/merge', {}), `Merged ${n} widget${n === 1 ? '' : 's'} into one Releases widget`)) store.widgetRev++
  }
  const manifestOf = (id: string) => data?.installed.find((p) => p.manifest.id === id)?.manifest ?? data?.builtin?.find((m) => m.id === id)
  const empty = (f: PluginField) => (f.type === 'links' || f.type === 'projects' ? [] : f.type === 'bool' ? false : '')

  function hosts(m: PluginManifest): string {
    const h = [...(m.permissions?.hosts ?? [])]
    if (m.settings?.some((f) => f.type === 'url' || f.type === 'urls')) h.push('the address you enter')
    return h.length ? h.join(', ') : 'nothing'
  }

  // ---- connections in the widget editor ----
  /** the kind of connection a plugin's widgets use (only for people who manage plugins) */
  const connKindOf = (pluginId: string) => conns?.kinds.find((k) => k.plugins.includes(pluginId))
  const connsOf = (pluginId: string) => {
    const k = connKindOf(pluginId)
    return k ? (conns?.connections ?? []).filter((c) => c.kind === k.kind) : []
  }
  const connName = (id?: string) => conns?.connections.find((c) => c.id === id)?.name ?? ''
  /** a setting that comes from the widget's connection, not shown in the editor */
  function fromConn(key: string) {
    if (!edit || !edit.connection || edit.connection === 'new') return false
    return !!connKindOf(edit.plugin.id)?.fields.some((f) => f.key === key)
  }
  /** switching to own settings or a new connection starts from the connection's values */
  function pickConnection(next: string) {
    if (!edit) return
    const prev = conns?.connections.find((c) => c.id === edit!.connection)
    const k = connKindOf(edit.plugin.id)
    if (prev && k && (next === '' || next === 'new')) {
      for (const f of k.fields) {
        if (f.key === k.urlKey) edit.values[f.key] = prev.url ?? ''
        else if (f.type === 'secret') edit.values[f.key] = next === '' && prev.secrets?.[f.key] ? MASK : ''
        else if (prev.values && f.key in prev.values) edit.values[f.key] = prev.values[f.key]
      }
    }
    edit.connection = next
  }

  // ---- widget editor ----
  function newWidget(m: PluginManifest) {
    const values: Record<string, unknown> = {}
    for (const f of m.settings ?? []) values[f.key] = f.default ?? empty(f)
    const have = connsOf(m.id)
    edit = { id: '', plugin: m, title: '', visible: true, values, connection: connKindOf(m.id) ? (have[0]?.id ?? 'new') : '' }
    picking = false
    preview = null
    previewErr = ''
  }
  function editWidget(w: PluginWidget) {
    const m = manifestOf(w.plugin)
    if (!m) return
    const values: Record<string, unknown> = {}
    for (const f of m.settings ?? []) values[f.key] = w.settings[f.key] ?? empty(f)
    edit = { id: w.id, plugin: m, title: w.title, visible: !w.private, values, dismissed: w.dismissed?.length ?? 0, connection: w.connection ?? '' }
    saved = JSON.stringify(body())
    preview = null
    previewErr = ''
  }
  function body() {
    if (!edit) return {}
    const settings: Record<string, unknown> = {}
    for (const f of edit.plugin.settings ?? []) {
      const v = edit.values[f.key]
      if (v === '' || v === null || v === undefined || fromConn(f.key)) continue
      if (f.type === 'projects') {
        settings[f.key] = (v as ReleaseProject[]).filter((p) => p.repo?.trim())
        continue
      }
      settings[f.key] = f.type === 'number' ? Number(v) : v
    }
    const out: Record<string, unknown> = { plugin: edit.plugin.id, title: edit.title.trim(), private: !edit.visible, settings }
    if (connKindOf(edit.plugin.id)) out.connection = edit.connection
    return out
  }
  async function test() {
    if (!edit) return
    preview = null
    previewErr = 'Testing…'
    try {
      preview = await api.post<WidgetResult>('/api/plugins/test', { ...body(), id: edit.id })
      previewErr = ''
    } catch (e) {
      previewErr = (e as Error).message
    }
  }
  // live preview: the editor tests by itself a moment after a change, once
  // the required settings are filled in (the same request as Test)
  const ready = () => !!edit && (edit.plugin.settings ?? []).every((f) => !f.required || fromConn(f.key) || (edit!.values[f.key] !== '' && edit!.values[f.key] != null))
  let lastTested = ''
  $effect(() => {
    if (!edit) return
    const b = JSON.stringify(body())
    if (b === lastTested || !ready()) return
    const t = setTimeout(() => {
      lastTested = b
      test()
    }, 900)
    return () => clearTimeout(t)
  })
  // what the preview widget needs to know about itself
  const previewInfo = $derived(edit ? { id: edit.id || 'preview', plugin: edit.plugin.id, name: edit.plugin.name, title: edit.title, icon: edit.plugin.icon, type: edit.plugin.widget?.type ?? '', ui: !!edit.plugin.ui } : null)

  // run one of the plugin's actions (e.g. Scan) with the saved settings,
  // also for a widget that isn't shown on the dashboard
  let saved = $state('') // the settings as saved, to know when the form differs
  let changed = $derived(!!edit?.id && JSON.stringify(body()) !== saved)
  async function runAction(a: PluginAction) {
    if (!edit?.id || !(await ask(a.confirm || `${a.label}?`))) return
    preview = null
    previewErr = `${a.label}…`
    try {
      preview = await api.post<WidgetResult>(`/api/widgets/plugin/${encodeURIComponent(edit.id)}/action`, { action: a.id })
      previewErr = ''
      store.load()
    } catch (e) {
      previewErr = (e as Error).message
    }
  }
  async function copy(v: string) {
    try {
      await navigator.clipboard.writeText(v)
      store.toast('Copied')
    } catch {
      store.toast('Copying is blocked here: select the text and copy it', 'err')
    }
  }
  function openDetected() {
    store.dockerOpen = true
  }
  async function restoreDismissed() {
    if (!edit) return
    const e = edit
    if (await act(() => api.del(`/api/plugins/widgets/${e.id}/dismissed`), 'Dismissed apps will be suggested again')) e.dismissed = 0
  }
  async function saveWidget() {
    if (!edit) return
    const e = edit
    const r = await act(
      () => (e.id ? api.put(`/api/plugins/widgets/${e.id}`, body()) : api.post('/api/plugins/widgets', body())),
      e.id ? 'Widget saved' : 'Widget added to the sidebar',
    )
    if (r) {
      edit = null
      store.widgetRev++ // show the new settings now, not at the next refresh
    }
  }
  const toggle = (w: PluginWidget) => act(() => api.put(`/api/plugins/widgets/${w.id}`, { title: w.title, enabled: !w.enabled }))
  async function removeWidget(w: PluginWidget) {
    if (!(await ask({ text: `Remove the widget "${w.title || w.plugin}"?`, ok: 'Remove', danger: true }))) return
    act(() => api.del(`/api/plugins/widgets/${w.id}`), 'Widget removed')
  }
  function move(w: PluginWidget, dir: -1 | 1) {
    if (!data) return
    const ids = data.widgets.map((x) => x.id)
    const i = ids.indexOf(w.id)
    const j = i + dir
    if (j < 0 || j >= ids.length) return
    ;[ids[i], ids[j]] = [ids[j], ids[i]]
    act(() => api.put('/api/plugins/widgets/order', ids))
  }
</script>

{#if edit}
  {@const m = edit.plugin}
  <button class="btn small" onclick={() => (edit = null)}><Icon name="left" /> Back</button>
  <div class="editor">
  <div class="form">
  <h4>{edit.id ? 'Edit' : 'New'} {m.name} widget</h4>
  <label class="field"><span>Title (optional)</span><input type="text" maxlength="60" bind:value={edit.title} placeholder="Defaults to what the plugin provides" /></label>
  <label class="check" title="When off, only you (logged in) see this widget">
    <input type="checkbox" role="switch" bind:checked={edit.visible} /> Visible to everyone who sees the page <span class="muted small">(off: only people who edit the dashboard, and the widget’s own user)</span>
  </label>
  {#if connKindOf(m.id)}
    {@const ck = connKindOf(m.id)!}
    <label class="field">
      <span>Connection</span>
      <select value={edit.connection} onchange={(e) => pickConnection(e.currentTarget.value)}>
        {#each connsOf(m.id) as c (c.id)}<option value={c.id}>{c.name}{c.url ? ` · ${c.url}` : ''}</option>{/each}
        <option value="new">New {ck.name} connection from the settings below</option>
        <option value="">Own settings (this widget only)</option>
      </select>
      <small>
        {#if edit.connection === 'new'}The address and secrets below are saved as a connection other widgets can use too (or join an equal one).
        {:else if edit.connection}Address and secrets come from “{connName(edit.connection)}”: change them under Connections, for every widget that uses it.
        {:else}This widget keeps its own address and secrets.{/if}
      </small>
    </label>
  {/if}
  {#each (m.settings ?? []).filter((f) => !fromConn(f.key)) as f (f.key)}
    {#if f.type === 'bool'}
      <label class="check"><input type="checkbox" role="switch" bind:checked={edit.values[f.key] as boolean} /> {f.label}</label>
    {:else if f.type === 'note'}
      <label class="field">
        <span>{f.label}</span>
        <textarea rows="10" maxlength="20000" bind:value={edit.values[f.key]} placeholder="- Renew the domain in March&#10;- **Backup** the NAS"></textarea>
        {#if f.help}<small>{f.help}</small>{/if}
      </label>
    {:else if f.type === 'projects'}
      <div class="field">
        <span>{f.label}</span>
        <ProjectsEditor bind:projects={edit.values[f.key] as ReleaseProject[]} />
      </div>
    {:else if f.type === 'links'}
      <div class="field">
        <span>{f.label}</span>
        <LinksEditor bind:links={edit.values[f.key] as { name: string; url: string; icon?: string }[]} />
      </div>
    {:else}
      <label class="field">
        <span>{f.label}{f.required ? '' : ' (optional)'}</span>
        {#if f.type === 'select'}
          <select bind:value={edit.values[f.key]}>
            {#each f.options ?? [] as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
          </select>
        {:else if f.type === 'number'}
          <input type="number" min={f.min} max={f.max} bind:value={edit.values[f.key]} placeholder={f.placeholder} />
        {:else if f.type === 'urls'}
          <textarea rows="3" maxlength="9000" bind:value={edit.values[f.key]} placeholder={f.placeholder} spellcheck="false"></textarea>
        {:else if f.type === 'secret'}
          <input type="password" autocomplete="off" bind:value={edit.values[f.key]} placeholder={edit.values[f.key] === MASK ? 'Saved (leave as is to keep)' : f.placeholder} />
        {:else}
          <input type={f.type === 'url' ? 'url' : 'text'} bind:value={edit.values[f.key]} placeholder={f.placeholder} />
        {/if}
        {#if f.help}<small>{f.help}</small>{/if}
      </label>
    {/if}
  {/each}
  <div class="row">
    <button class="btn" onclick={test}>Test</button>
    {#if edit.id}
      {#each edit.plugin.actions ?? [] as a (a.id)}
        <button class="btn" onclick={() => runAction(a)} disabled={changed} title={changed ? 'Save the widget first: actions use the saved settings' : ''}>{a.label}</button>
      {/each}
    {/if}
    <button class="btn primary" onclick={saveWidget} disabled={busy}><Icon name="check" /> {edit.id ? 'Save widget' : 'Add widget'}</button>
  </div>
  {#if edit.dismissed}
    <p class="muted small">
      You dismissed {edit.dismissed} suggested app{edit.dismissed === 1 ? '' : 's'} from this widget.
      <button class="link" onclick={restoreDismissed}>Suggest them again</button>
    </p>
  {/if}
  {#if edit.id && edit.plugin.actions?.length}
    <p class="muted small">{changed ? 'Save the widget to use ' + edit.plugin.actions.map((a) => a.label).join(', ') + ' with these settings.' : 'Buttons work even when the widget is off the dashboard.'}</p>
  {/if}
  {#if previewErr}<p class="small" class:err-text={!previewErr.endsWith('…')}>{previewErr}</p>{/if}
  </div>
  <aside class="live" aria-label="Preview">
    <h4>Preview</h4>
    {#if preview && previewInfo}
      {#if edit.plugin.ui}
        <p class="muted small">This plugin draws its own view, which shows on the dashboard once the widget is saved. What it found:</p>
      {/if}
      <WidgetView w={previewInfo} {preview} />
      {#if preview.warning}<p class="small muted">⚠ {preview.warning}</p>{/if}
      {#each Object.entries(preview.found ?? {}) as [k, v] (k)}
        {@const f = edit.plugin.settings?.find((x) => x.key === k)}
        <p class="small found">
          Found {f?.label ?? k}: <code>{v}</code>
          <button class="btn small" onclick={() => copy(v)}>Copy</button>
          {#if edit.values[k] !== v}<button class="btn small" onclick={() => edit && (edit.values[k] = v)}>Use it</button>{:else}<span class="muted">in the box, press Save to keep it</span>{/if}
        </p>
      {/each}
      {#if preview.suggestions?.length}
        <button class="link small" onclick={openDetected}>{preview.suggestions.length} found app{preview.suggestions.length === 1 ? '' : 's'} to add →</button>
      {/if}
    {:else if !previewErr}
      <p class="muted small">{ready() ? 'Loading…' : 'Fill in the settings: the widget shows here as it will on the dashboard.'}</p>
    {/if}
  </aside>
  </div>
{:else if picking}
  <!-- the widget picker: every kind of widget this user may add -->
  <div class="row nowrap">
    <button class="btn small" onclick={() => (picking = false)}><Icon name="left" /> Back</button>
    <input type="search" class="grow" bind:value={pickQ} placeholder="Find a widget…" aria-label="Find a widget" />
  </div>
  <div class="picker">
    {#each pickable as m (m.id)}
      {@const hint = connHint(m.id)}
      <button class="pcard" onclick={() => newWidget(m)}>
        <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={28} /></span>
        <strong>{m.name}</strong>
        <span class="muted small">{m.description ?? ''}</span>
        {#if hint}<span class="hint small">{hint}</span>{/if}
        {#if widgetsOf(m.id).length}<span class="muted small">{widgetsOf(m.id).length} on the dashboard</span>{/if}
      </button>
    {:else}
      <p class="muted small">No widget matches “{pickQ}”.</p>
    {/each}
  </div>
  {#if store.can('plugins')}
    <p class="muted small">More widgets come with plugins: <button class="link" onclick={() => goto('plugins/catalog')}>get plugins</button>.</p>
  {/if}
{:else if view === 'widgets'}
  {#if store.can('plugins')}
    <p class="muted small">
      Widgets show information from CasaDash or from your services. Add one, then place it on a page in edit mode.
      <a href="https://github.com/robogrikis/casadash/blob/main/docs/plugins.md" target="_blank" rel="noreferrer">How plugins work</a>
    </p>
  {:else}
    <p class="muted small">Your own widgets: Links, Notes and Embed. Add them here, then place them on your pages in edit mode.</p>
  {/if}
  <div class="row"><button class="btn primary" onclick={() => ((picking = true), (pickQ = ''))}><Icon name="plus" /> Add a widget</button></div>

  {#if store.isAdmin}
    <h4>Part of CasaDash</h4>
    <div class="card">
      <div class="bi">
        <label class="check"><input type="checkbox" role="switch" bind:checked={s.widgets.host} /> <span><strong>Host stats</strong> · CPU, RAM, disk and network of this machine</span></label>
      </div>
      {#if s.widgets.host}
        <label class="check sub"><input type="checkbox" role="switch" bind:checked={s.widgets.public} /> Host stats visible without login</label>
        <p class="muted small sub">In Docker, mount the host's <code>/proc</code> at <code>/host/proc</code>. Reachable from the internet? Keep server stats private.</p>
      {/if}
      <div class="bi">
        <label class="check"><input type="checkbox" role="switch" bind:checked={s.widgets.docker} /> <span><strong>Docker</strong> · start, stop and restart containers (button in the top bar)</span></label>
        <button class="link" onclick={() => goto('docker')}>Docker hosts</button>
      </div>
      <p class="muted small">Switches here are kept with <strong>Save</strong>.</p>
    </div>
  {/if}

  <h4>Your widgets</h4>
  {#if !data}
    <p class="muted">Loading…</p>
  {:else if !data.widgets.length}
    <p class="muted small">No widgets yet.</p>
  {/if}
  {#each [...(data?.builtin ?? []), ...(data?.installed ?? []).map((p) => p.manifest)] as m (m.id)}
    {#if widgetsOf(m.id).length}
      <div class="card">
        <div class="ph">
          <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={22} /></span>
          <strong>{m.name}</strong>
          <span class="spacer"></span>
          <button class="btn small" onclick={() => newWidget(m)}><Icon name="plus" /> Add</button>
        </div>
        {#each widgetsOf(m.id) as w (w.id)}
          {@const st = widgetStatus(m, w)}
          <div class="wrow">
            <input type="checkbox" role="switch" checked={w.enabled} title="Show on the dashboard" aria-label="Show on the dashboard" onchange={() => toggle(w)} />
            <span class="wt"
              >{w.title || (w.settings.url as string) || (w.settings.repo as string) || connName(w.connection) || m.name}
              {#if m.id === 'links'}<span class="muted small">· {((w.settings.links as unknown[]) ?? []).length} links</span>{/if}
              {#if m.id === 'releases'}<span class="muted small">· {((w.settings.projects as unknown[]) ?? []).length} projects</span>{/if}
              {#if w.connection && connName(w.connection)}<span class="muted small">· {connName(w.connection)}</span>{/if}</span
            >
            {#if st}<span class="badge {st.cls}" title={st.title}>{st.label}</span>{/if}
            {#if w.private}<span class="muted" title="Private: hidden from visitors and from users who can’t edit the dashboard"><Icon name="lock" /></span>{/if}
            <button class="icon-btn" title="Move up" aria-label="Move up" onclick={() => move(w, -1)}>↑</button>
            <button class="icon-btn" title="Move down" aria-label="Move down" onclick={() => move(w, 1)}>↓</button>
            <button class="icon-btn" title="Edit" aria-label="Edit" onclick={() => editWidget(w)}><Icon name="edit" /></button>
            <button class="icon-btn" title="Remove" aria-label="Remove" onclick={() => removeWidget(w)}><Icon name="trash" /></button>
          </div>
        {/each}
        {#if m.id === 'releases' && oldReleases.length && store.can('plugins')}
          <div class="merge">
            <span class="small">
              You have {oldReleases.length} single-repository <strong>GitHub releases</strong> widget{oldReleases.length === 1 ? '' : 's'}
              ({oldReleases.map((w) => w.title || w.settings.repo).join(', ')}). Merge {oldReleases.length === 1 ? 'it' : 'them'} into one Releases widget?
              It takes the place of the first; the old ones are removed (you can undo it in History).
            </span>
            <button class="btn small primary" disabled={busy} onclick={mergeReleases}>Merge into one</button>
          </div>
        {/if}
      </div>
    {/if}
  {/each}
{:else if !store.can('plugins')}
  <p class="muted small">Plugins are managed by the admins.</p>
{:else if !data}
  <p class="muted">Loading…</p>
{:else if view === 'installed'}
  {#if !data.installed.length}<p class="muted small">No plugins installed yet. <button class="link" onclick={() => goto('plugins/catalog')}>Get plugins</button></p>{/if}
  {#each data.installed as p (p.manifest.id)}
    {@const m = p.manifest}
    {@const st = pluginStatus(p)}
    {@const last = lastRunOf(m.id)}
    <div class="card">
      <div class="ph">
        <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={28} /></span>
        <div class="pt">
          <strong>{m.name}</strong>
          <span class="badge {st.cls}" title={st.title}>{st.label}</span>
          {#if p.kind}<span class="badge {p.kind}" title={kinds[p.kind].hint}>{kinds[p.kind].name}</span>{/if}
          {#if !p.missing && !p.verified}<span class="badge warn" title="Nobody from CasaDash has checked this plugin">Not verified</span>{/if}
          <span class="muted small">{m.version} · {sourceText(p)}</span>
          {#if m.description}<div class="muted small">{m.description}</div>{/if}
          {#if !p.missing}
            <div class="muted small">
              {widgetsOf(m.id).length ? `${widgetsOf(m.id).length} widget${widgetsOf(m.id).length === 1 ? '' : 's'}` : 'No widgets'}{last ? ` · refreshed ${when(last)}` : ''}
              · can contact {hosts(m)}
            </div>
          {/if}
          {#if p.grants?.includes('lan')}<div class="muted small">Allowed to search your local network</div>{/if}
          {#if st.cls === 'bad' && st.title}<div class="err-text small">{st.title}</div>{/if}
          {#if updateFor(p)}
            {@const up = updateFor(p)!}
            <button class="btn small primary update" disabled={busy} onclick={() => installEntry(up, true)}>Update to {up.version}</button>
          {/if}
          {#if laterFor(p)}
            {@const l = laterFor(p)!}
            <div class="muted small">Version {l.version} needs CasaDash {l.needs} or newer: update CasaDash to get it.</div>
          {/if}
        </div>
      </div>
      {#if p.missing}<p class="err-text small">This plugin's files are missing. Remove it, then install it again.</p>{/if}
      <div class="row">
        {#if !p.missing}<button class="btn small primary" onclick={() => newWidget(m)}><Icon name="plus" /> Add widget</button>{/if}
        {#if widgetsOf(m.id).length}<button class="btn small" onclick={() => goto('widgets')}>Its widgets</button>{/if}
        <button class="btn small" onclick={() => (readme = readme === m.id ? null : m.id)}>{readme === m.id ? 'Hide' : 'Read'} README</button>
        <span class="spacer"></span>
        <button class="btn small danger" onclick={() => uninstall(p)}><Icon name="trash" /> Remove</button>
      </div>
      {#if readme === m.id}<div class="readme">{@html markdown(p.readme || '_No README._')}</div>{/if}
    </div>
  {/each}
{:else if view === 'connections'}
  {#if conns}<ConnectionsPanel {conns} widgets={data.widgets} runs={data.runs ?? {}} reload={load} />{/if}
{:else if view === 'catalog'}
  <ul class="kinds small">
    {#each Object.entries(kinds) as [id, k] (id)}
      <li>
        <button class="badge {id}" class:off={kindFilter && kindFilter !== id} aria-pressed={kindFilter === id} onclick={() => (kindFilter = kindFilter === id ? '' : (id as PluginKind))}>{k.name}</button>
        {k.hint}
      </li>
    {/each}
  </ul>
  {#if kindFilter}<p class="muted small">Showing {kinds[kindFilter].name} plugins only. <button class="link" onclick={() => (kindFilter = '')}>Show all</button></p>{/if}
  {#if catalogErr}
    <p class="muted small">Could not load the plugin lists ({catalogErr}). <button class="link" onclick={loadCatalog}>Try again</button></p>
  {/if}
  {#each repos ?? [{ url: '', name: 'casadash-plugins', verified: true, plugins: [] }] as r, ri (r.url || ri)}
    <div class="repo">
      <strong>{r.name}</strong>
      {#if r.verified}<span class="badge ok" title="Plugins here are checked by the CasaDash project">Verified</span>{:else}<span class="badge warn" title="Nobody from CasaDash has checked these plugins">Not verified</span>{/if}
    </div>
    {#if r.error}<p class="muted small">Could not load this list ({r.error}). Built-in plugins still install. <button class="link" onclick={loadCatalog}>Try again</button></p>{/if}
    <div class="cards">
      {#if ri === 0 && (!kindFilter || kindFilter === 'native')}
        {#each data.available as p (p.manifest.id)}
          {@const m = p.manifest}
          <div class="card">
            <div class="ph">
              <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={28} /></span>
              <div class="pt">
                <strong>{m.name}</strong> <span class="badge native" title={kinds.native.hint}>Native</span>
                <span class="muted small">{m.version} · updates come with CasaDash</span>
                {#if m.description}<div class="muted small">{m.description}</div>{/if}
                <div class="muted small">Can contact: {hosts(m)} · installs without a download</div>
                {#if m.permissions?.lan}<div class="muted small">Searches your local network (asks before installing)</div>{/if}
              </div>
            </div>
            <div class="row">
              <button class="btn small primary" disabled={busy} onclick={() => install(m)}><Icon name="download" /> Install</button>
              <button class="btn small" onclick={() => (readme = readme === m.id ? null : m.id)}>{readme === m.id ? 'Hide' : 'Read'} README</button>
            </div>
            {#if readme === m.id}<div class="readme">{@html markdown(p.readme || '_No README._')}</div>{/if}
          </div>
        {/each}
      {/if}
      {#each repoAvailable(r).filter((c) => !kindFilter || c.kind === kindFilter) as c (c.id)}
        <div class="card">
          <div class="ph">
            <span class="pi"><AppIcon icon={c.icon ?? ''} name={c.name} size={28} /></span>
            <div class="pt">
              <strong>{c.name}</strong>
              {#if c.kind}<span class="badge {c.kind}" title={kinds[c.kind].hint}>{kinds[c.kind].name}</span>{/if}
              <span class="muted small">{c.version}</span>
              {#if c.description}<div class="muted small">{c.description}</div>{/if}
              {#if c.needs}<div class="muted small">Needs CasaDash {c.needs} or newer: update CasaDash to install it.</div>{/if}
            </div>
          </div>
          <div class="row">
            <button class="btn small primary" disabled={busy || !c.manifest} title={c.needs ? `Needs CasaDash ${c.needs} or newer` : undefined} onclick={() => installEntry(c)}><Icon name="download" /> Install</button>
            {#if c.homepage}<a class="btn small" href={c.homepage} target="_blank" rel="noopener noreferrer">README</a>{/if}
          </div>
        </div>
      {/each}
    </div>
    {#if repos && !r.error && !repoAvailable(r).length && !(ri === 0 && data.available.length)}
      <p class="muted small">Everything from {r.name} is installed.</p>
    {/if}
  {/each}
{:else if view === 'repos'}
  <p class="muted small">
    Plugins from other repositories are <strong>not verified</strong>: <a href={REVIEW} target="_blank" rel="noreferrer">how to check a plugin</a>.
    The official casadash-plugins repository is always listed.
  </p>
  {#each data.repos as u (u)}
    <div class="wrow">
      <span class="wt" title={u}>{u}</span>
      <button class="icon-btn" title="Remove this repository" aria-label="Remove this repository" disabled={busy} onclick={() => removeRepo(u)}><Icon name="trash" /></button>
    </div>
  {/each}
  <div class="row nowrap">
    <input type="url" bind:value={newRepo} placeholder="https://…/catalog.json" aria-label="Repository address" />
    <button class="btn" disabled={!newRepo.trim() || busy} onclick={addRepo}>Add</button>
  </div>

  <h4>Install from a link</h4>
  <div class="row nowrap">
    <input type="url" bind:value={installUrl} placeholder="https://…/manifest.json" aria-label="Plugin manifest address" />
    <button class="btn" disabled={!installUrl.trim() || busy} onclick={installFromUrl}>Install</button>
  </div>
  <small class="muted">Plugins can only contact the hosts they declare and the addresses you type into their settings.</small>
{/if}

<style>
  .card .row {
    flex-wrap: wrap;
  }
  .btn :global(svg) {
    width: 15px;
    height: 15px;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  .picker,
  .cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 10px;
    margin: 12px 0;
  }
  .cards .card {
    margin: 0;
  }
  .pcard {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    text-align: left;
    padding: 12px;
    border-radius: 12px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    color: inherit;
    cursor: pointer;
    font: inherit;
  }
  .pcard:hover,
  .pcard:focus-visible {
    border-color: var(--accent);
  }
  .hint {
    color: var(--accent);
  }
  .editor {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(260px, 340px);
    gap: 24px;
    align-items: start;
  }
  .live {
    position: sticky;
    top: 12px;
  }
  .live :global(.widget) {
    margin-bottom: 8px;
  }
  @media (max-width: 1100px) {
    .editor {
      grid-template-columns: minmax(0, 1fr);
    }
    .live {
      position: static;
    }
  }
  .sub {
    margin-left: 26px;
  }
  .badge.bad {
    color: #e5484d;
    border-color: currentColor;
  }
  button.badge {
    cursor: pointer;
    font: inherit;
    font-size: 11px;
    color: inherit;
  }
  button.badge.native {
    color: #fff;
  }
  button.badge.off {
    opacity: 0.45;
  }
  .merge {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    padding: 8px 10px;
    border-radius: 10px;
    border: 1px dashed var(--accent);
  }
  h4 {
    margin: 20px 0 10px;
    font-size: 14px;
  }
  .card {
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    padding: 12px;
    margin-bottom: 10px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .ph {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
  .pi {
    flex: none;
    display: inline-flex;
    width: 28px;
    height: 28px;
  }
  .pt {
    min-width: 0;
  }
  .wrow {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 8px;
    border-radius: 8px;
    background: var(--input);
    font-size: 13px;
  }
  .wt {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .wrow .icon-btn {
    width: 26px;
    height: 26px;
  }
  .bi {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .bi .check {
    flex: 1;
    margin: 0;
  }
  .badge {
    display: inline-block;
    margin: 0 4px;
    padding: 0 7px;
    border-radius: 999px;
    font-size: 11px;
    line-height: 18px;
    background: var(--input);
    border: 1px solid var(--glass-border);
    vertical-align: 1px;
    white-space: nowrap;
  }
  .badge.native {
    background: var(--accent);
    border-color: var(--accent);
    color: #fff;
  }
  .badge.ok {
    color: #2e9e5b;
    border-color: currentColor;
  }
  .badge.warn {
    color: #d08a1a;
    border-color: currentColor;
  }
  .kinds {
    list-style: none;
    padding: 0;
    margin: 0 0 12px;
  }
  .kinds li {
    margin: 4px 0;
  }
  .kinds .badge {
    margin-left: 0;
    min-width: 64px;
    text-align: center;
  }
  .repo {
    margin: 12px 0 8px;
  }
  .update {
    margin-top: 6px;
  }
  .link {
    background: none;
    border: none;
    color: var(--accent);
    cursor: pointer;
    padding: 0 2px;
    font-size: 12.5px;
  }
  .nowrap {
    flex-wrap: nowrap;
  }
  .nowrap input {
    flex: 1;
  }
  .small {
    font-size: 12.5px;
  }
  .found {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .found code {
    user-select: all;
  }
  .readme {
    font-size: 13px;
    line-height: 1.5;
    padding: 4px 10px;
    border-radius: 10px;
    background: var(--input);
    overflow-x: auto;
  }
  .readme :global(h3),
  .readme :global(h4),
  .readme :global(h5) {
    margin: 12px 0 6px;
    font-size: 14px;
  }
  .readme :global(pre) {
    white-space: pre-wrap;
  }
  .readme :global(code) {
    font-size: 12px;
  }
</style>
