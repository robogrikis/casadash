<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type PluginList, type PluginManifest, type PluginView, type PluginWidget, type Settings, type WidgetResult } from '../lib/api'
  import { markdown } from '../lib/markdown'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let { s = $bindable(), goto }: { s: Settings; goto: (tab: 'widgets' | 'docker') => void } = $props()

  const MASK = '••••••••'
  let data = $state<PluginList | null>(null)
  let readme = $state<string | null>(null) // plugin id whose README is open
  let installUrl = $state('')
  let busy = $state(false)

  // inline widget editor
  let edit = $state<{ id: string; plugin: PluginManifest; title: string; visible: boolean; values: Record<string, unknown> } | null>(null)
  let preview = $state<WidgetResult | null>(null)
  let previewErr = $state('')

  async function load() {
    try {
      data = await api.get<PluginList>('/api/plugins')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  // plugins from the casadash-plugins repository (fetched by the server)
  type CatalogEntry = { id: string; name: string; version: string; description: string; icon?: string; homepage?: string; manifest: string }
  let catalog = $state<CatalogEntry[] | null>(null)
  let catalogErr = $state('')
  async function loadCatalog() {
    try {
      catalog = (await api.get<{ plugins: CatalogEntry[] }>('/api/plugins/catalog')).plugins
      catalogErr = ''
    } catch (e) {
      catalogErr = (e as Error).message
    }
  }
  onMount(() => {
    load()
    loadCatalog()
  })
  const installedFrom = (id: string) => data?.installed.find((p) => p.manifest.id === id)
  let repoAvailable = $derived((catalog ?? []).filter((c) => !installedFrom(c.id) && !data?.available.some((a) => a.manifest.id === c.id)))
  function updateFor(p: PluginView) {
    const c = catalog?.find((c) => c.id === p.manifest.id && c.manifest === p.source)
    return c && c.version !== p.manifest.version ? c : null
  }
  async function installEntry(c: CatalogEntry, update = false) {
    const r = await act(() => api.post<{ id: string; updated: boolean }>('/api/plugins', { url: c.manifest }))
    if (r) store.toast(update ? `Updated ${c.name} to ${c.version}` : `Installed ${c.name}`)
  }

  async function act<T>(fn: () => Promise<T>, msg?: string) {
    busy = true
    const r = await store.run(fn, msg) // also reloads the dashboard
    await load()
    busy = false
    return r
  }

  const install = (id: string) => act(() => api.post('/api/plugins', { id }), 'Plugin installed')
  async function installFromUrl() {
    const r = await act(() => api.post<{ id: string; updated: boolean }>('/api/plugins', { url: installUrl.trim() }))
    if (r) {
      store.toast(r.updated ? `Updated ${r.id}` : `Installed ${r.id}`)
      installUrl = ''
    }
  }
  function uninstall(p: PluginView) {
    const n = widgetsOf(p.manifest.id).length
    if (!confirm(`Remove ${p.manifest.name}${n ? ` and its ${n} widget(s)` : ''}?`)) return
    act(() => api.del(`/api/plugins/${encodeURIComponent(p.manifest.id)}`), 'Plugin removed')
  }

  const widgetsOf = (id: string) => data?.widgets.filter((w) => w.plugin === id) ?? []
  const manifestOf = (id: string) => data?.installed.find((p) => p.manifest.id === id)?.manifest

  function hosts(m: PluginManifest): string {
    const h = [...(m.permissions?.hosts ?? [])]
    if (m.settings?.some((f) => f.type === 'url')) h.push('the address you enter')
    return h.length ? h.join(', ') : 'nothing'
  }

  // ---- widget editor ----
  function newWidget(m: PluginManifest) {
    const values: Record<string, unknown> = {}
    for (const f of m.settings ?? []) values[f.key] = f.default ?? (f.type === 'bool' ? false : '')
    edit = { id: '', plugin: m, title: '', visible: true, values }
    preview = null
    previewErr = ''
  }
  function editWidget(w: PluginWidget) {
    const m = manifestOf(w.plugin)
    if (!m) return
    const values: Record<string, unknown> = {}
    for (const f of m.settings ?? []) values[f.key] = w.settings[f.key] ?? (f.type === 'bool' ? false : '')
    edit = { id: w.id, plugin: m, title: w.title, visible: !w.private, values }
    preview = null
    previewErr = ''
  }
  function body() {
    if (!edit) return {}
    const settings: Record<string, unknown> = {}
    for (const f of edit.plugin.settings ?? []) {
      const v = edit.values[f.key]
      if (v === '' || v === null || v === undefined) continue
      settings[f.key] = f.type === 'number' ? Number(v) : v
    }
    return { plugin: edit.plugin.id, title: edit.title.trim(), private: !edit.visible, settings }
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
  async function saveWidget() {
    if (!edit) return
    const e = edit
    const r = await act(
      () => (e.id ? api.put(`/api/plugins/widgets/${e.id}`, body()) : api.post('/api/plugins/widgets', body())),
      e.id ? 'Widget saved' : 'Widget added to the sidebar',
    )
    if (r) edit = null
  }
  const toggle = (w: PluginWidget) => act(() => api.put(`/api/plugins/widgets/${w.id}`, { title: w.title, enabled: !w.enabled }))
  function removeWidget(w: PluginWidget) {
    if (!confirm(`Remove the widget "${w.title || w.plugin}"?`)) return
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
  <button class="btn small" onclick={() => (edit = null)}>← Back to plugins</button>
  <h4>{edit.id ? 'Edit' : 'New'} {m.name} widget</h4>
  <label class="field"><span>Title (optional)</span><input type="text" maxlength="60" bind:value={edit.title} placeholder="Defaults to what the plugin provides" /></label>
  <label class="check" title="When off, only you (logged in) see this widget">
    <input type="checkbox" bind:checked={edit.visible} /> Visible without login <span class="muted small">(on pages that are visible without login)</span>
  </label>
  {#each m.settings ?? [] as f (f.key)}
    {#if f.type === 'bool'}
      <label class="check"><input type="checkbox" bind:checked={edit.values[f.key] as boolean} /> {f.label}</label>
    {:else}
      <label class="field">
        <span>{f.label}{f.required ? '' : ' (optional)'}</span>
        {#if f.type === 'select'}
          <select bind:value={edit.values[f.key]}>
            {#each f.options ?? [] as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
          </select>
        {:else if f.type === 'number'}
          <input type="number" min={f.min} max={f.max} bind:value={edit.values[f.key]} placeholder={f.placeholder} />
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
    <button class="btn primary" onclick={saveWidget} disabled={busy}><Icon name="check" /> {edit.id ? 'Save widget' : 'Add widget'}</button>
  </div>
  {#if previewErr}<p class="small" class:err-text={previewErr !== 'Testing…'}>{previewErr}</p>{/if}
  {#if preview}
    <div class="preview">
      <p class="small">✓ Works{preview.title ? `: ${preview.title}` : ''}</p>
      {#if preview.items}
        <ul class="small">{#each preview.items.slice(0, 5) as it, i (i)}<li>{it.title}{#if it.meta} <span class="muted">· {it.meta}</span>{/if}</li>{/each}</ul>
      {/if}
      {#if preview.stats}
        <ul class="small">{#each preview.stats as st, i (i)}<li>{st.label}: <strong>{st.value}</strong></li>{/each}</ul>
      {/if}
      {#if preview.meters}
        <ul class="small">{#each preview.meters as mt, i (i)}<li>{mt.label}: <strong>{mt.value || `${mt.percent.toFixed(0)}%`}</strong></li>{/each}</ul>
      {/if}
    </div>
  {/if}
{:else}
  <p class="muted small">
    Plugins add widgets to your dashboard. Each plugin can have several widgets, for example one per RSS feed.
    <a href="https://github.com/robogrikis/casadash/blob/main/docs/plugins.md" target="_blank" rel="noreferrer">How plugins work</a>
  </p>

  <h4>Built in</h4>
  <div class="card">
    <div class="bi">
      <label class="check"><input type="checkbox" bind:checked={s.widgets.host} /> <span><strong>Host stats</strong> · CPU, RAM, disk and network of this machine</span></label>
    </div>
    <div class="bi">
      <label class="check"><input type="checkbox" bind:checked={s.widgets.docker} /> <span><strong>Docker</strong> · start, stop and restart containers</span></label>
      <button class="link" onclick={() => goto('docker')}>Settings</button>
    </div>
    <small class="muted">Saved with the Save button below. Pulse is a plugin now: add its widget under Installed.</small>
  </div>

  {#if !data}
    <p class="muted">Loading…</p>
  {:else}
    <h4>Installed</h4>
    {#if !data.installed.length}<p class="muted small">No plugins installed yet. Pick one below.</p>{/if}
    {#each data.installed as p (p.manifest.id)}
      {@const m = p.manifest}
      <div class="card">
        <div class="ph">
          <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={28} /></span>
          <div class="pt">
            <strong>{m.name}</strong>
            {#if p.native}<span class="badge" title="Compiled into CasaDash and reviewed with it: runs at full speed, without the sandbox">Built in</span>{/if}
            <span class="muted small">{m.version} · {p.native ? 'ships with CasaDash' : p.source === 'bundled' ? 'bundled' : 'from URL'}{m.code && !p.native ? ' · runs code in a sandbox' : ''}</span>
            {#if m.description}<div class="muted small">{m.description}</div>{/if}
            {#if updateFor(p)}
              {@const up = updateFor(p)!}
              <button class="btn small primary update" disabled={busy} onclick={() => installEntry(up, true)}>Update to {up.version}</button>
            {/if}
          </div>
        </div>
        {#if p.missing}<p class="err-text small">This plugin is no longer shipped with CasaDash. Remove it.</p>{/if}
        {#each widgetsOf(m.id) as w (w.id)}
          <div class="wrow">
            <input type="checkbox" checked={w.enabled} title="Show on the dashboard" onchange={() => toggle(w)} />
            <span class="wt">{w.title || (w.settings.url as string) || (w.settings.repo as string) || m.name}</span>
            {#if w.private}<span class="muted" title="Only you (logged in) see this widget"><Icon name="lock" /></span>{/if}
            <button class="icon-btn" title="Move up" onclick={() => move(w, -1)}>↑</button>
            <button class="icon-btn" title="Move down" onclick={() => move(w, 1)}>↓</button>
            <button class="icon-btn" title="Edit" onclick={() => editWidget(w)}><Icon name="edit" /></button>
            <button class="icon-btn" title="Remove" onclick={() => removeWidget(w)}><Icon name="trash" /></button>
          </div>
        {/each}
        <div class="row">
          {#if !p.missing}<button class="btn small primary" onclick={() => newWidget(m)}><Icon name="plus" /> Add widget</button>{/if}
          <button class="btn small" onclick={() => (readme = readme === m.id ? null : m.id)}>{readme === m.id ? 'Hide' : 'Read'} README</button>
          <span class="spacer"></span>
          {#if !p.native}<button class="btn small danger" onclick={() => uninstall(p)}><Icon name="trash" /> Remove</button>{/if}
        </div>
        {#if readme === m.id}<div class="readme">{@html markdown(p.readme || '_No README._')}</div>{/if}
      </div>
    {/each}

    {#if data.available.length}
      <h4>Available</h4>
      {#each data.available as p (p.manifest.id)}
        {@const m = p.manifest}
        <div class="card">
          <div class="ph">
            <span class="pi"><AppIcon icon={m.icon ?? ''} name={m.name} size={28} /></span>
            <div class="pt">
              <strong>{m.name}</strong> <span class="muted small">{m.version}</span>
              {#if m.description}<div class="muted small">{m.description}</div>{/if}
              <div class="muted small">Can contact: {hosts(m)}{m.code ? ' · runs code in a sandbox' : ''}</div>
            </div>
          </div>
          <div class="row">
            <button class="btn small primary" disabled={busy} onclick={() => install(m.id)}><Icon name="download" /> Install</button>
            <button class="btn small" onclick={() => (readme = readme === m.id ? null : m.id)}>{readme === m.id ? 'Hide' : 'Read'} README</button>
          </div>
          {#if readme === m.id}<div class="readme">{@html markdown(p.readme || '_No README._')}</div>{/if}
        </div>
      {/each}
    {/if}

    <h4>From the plugins repository</h4>
    {#if catalogErr}
      <p class="muted small">Could not load the list ({catalogErr}). <button class="link" onclick={loadCatalog}>Try again</button></p>
    {:else if !catalog}
      <p class="muted small">Loading…</p>
    {:else if !repoAvailable.length}
      <p class="muted small">All plugins from the repository are installed.</p>
    {/if}
    {#each repoAvailable as c (c.id)}
      <div class="card">
        <div class="ph">
          <span class="pi"><AppIcon icon={c.icon ?? ''} name={c.name} size={28} /></span>
          <div class="pt">
            <strong>{c.name}</strong> <span class="muted small">{c.version} · runs code in a sandbox</span>
            {#if c.description}<div class="muted small">{c.description}</div>{/if}
          </div>
        </div>
        <div class="row">
          <button class="btn small primary" disabled={busy} onclick={() => installEntry(c)}><Icon name="download" /> Install</button>
          {#if c.homepage}<a class="btn small" href={c.homepage} target="_blank" rel="noopener noreferrer">README</a>{/if}
        </div>
      </div>
    {/each}
    <small class="muted"
      >Code plugins from <a href="https://github.com/robogrikis/casadash-plugins" target="_blank" rel="noreferrer">casadash-plugins</a>. CasaDash reads this list from GitHub when you open this tab.</small
    >

    <h4>Install from a URL</h4>
    <div class="row nowrap">
      <input type="url" bind:value={installUrl} placeholder="https://…/manifest.json" />
      <button class="btn" disabled={!installUrl.trim() || busy} onclick={installFromUrl}>Install</button>
    </div>
    <small class="muted">
      Only install plugins you trust. A plugin runs on the CasaDash server and can only contact the hosts it declares, plus addresses
      you type into its settings; it never sees your other secrets. Code plugins run in a sandbox with no files, limited memory and
      time, and the same network rules; their download is checked against the checksum in their manifest. Installing a plugin with
      the same id again updates it.
    </small>
  {/if}
{/if}

<style>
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
    background: var(--accent);
    color: #fff;
    vertical-align: 1px;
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
  .preview {
    margin-top: 10px;
    padding: 10px;
    border-radius: 10px;
    background: var(--input);
  }
  .preview ul {
    margin: 4px 0 0;
    padding-left: 18px;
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
