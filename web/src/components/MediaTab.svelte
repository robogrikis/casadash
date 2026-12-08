<script lang="ts">
  // The media library: everything uploaded to CasaDash, where it is used,
  // and buttons to use, add or delete files. Only CasaDash's own uploads
  // folder is shown, never the rest of the server's disk.
  import { onMount } from 'svelte'
  import { api, type Settings, type UploadFile } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'

  let { s = $bindable() }: { s: Settings } = $props()

  let files = $state<UploadFile[] | null>(null)
  let busy = $state(false)
  let upPct = $state<number | null>(null)
  let input = $state<HTMLInputElement>()!

  async function load() {
    try {
      files = await api.get<UploadFile[]>('/api/uploads')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
  }
  onMount(load)

  const total = $derived((files ?? []).reduce((n, f) => n + f.size, 0))
  function size(b: number) {
    return b < 1 << 20 ? `${Math.max(1, Math.round(b / 1024))} KB` : `${(b / (1 << 20)).toFixed(b < 10 << 20 ? 1 : 0)} MB`
  }
  const day = (d: string) => new Date(d).toLocaleDateString()
  const codec = (c?: string) => (c === 'avc1' ? 'H.264' : c === 'hvc1' || c === 'hev1' ? 'HEVC' : c === 'av01' ? 'AV1' : c === 'vp09' ? 'VP9' : c || '')

  // the Settings drawer saves these with its Save button
  function use(f: UploadFile, what: 'wallpaper' | 'fallback' | 'logo') {
    s.appearance[what] = f.url
    if (what === 'logo') s.appearance.brand = true
    store.toast({ wallpaper: 'Set as wallpaper', fallback: 'Set as wallpaper when video is off', logo: 'Set as logo' }[what] + ': press Save to keep it')
  }
  const unsaved = (f: UploadFile) =>
    [s.appearance.wallpaper, s.appearance.fallback, s.appearance.logo].includes(f.url) && !f.usedBy.length ? ['not saved yet'] : []

  async function remove(f: UploadFile) {
    if ([s.appearance.wallpaper, s.appearance.fallback, s.appearance.logo].includes(f.url)) {
      store.toast('This file is selected in Appearance. Choose something else there and save first.', 'err')
      return
    }
    if (!confirm(`Delete ${f.kind === 'video' ? 'this video' : 'this image'} (${size(f.size)})? This can't be undone.`)) return
    busy = true
    try {
      await api.del(`/api/uploads/${encodeURIComponent(f.name)}`)
      store.toast('Deleted')
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
    load()
  }
  async function mute(f: UploadFile) {
    busy = true
    try {
      const r = await api.post<{ changed: boolean; url: string }>(`/api/uploads/${encodeURIComponent(f.name)}/mute`, {})
      if (r.changed) {
        if (s.appearance.wallpaper === f.url) s.appearance.wallpaper = r.url
        store.toast('Sound track removed')
      }
    } catch (e) {
      store.toast((e as Error).message, 'err')
    }
    busy = false
    load()
  }

  function upload(e: Event) {
    const el = e.target as HTMLInputElement
    const f = el.files?.[0]
    el.value = ''
    if (!f) return
    const video = f.type.startsWith('video/')
    if (f.size > (video ? 300 : 10) << 20) {
      store.toast(`File too large (max ${video ? 300 : 10} MB)`, 'err')
      return
    }
    const fd = new FormData()
    fd.append('file', f)
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/upload?kind=wallpaper')
    xhr.setRequestHeader('X-CasaDash', '1')
    xhr.upload.onprogress = (ev) => ev.lengthComputable && (upPct = Math.round((ev.loaded / ev.total) * 100))
    xhr.onloadend = () => {
      upPct = null
      if (xhr.status !== 201) {
        let msg = `Upload failed (${xhr.status})`
        try {
          msg = JSON.parse(xhr.responseText).error || msg
        } catch {}
        store.toast(msg, 'err')
      } else store.toast('Uploaded')
      load()
    }
    upPct = 0
    xhr.send(fd)
  }
</script>

<p class="muted small">
  Everything uploaded to this CasaDash: wallpapers, logos and app icons. Files that are in use can't be deleted; choose something else there
  first. Videos lose their sound track when uploaded, so your computer doesn't list the wallpaper as playing media.
</p>
<div class="row">
  <button class="btn primary" disabled={upPct !== null} onclick={() => input.click()}><Icon name="upload" /> Upload image or video</button>
  <input bind:this={input} type="file" accept="image/*,video/mp4,video/webm,video/quicktime,.mov,.m4v" hidden onchange={upload} />
  <span class="spacer"></span>
  {#if files}<span class="muted small">{files.length} files · {size(total)}</span>{/if}
</div>
{#if upPct !== null}
  <div class="progress"><div style="width:{upPct}%"></div></div>
{/if}

{#if !files}
  <p class="muted">Loading…</p>
{:else if !files.length}
  <p class="muted small">Nothing uploaded yet.</p>
{:else}
  <div class="grid">
    {#each files as f (f.name)}
      {@const used = [...f.usedBy, ...unsaved(f)]}
      <div class="item">
        <a class="thumb" href={f.url} target="_blank" rel="noreferrer" title="Open">
          {#if f.kind === 'video'}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={f.url + '#t=0.1'} preload="metadata" muted playsinline></video>
            <span class="tag"><Icon name="play" /></span>
          {:else}
            <img src={f.url} alt="" loading="lazy" />
          {/if}
        </a>
        <div class="meta small">
          <div>{size(f.size)} · {day(f.modified)}{#if f.video}{codec(f.video.codec) ? ' · ' + codec(f.video.codec) : ''}{/if}</div>
          {#if used.length}<div class="used" title={used.join(', ')}>Used: {used.join(', ')}</div>{:else}<div class="muted">Not used</div>{/if}
          {#if f.video && f.video.codec && (f.video.codec === 'hvc1' || f.video.codec === 'hev1')}
            <div class="warn">HEVC: Firefox and many phones can't play it. Re-encode to H.264 (see Appearance).</div>
          {/if}
        </div>
        <div class="acts">
          {#if f.kind === 'video'}
            <button class="btn small" onclick={() => use(f, 'wallpaper')}>Wallpaper</button>
            {#if f.video?.sound}<button class="btn small" disabled={busy} onclick={() => mute(f)} title="Has a sound track: remove it so it doesn't show as playing media">Remove sound</button>{/if}
          {:else}
            <button class="btn small" onclick={() => use(f, 'wallpaper')}>Wallpaper</button>
            <button class="btn small" onclick={() => use(f, 'fallback')} title="Shown when the video wallpaper is off or can't play">When video is off</button>
            <button class="btn small" onclick={() => use(f, 'logo')}>Logo</button>
          {/if}
          <button class="icon-btn" title="Delete" disabled={busy || f.usedBy.length > 0} onclick={() => remove(f)}><Icon name="trash" /></button>
        </div>
      </div>
    {/each}
  </div>
  <p class="muted small">To use an image as an app icon, open the app's editor and press Browse: your uploads are listed first.</p>
{/if}

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 10px 0;
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: 12.5px;
  }
  .progress {
    height: 4px;
    border-radius: 2px;
    background: var(--input);
    overflow: hidden;
    margin-bottom: 10px;
  }
  .progress div {
    height: 100%;
    background: var(--accent);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 10px;
  }
  .item {
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }
  .thumb {
    position: relative;
    display: block;
    aspect-ratio: 16 / 9;
    background: repeating-conic-gradient(#8882 0 25%, transparent 0 50%) 0 0 / 16px 16px;
  }
  .thumb img,
  .thumb video {
    width: 100%;
    height: 100%;
    object-fit: contain;
    display: block;
  }
  .tag {
    position: absolute;
    left: 6px;
    bottom: 6px;
    display: inline-flex;
    padding: 3px;
    border-radius: 6px;
    background: rgba(0, 0, 0, 0.55);
    color: #fff;
  }
  .tag :global(svg) {
    width: 12px;
    height: 12px;
  }
  .meta {
    padding: 8px 10px 0;
  }
  .used {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .warn {
    color: #d08a1a;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 8px 10px 10px;
    align-items: center;
  }
  .acts .icon-btn {
    margin-left: auto;
    width: 28px;
    height: 28px;
  }
</style>
