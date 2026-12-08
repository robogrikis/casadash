<script lang="ts">
  import { api, type UploadFile } from '../lib/api'
  import { dayText } from '../lib/util'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let { value = $bindable(''), name = '' }: { value: string; name?: string } = $props()

  type Entry = { n: string; b: string; a?: string[] }
  let all = $state<Entry[] | null>(null)
  let loading = $state(false)
  let query = $state('')
  let results = $state<Entry[]>([])
  let open = $state(false)
  let fileInput = $state<HTMLInputElement>()!

  async function ensure() {
    if (all || loading) return
    loading = true
    try {
      all = await api.get<Entry[]>('/api/icons')
    } catch (e) {
      store.toast('Icon list unavailable: ' + (e as Error).message, 'err')
      all = []
    }
    loading = false
    search()
  }

  function search() {
    if (!all) return
    const q = (query || name).toLowerCase().trim().replace(/\s*\(.*\)$/, '')
    if (!q) {
      results = all.slice(0, 48)
      return
    }
    const words = q.split(/\s+/)
    const scored: [number, Entry][] = []
    for (const e of all) {
      const hay = [e.n, ...(e.a ?? [])].join(' ').toLowerCase()
      if (!words.every((w) => hay.includes(w))) continue
      const score = e.n === q.replace(/\s+/g, '-') ? 0 : e.n.startsWith(words[0]) ? 1 : 2
      scored.push([score, e])
    }
    scored.sort((a, b) => a[0] - b[0] || a[1].n.length - b[1].n.length)
    results = scored.slice(0, 48).map((s) => s[1])
  }

  // images uploaded earlier (Settings → Media), to reuse
  let uploads = $state<UploadFile[]>([])
  async function loadUploads() {
    try {
      uploads = (await api.get<UploadFile[]>('/api/uploads')).filter((f) => f.kind === 'image')
    } catch {
      uploads = []
    }
  }

  function toggle() {
    open = !open
    if (open) {
      query = ''
      ensure().then(search)
      loadUploads()
    }
  }

  async function upload(e: Event) {
    const f = (e.target as HTMLInputElement).files?.[0]
    if (!f) return
    const fd = new FormData()
    fd.append('file', f)
    try {
      const r = await api.post<{ url: string }>('/api/upload', fd)
      value = r.url
      open = false
    } catch (err) {
      store.toast((err as Error).message, 'err')
    }
  }
</script>

<div class="picker">
  <div class="row">
    <button type="button" class="preview" onclick={toggle} aria-label="Choose icon">
      <AppIcon icon={value} name={name || '?'} size={44} direct />
    </button>
    <input type="text" bind:value placeholder="jellyfin · mdi-floppy · si-github · https://…" />
    <button type="button" class="btn small" onclick={toggle}><Icon name="search" /> Browse</button>
    <button type="button" class="btn small" onclick={() => fileInput.click()}><Icon name="upload" /></button>
    <input bind:this={fileInput} type="file" accept="image/*" hidden onchange={upload} />
  </div>
  {#if open}
    <div class="drop">
      {#if uploads.length && !query}
        <div class="muted small">Your uploads</div>
        <div class="grid">
          {#each uploads.slice(0, 24) as f (f.name)}
            <button
              type="button"
              class="cell"
              class:sel={value === f.url}
              title="Uploaded {dayText(f.modified)}"
              onclick={() => {
                value = f.url
                open = false
              }}
            >
              <AppIcon icon={f.url} name="" size={34} />
            </button>
          {/each}
        </div>
      {/if}
      <input type="search" placeholder="Search {all?.length ?? ''} dashboard icons…" bind:value={query} oninput={search} />
      {#if loading}
        <p class="muted">Loading icons…</p>
      {:else}
        <div class="grid">
          {#each results as r (r.n)}
            <button
              type="button"
              class="cell"
              class:sel={value === r.n}
              title={r.n}
              onclick={() => {
                value = r.n
                open = false
              }}
            >
              <AppIcon icon={r.n} name={r.n} size={34} direct />
              <span>{r.n}</span>
            </button>
          {:else}
            <p class="muted">No match. You can also type <code>mdi-name</code> (Material icons) or paste an image URL.</p>
          {/each}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .preview {
    border: 1px solid var(--glass-border);
    background: var(--input);
    border-radius: 12px;
    padding: 4px;
    cursor: pointer;
    flex: none;
  }
  .row input[type='text'] {
    flex: 1;
    min-width: 0;
  }
  .row :global(svg) {
    width: 15px;
    height: 15px;
  }
  .drop {
    margin-top: 10px;
    padding: 10px;
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    background: var(--input);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(78px, 1fr));
    gap: 6px;
    margin-top: 10px;
    max-height: 250px;
    overflow-y: auto;
  }
  .cell {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    padding: 8px 4px;
    border: 1px solid transparent;
    border-radius: 10px;
    background: none;
    cursor: pointer;
    font-size: 11px;
  }
  .cell span {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-dim);
  }
  .cell:hover,
  .cell.sel {
    background: var(--glass-hover);
    border-color: var(--accent);
  }
</style>
