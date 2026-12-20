<script lang="ts">
  import { api, type Tile } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import IconPicker from './IconPicker.svelte'
  import Modal from './Modal.svelte'

  let { tile, groupId, onclose }: { tile: Partial<Tile>; groupId?: number; onclose: () => void } = $props()

  // groups of the page being shown first, then the others (named with their page)
  const pages = store.state?.pages ?? []
  const pageName = new Map(pages.map((p) => [p.id, p.name]))
  const groups = [...(store.state?.groups ?? [])]
    .sort((a, b) => Number(b.pageId === store.pageId) - Number(a.pageId === store.pageId))
    .map((g) => ({ ...g, label: g.pageId === store.pageId || pages.length < 2 ? g.name : `${pageName.get(g.pageId)} · ${g.name}` }))
  // svelte-ignore state_referenced_locally
  let form = $state({
    name: tile.name ?? '',
    url: tile.url ?? '',
    icon: tile.icon ?? '',
    description: tile.description ?? '',
    statusUrl: tile.statusUrl ?? '',
    newTab: tile.newTab ?? true,
    ping: tile.ping ?? true,
    // new apps (also detected ones) start with the default from Settings
    hideDown: tile.hideDown ?? (tile.id ? false : (store.state?.settings.apps?.hideDown ?? false)),
    visible: !(tile.private ?? false),
    groupId: tile.groupId ?? groupId ?? groups[0]?.id ?? 0,
    size: tile.size || '1x1',
    css: tile.css ?? '',
  })
  // svelte-ignore state_referenced_locally
  let cssOpen = $state(!!tile.css)
  const sizes = [
    ['1x1', 'Small (1×1)'],
    ['2x1', 'Wide (2×1)'],
    ['1x2', 'Tall (1×2)'],
    ['2x2', 'Large (2×2)'],
  ]
  let newGroup = $state('')
  let saving = $state(false)
  // svelte-ignore state_referenced_locally
  let isNew = !tile.id

  // Guess an icon from the name for new tiles, until the user picks one.
  // svelte-ignore state_referenced_locally
  let iconTouched = !!tile.icon
  $effect(() => {
    if (isNew && !iconTouched && form.name) {
      form.icon = form.name.toLowerCase().replace(/\s*\(.*\)$/, '').trim().replace(/\s+/g, '-')
    }
  })

  async function save(e: Event) {
    e.preventDefault()
    saving = true
    let gid = form.groupId
    if (!gid || newGroup.trim()) {
      const name = newGroup.trim() || 'Apps'
      const g = await store.run(() => api.post<{ id: number }>('/api/groups', { name, pageId: store.pageId }))
      if (!g) {
        saving = false
        return
      }
      gid = g.id
    }
    const { visible, ...rest } = form
    const body = { ...rest, groupId: gid, private: !visible }
    const ok = isNew
      ? await store.run(() => api.post('/api/tiles', body), `Added ${form.name}`)
      : await store.run(() => api.put(`/api/tiles/${tile.id}`, body), 'Saved')
    saving = false
    if (ok) {
      onclose()
      setTimeout(() => store.loadHealth(), 2500)
    }
  }
</script>

<Modal title={isNew ? 'Add app' : `Edit ${tile.name}`} {onclose} width={560}>
  <form id="tile-form" onsubmit={save}>
    <label class="field">
      <span>Name</span>
      <!-- svelte-ignore a11y_autofocus -->
      <input type="text" bind:value={form.name} required autofocus />
    </label>
    <label class="field">
      <span>URL</span>
      <input type="url" bind:value={form.url} placeholder="https://jellyfin.example.lan" />
    </label>
    <div class="field">
      <span>Icon</span>
      <div oninput={() => (iconTouched = true)} onclick={() => (iconTouched = true)} role="presentation">
        <IconPicker bind:value={form.icon} name={form.name} />
      </div>
    </div>
    <label class="field">
      <span>Description</span>
      <input type="text" bind:value={form.description} placeholder="Optional" />
    </label>
    <div class="two">
      <label class="field">
        <span>Group</span>
        <select bind:value={form.groupId}>
          {#each groups as g (g.id)}<option value={g.id}>{g.label}</option>{/each}
          {#if !groups.length}<option value={0}>(new group)</option>{/if}
        </select>
      </label>
      <label class="field">
        <span>…or new group</span>
        <input type="text" bind:value={newGroup} placeholder="Name" />
      </label>
    </div>
    <label class="field">
      <span>Size</span>
      <select bind:value={form.size}>
        {#each sizes as [v, label] (v)}<option value={v}>{label}</option>{/each}
        {#if !sizes.some(([v]) => v === form.size)}<option value={form.size}>{form.size.replace('x', '×')}</option>{/if}
      </select>
    </label>
    <label class="check"><input type="checkbox" role="switch" bind:checked={form.newTab} /> Open in new tab</label>
    <label class="check"><input type="checkbox" role="switch" bind:checked={form.ping} /> Show online status</label>
    {#if form.ping}
      <label class="field">
        <span>Health check address <span class="muted">(optional)</span></span>
        <input type="url" bind:value={form.statusUrl} placeholder="Empty: check the link above" />
      </label>
      <p class="muted small hint">
        Checked instead of the link, for example <code>http://192.168.1.x:8080/health</code> when the link is a public address behind a login. Only
        people who can edit this app see it.
      </p>
    {/if}
    <label class="check" title="Off: private. Visitors and users who can’t edit the dashboard don’t see it; on your own page, only you do.">
      <input type="checkbox" role="switch" bind:checked={form.visible} /> Visible to everyone who sees the page
    </label>
    {#if form.ping}
      <label class="check" title="For things that are often off, such as a console or a laptop">
        <input type="checkbox" role="switch" bind:checked={form.hideDown} /> Hide while it's down
      </label>
      <p class="muted small hint">
        Hidden from the dashboard after 2 failed checks, back on the first good one. Edit mode and search still show it. The check runs from the
        CasaDash server, so turn this on only if the server can reach the app.
      </p>
    {/if}
    <details class="css" bind:open={cssOpen}>
      <summary>Custom CSS</summary>
      <textarea
        rows="5"
        spellcheck="false"
        maxlength="4000"
        bind:value={form.css}
        placeholder={'background: linear-gradient(135deg, #1d2b3a, #2c4058);\n&:hover { transform: scale(1.04) }\n& .name { font-weight: 700 }'}
      ></textarea>
      <p class="muted small hint">
        Styles only this tile, outside edit mode. Plain declarations style the tile itself; or use <code>&amp;:hover</code>,
        <code>&amp;::after</code>, <code>&amp; .appicon</code>, <code>&amp; .name</code>, <code>&amp; .desc</code> or <code>&amp; .status</code>. No
        <code>url()</code>, <code>@import</code> or <code>position</code>: a tile can't load files or cover the page.
      </p>
    </details>
  </form>
  {#snippet footer()}
    <button class="btn" type="button" onclick={onclose}>Cancel</button>
    <button class="btn primary" type="submit" form="tile-form" disabled={saving}>{isNew ? 'Add' : 'Save'}</button>
  {/snippet}
</Modal>

<style>
  .css summary {
    cursor: pointer;
    font-size: 13px;
    margin: 4px 0 6px;
  }
  .css textarea {
    width: 100%;
    font-family: ui-monospace, monospace;
    font-size: 12.5px;
  }
  .two {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
  }
</style>
