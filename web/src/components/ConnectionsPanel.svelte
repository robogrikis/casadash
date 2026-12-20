<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // Connections: services (a Pi-hole, a Sonarr, a GitHub token) whose
  // address and secrets several widgets share. Secrets are write-only: the
  // server sends set ones back masked and keeps them when the mask returns.
  import { api, type ConnKind, type ConnList, type Connection, type PluginField, type PluginWidget, type WidgetRun } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let { conns, widgets, runs = {}, reload }: { conns: ConnList; widgets: PluginWidget[]; runs?: Record<string, WidgetRun>; reload: () => Promise<void> } = $props()

  /** OK, Error (a widget using it failed), Missing secret or Not used */
  function status(c: Connection): { label: string; cls: string; title: string } {
    const k = kindOf(c.kind)
    if ((k?.fields ?? []).some((f) => f.type === 'secret' && f.required && !c.secrets?.[f.key])) return { label: 'Missing secret', cls: 'warn', title: 'A required password or key is not set' }
    if (!c.widgets.length) return { label: 'Not used', cls: '', title: 'No widget uses it' }
    const bad = c.widgets.find((id) => widgets.find((w) => w.id === id)?.enabled && runs[id]?.failsInRow)
    if (bad) return { label: 'Error', cls: 'bad', title: `${widgetName(bad)}: ${runs[bad]?.lastError ?? 'failed'}` }
    if (!c.widgets.some((id) => runs[id])) return { label: 'Not run yet', cls: '', title: 'Its widgets run when someone looks at them' }
    return { label: 'OK', cls: 'ok', title: 'The widgets that use it ran without errors' }
  }

  const MASK = '••••••••'
  type Form = { id: string; name: string; kind: string; url: string; externalUrl: string; tile: number; values: Record<string, unknown>; secrets: Record<string, string> }
  let edit = $state<Form | null>(null)
  let newKind = $state('')
  let result = $state<{ ok: boolean; message: string } | null>(null)
  let busy = $state(false)

  const kindOf = (k: string) => conns.kinds.find((x) => x.kind === k)
  const kindName = (k: string) => kindOf(k)?.name ?? k
  // apps (not widgets) on any page this user sees, for "linked app"
  const apps = $derived(
    (store.state?.groups ?? []).flatMap((g) => {
      const page = store.state?.pages.find((p) => p.id === g.pageId)?.name ?? ''
      return g.tiles.filter((t) => !t.widget && t.url).map((t) => ({ id: t.id, name: t.name, where: page ? `${page} · ${g.name}` : g.name }))
    }),
  )
  const appName = (id?: number) => apps.find((t) => t.id === id)?.name ?? ''
  const widgetName = (id: string) => {
    const w = widgets.find((x) => x.id === id)
    return w ? w.title || w.plugin : id
  }
  const isURL = (k: ConnKind | undefined, f: PluginField) => k?.urlKey === f.key
  const otherFields = (k: ConnKind | undefined) => (k?.fields ?? []).filter((f) => !isURL(k, f))

  function open(c: Connection | null, kind = '') {
    result = null
    if (c) {
      edit = { id: c.id, name: c.name, kind: c.kind, url: c.url ?? '', externalUrl: c.externalUrl ?? '', tile: c.tile ?? 0, values: { ...(c.values ?? {}) }, secrets: { ...(c.secrets ?? {}) } }
      return
    }
    const k = kindOf(kind)
    const values: Record<string, unknown> = {}
    for (const f of otherFields(k)) if (f.type !== 'secret') values[f.key] = f.default ?? (f.type === 'bool' ? false : '')
    edit = { id: '', name: '', kind, url: '', externalUrl: '', tile: 0, values, secrets: {} }
  }
  function body() {
    if (!edit) return {}
    const values: Record<string, unknown> = {}
    const k = kindOf(edit.kind)
    for (const f of otherFields(k)) {
      if (f.type === 'secret') continue
      const v = edit.values[f.key]
      if (v === '' || v === undefined || v === null) continue
      values[f.key] = f.type === 'number' ? Number(v) : v
    }
    return { name: edit.name.trim(), kind: edit.kind, url: edit.url.trim(), externalUrl: edit.externalUrl.trim(), tile: Number(edit.tile) || 0, values, secrets: edit.secrets }
  }
  async function test() {
    if (!edit) return
    result = { ok: true, message: 'Testing…' }
    try {
      result = await api.post<{ ok: boolean; message: string }>('/api/connections/test', { ...body(), id: edit.id })
    } catch (e) {
      result = { ok: false, message: (e as Error).message }
    }
  }
  async function save() {
    if (!edit) return
    const e = edit
    busy = true
    const r = await store.run(() => (e.id ? api.put(`/api/connections/${e.id}`, body()) : api.post('/api/connections', body())), e.id ? 'Connection saved' : 'Connection added')
    busy = false
    if (r) {
      edit = null
      store.widgetRev++
      await reload()
    }
  }
  async function remove(c: Connection) {
    if (!(await ask({ text: `Remove the connection "${c.name}"?`, ok: 'Remove', danger: true }))) return
    busy = true
    const r = await store.run(() => api.del(`/api/connections/${c.id}`), 'Connection removed')
    busy = false
    if (r) await reload()
  }
</script>

{#if edit}
  {@const k = kindOf(edit.kind)}
  <div class="card">
    <strong>{edit.id ? 'Edit' : 'New'} {kindName(edit.kind)} connection</strong>
    <label class="field"><span>Name</span><input type="text" maxlength="60" bind:value={edit.name} placeholder="Made from the address if empty" /></label>
    {#if !k}
      <p class="muted small">No installed plugin uses this kind of connection any more: only the name, the external address and the app can change.</p>
    {/if}
    {#if k?.urlKey}
      {@const f = k.fields.find((x) => x.key === k.urlKey)}
      <label class="field">
        <span>Internal address (what CasaDash calls)</span>
        <input type="url" bind:value={edit.url} placeholder={f?.placeholder || 'http://192.168.1.x'} />
        {#if f?.help}<small>{f.help}</small>{/if}
      </label>
      <label class="field">
        <span>External address (optional)</span>
        <input type="url" bind:value={edit.externalUrl} placeholder="https://service.example.com" />
        <small>What your browser opens: links in widgets that start with the internal address use this one instead. Empty: the linked app’s address, else the internal one.</small>
      </label>
    {/if}
    {#each otherFields(k) as f (f.key)}
      {#if f.type === 'bool'}
        <label class="check"><input type="checkbox" role="switch" bind:checked={edit.values[f.key] as boolean} /> {f.label}</label>
      {:else}
        <label class="field">
          <span>{f.label}{f.required ? '' : ' (optional)'}</span>
          {#if f.type === 'secret'}
            <input type="password" autocomplete="off" bind:value={edit.secrets[f.key]} placeholder={edit.secrets[f.key] === MASK ? 'Saved (leave as is to keep)' : f.placeholder} />
          {:else if f.type === 'select'}
            <select bind:value={edit.values[f.key]}>{#each f.options ?? [] as o (o.value)}<option value={o.value}>{o.label}</option>{/each}</select>
          {:else if f.type === 'number'}
            <input type="number" min={f.min} max={f.max} bind:value={edit.values[f.key]} />
          {:else}
            <input type="text" bind:value={edit.values[f.key]} placeholder={f.placeholder} />
          {/if}
          {#if f.help}<small>{f.help}</small>{/if}
        </label>
      {/if}
    {/each}
    <label class="field">
      <span>Linked app (optional)</span>
      <select bind:value={edit.tile}>
        <option value={0}>None</option>
        {#each apps as t (t.id)}<option value={t.id}>{t.name} ({t.where})</option>{/each}
      </select>
    </label>
    <p class="muted small">Secrets stay on the server: nobody can read them back, not even here. CasaDash calls only the internal address.</p>
    <div class="row">
      {#if k}<button class="btn" onclick={test}>Test</button>{/if}
      <span class="spacer"></span>
      <button class="btn" onclick={() => (edit = null)}>Cancel</button>
      <button class="btn primary" disabled={busy} onclick={save}><Icon name="check" /> {edit.id ? 'Save' : 'Add connection'}</button>
    </div>
    {#if result}<p class="small" class:err-text={!result.ok}>{result.ok && result.message !== 'Testing…' ? '✓ ' : ''}{result.message}</p>{/if}
  </div>
{:else}
  <p class="muted small">
    A connection keeps a service’s address and secrets once, for every widget that uses it: two Pi-hole widgets, one password.
  </p>
  {#each conns.connections as c (c.id)}
    {@const k = kindOf(c.kind)}
    {@const st = status(c)}
    <div class="wrow">
      <span class="pi"><AppIcon icon={k?.icon ?? ''} name={kindName(c.kind)} size={18} /></span>
      <span class="wt" title={c.url}>
        <strong>{c.name}</strong>
        <span class="muted small">· {kindName(c.kind)}{c.url ? ` · ${c.url}` : ''}{c.tile && appName(c.tile) ? ` · app ${appName(c.tile)}` : ''}</span>
        <span class="muted small" title={c.widgets.map(widgetName).join(', ')}>· {c.widgets.length ? `${c.widgets.length} widget${c.widgets.length === 1 ? '' : 's'}` : 'not used'}</span>
      </span>
      <span class="badge {st.cls}" title={st.title}>{st.label}</span>
      <button class="icon-btn" title="Edit" aria-label="Edit" onclick={() => open(c)}><Icon name="edit" /></button>
      <button class="icon-btn" title={c.widgets.length ? `Used by ${c.widgets.map(widgetName).join(', ')}` : 'Remove'} disabled={busy || c.widgets.length > 0} onclick={() => remove(c)}><Icon name="trash" /></button>
    </div>
  {/each}
  {#if conns.kinds.length}
    <div class="row nowrap">
      <select bind:value={newKind}>
        <option value="">Add a connection for…</option>
        {#each conns.kinds as k (k.kind)}<option value={k.kind}>{k.name}</option>{/each}
      </select>
      <button class="btn" disabled={!newKind} onclick={() => open(null, newKind)}><Icon name="plus" /> Add</button>
    </div>
  {:else}
    <p class="muted small">Install a plugin that talks to a service (Pi-hole, Sonarr, …) to add connections.</p>
  {/if}
{/if}

<style>
  .badge {
    flex: none;
    padding: 0 7px;
    border-radius: 999px;
    font-size: 11px;
    line-height: 18px;
    border: 1px solid var(--glass-border);
    white-space: nowrap;
  }
  .badge.ok {
    color: #2e9e5b;
    border-color: currentColor;
  }
  .badge.warn {
    color: #d08a1a;
    border-color: currentColor;
  }
  .badge.bad {
    color: #e5484d;
    border-color: currentColor;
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
  .wrow {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 8px;
    margin-bottom: 4px;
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
  .pi {
    flex: none;
    display: inline-flex;
    width: 18px;
    height: 18px;
  }
  .small {
    font-size: 12px;
  }
  .nowrap {
    flex-wrap: nowrap;
  }
</style>
