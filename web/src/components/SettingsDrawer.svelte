<script lang="ts">
  import SearchEngines from './SearchEngines.svelte'
  import { engineProblem } from '../lib/search'
  import { onMount } from 'svelte'
  import { api, type Appearance, type PageLook, type Place, type Settings } from '../lib/api'
  import { diff, effective } from '../lib/look'
  import { device } from '../lib/device.svelte'
  import AppIcon from './AppIcon.svelte'
  import MediaTab from './MediaTab.svelte'
  import { store } from '../lib/store.svelte'
  import { formatDate, formatTime, timeZones } from '../lib/time'
  import { isVideo } from '../lib/wallpaper'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'
  import AboutTab from './AboutTab.svelte'
  import PluginsTab from './PluginsTab.svelte'
  import TokensTab from './TokensTab.svelte'
  import UsersTab from './UsersTab.svelte'
  import HistoryTab from './HistoryTab.svelte'
  import NotifyTab from './NotifyTab.svelte'

  let { onclose }: { onclose: () => void } = $props()

  let s = $state<Settings | null>(null)
  type Tab = 'look' | 'media' | 'widgets' | 'plugins' | 'docker' | 'import' | 'tokens' | 'users' | 'history' | 'notify' | 'account' | 'about'
  // the tabs this user may open, by their group's switches
  const allTabs: [Tab, string][] = [['look', 'Appearance'], ['media', 'Media'], ['widgets', 'Widgets'], ['plugins', 'Plugins'], ['docker', 'Docker'], ['import', 'Import / Backup'], ['tokens', 'API tokens'], ['users', 'Users'], ['history', 'History'], ['notify', 'Notifications'], ['account', 'Account'], ['about', 'About']]
  // may change the dashboard's default look (and its settings); others
  // style only their own pages
  const canDefault = store.can('edit') || store.isAdmin
  // pages whose look this user may change
  const lookPages = $derived((store.state?.pages ?? []).filter((p) => !p.phoneOf && store.editsPage(p)))
  const tabOpen: Record<Tab, () => boolean> = {
    look: () => canDefault || store.can('own_pages'),
    media: () => store.can('edit') || store.isAdmin,
    widgets: () => store.isAdmin,
    plugins: () => store.canEdit || store.can('plugins'),
    docker: () => store.isAdmin,
    import: () => store.isAdmin,
    tokens: () => store.can('tokens'),
    users: () => store.can('users'),
    history: () => store.canEdit || store.isAdmin,
    notify: () => store.isAdmin,
    account: () => true,
    about: () => store.isAdmin,
  }
  const tabs = $derived(allTabs.filter(([k]) => tabOpen[k]()).map(([k, l]): [Tab, string] => [k, k === 'plugins' && !store.can('plugins') ? 'Widgets' : l]))
  // opened from the bell: straight to the right tab
  let tab = $state<Tab>(((t: Tab) => (tabOpen[t]?.() ? t : tabOpen.look() ? 'look' : 'account'))((store.settingsTab as Tab) || 'look'))
  store.settingsTab = ''
  let saving = $state(false)
  // Appearance is judged on the page itself: no tint over it, and on phones
  // (where the drawer covers the page) the drawer can be put away for a look
  let peek = $state(false)
  let wpInput = $state<HTMLInputElement>()!
  let fbInput = $state<HTMLInputElement>()!
  let logoInput = $state<HTMLInputElement>()!
  let testMsg = $state<Record<string, string>>({})
  const zones = timeZones()
  const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone
  let preview = $state(new Date())
  onMount(() => {
    const t = setInterval(() => (preview = new Date()), 1000)
    return () => clearInterval(t)
  })

  function newToken(): string {
    const b = new Uint8Array(24)
    crypto.getRandomValues(b)
    return Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
  }
  let shownToken = $state<Record<number, string>>({})
  function generate(i: number) {
    if (!s) return
    if (s.docker[i].hasToken && !confirm('Replace the saved token? The agent on that host must then be restarted with the new one.')) return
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

  onMount(async () => {
    try {
      // viewers change only their own password: no settings to load
      s = canDefault ? await api.get<Settings>('/api/settings') : ($state.snapshot(store.state!.settings) as Settings)
    } catch (e) {
      store.toast((e as Error).message, 'err')
      onclose()
    }
  })

  // ---- per-page appearance ----
  // which look is edited: 0 = the default for every page, else a page id
  let scope = $state(0)
  type Draft = Appearance & { weather: boolean; search: boolean; host: boolean }
  // a page's settings as shown in the controls (its own on top of the default)
  let draft = $state<Draft | null>(null)
  // each page's own settings, as edited here (saved with Save)
  let looks = $state<Record<number, PageLook>>({})
  const saved = (id: number) => store.state?.pages.find((p) => p.id === id)?.look ?? {}
  const lookOf = (id: number): PageLook => looks[id] ?? saved(id)
  const ownCount = (id: number) => Object.keys(lookOf(id)).length
  // what the controls edit
  let A = $derived<Appearance>(scope && draft ? draft : s!.appearance)
  function defaults(): Draft {
    return { ...$state.snapshot(s!.appearance), weather: true, search: true, host: true } as Draft
  }
  function pickScope(id: number) {
    scope = id
    if (!id || !s) return void (draft = null)
    const l = lookOf(id)
    draft = { ...defaults(), ...effective($state.snapshot(s.appearance) as Appearance, l), weather: l.weather ?? true, search: l.search ?? true, host: l.host ?? true }
    store.showPage = id // show that page behind the drawer
  }
  // no default to change: the Appearance tab starts on the page you have
  // open, if it's yours, else your first page
  $effect(() => {
    if (tab !== 'look' || canDefault || scope || !s) return
    const here = lookPages.find((p) => p.id === store.pageId) ?? lookPages[0]
    if (here) pickScope(here.id)
  })
  // the page's own settings: what differs from the default
  $effect(() => {
    if (scope && draft && s) looks[scope] = diff(defaults() as unknown as Record<string, unknown>, $state.snapshot(draft) as unknown as Record<string, unknown>)
  })
  function resetKey(...keys: string[]) {
    if (!draft) return
    const d = defaults() as unknown as Record<string, unknown>
    for (const k of keys) if (k) (draft as unknown as Record<string, unknown>)[k] = d[k]
  }
  function resetPage() {
    if (scope) pickScope(((looks[scope] = {}), scope))
  }

  // Live preview of appearance while editing.
  $effect(() => {
    if (s && store.state) store.state.settings.appearance = { ...s.appearance }
  })
  $effect(() => {
    for (const [id, l] of Object.entries(looks)) {
      const p = store.state?.pages.find((x) => x.id === +id)
      if (p) p.look = { ...l }
    }
  })

  async function save() {
    if (!s) return
    if (store.isAdmin && s.search.engines) s.search.engines = s.search.engines.filter((e) => e.name.trim() || e.url.trim()) // rows added but left empty
    const engines = store.isAdmin ? (s.search.engines ?? []) : []
    const bad = engines.find((e) => engineProblem(e, engines))
    if (bad) {
      tab = 'look'
      return store.toast(`Search engine ${bad.name || 'without a name'}: ${engineProblem(bad, engines)}`, 'err')
    }
    saving = true
    // pages first: the settings reply reloads nothing
    const before = await api.get<{ pages: { id: number; look?: PageLook }[] }>('/api/state').catch(() => null)
    for (const [id, l] of Object.entries(looks)) {
      const was = before?.pages.find((p) => p.id === +id)?.look ?? {}
      if (JSON.stringify(was) === JSON.stringify(l)) continue
      const ok = await store.run(() => api.put(`/api/pages/${id}`, { name: '', look: l }))
      if (!ok) return void (saving = false)
    }
    if (!canDefault) {
      await store.load()
      store.toast('Saved')
      return void (saving = false)
    }
    const r = await store.run(() => api.put<Settings>('/api/settings', s), 'Settings saved')
    if (r) s = r
    saving = false
  }

  // themes as files: export the default look, or check and apply one
  type ThemeCheck = { name: string; description: string; changes: string[]; imageHosts: string[] }
  let themeFile = $state<unknown>(null)
  let themeInfo = $state<ThemeCheck | null>(null)
  let themeWallpaper = $state(true)
  let themeName = $state('')
  async function exportTheme() {
    const t = await store.run(() => api.get<{ name: string }>('/api/theme?name=' + encodeURIComponent(themeName.trim())))
    if (!t) return
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([JSON.stringify(t, null, 2) + '\n'], { type: 'application/json' }))
    a.download = (t.name || 'casadash-theme').replace(/[^\w .-]+/g, '').trim().replace(/\s+/g, '-').toLowerCase() + '.casadash-theme.json'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }
  async function pickTheme(e: Event) {
    const input = e.target as HTMLInputElement
    const f = input.files?.[0]
    input.value = ''
    if (!f) return
    if (f.size > 64 * 1024) return store.toast('That file is too big for a theme', 'err')
    try {
      themeFile = JSON.parse(await f.text())
    } catch {
      return store.toast("That file isn't a theme (not JSON)", 'err')
    }
    const r = await store.run(() => api.post<ThemeCheck>('/api/theme/check', themeFile))
    if (r) {
      themeInfo = r
      themeWallpaper = r.imageHosts.length === 0
    }
  }
  async function applyTheme() {
    const r = await store.run(() => api.post<Settings>('/api/theme', { theme: themeFile, wallpaper: themeWallpaper }), `Theme applied: ${themeInfo?.name || 'theme'}`)
    if (r) {
      s = r
      themeInfo = null
      themeFile = null
    }
  }

  // weather: find a place by name (the server asks Open-Meteo)
  let placeQ = $state('')
  let places = $state<Place[]>([])
  let placeMsg = $state('')
  async function findPlace() {
    placeMsg = 'Searching…'
    try {
      places = await api.get<Place[]>('/api/weather/places?q=' + encodeURIComponent(placeQ.trim()))
      placeMsg = places.length ? '' : 'No place found. Try the nearest town.'
    } catch (e) {
      placeMsg = (e as Error).message
    }
  }
  function pickPlace(p: Place) {
    if (!s) return
    s.weather = { ...s.weather, enabled: true, place: [p.name, p.region, p.country].filter(Boolean).join(', '), lat: p.lat, lon: p.lon }
    places = []
    placeQ = ''
  }

  // Upload with progress (video wallpapers can be 100+ MB).
  let upPct = $state<number | null>(null)
  let videoErr = $state('')
  type Target = 'wallpaper' | 'fallback' | 'logo'
  const uploadWallpaper = (e: Event) => uploadTo(e, 'wallpaper')
  function uploadTo(e: Event, target: Target) {
    const input = e.target as HTMLInputElement
    const f = input.files?.[0]
    input.value = ''
    if (!f || !s) return
    if (target !== 'wallpaper' && (f.type.startsWith('video/') || isVideo(f.name))) {
      store.toast('Choose an image here', 'err')
      return
    }
    const video = f.type.startsWith('video/') || isVideo(f.name)
    const maxMB = video ? 300 : 10
    if (f.size > maxMB << 20) {
      store.toast(`File too large (max ${maxMB} MB)${video ? ': re-encode it smaller, e.g. 1080p H.264' : ''}`, 'err')
      return
    }
    const fd = new FormData()
    fd.append('file', f)
    const xhr = new XMLHttpRequest()
    xhr.open('POST', target === 'logo' ? '/api/upload' : '/api/upload?kind=wallpaper')
    xhr.setRequestHeader('X-CasaDash', '1')
    xhr.upload.onprogress = (ev) => ev.lengthComputable && (upPct = Math.round((ev.loaded / ev.total) * 100))
    xhr.onload = () => {
      upPct = null
      let data: { url?: string; error?: string } = {}
      try {
        data = JSON.parse(xhr.responseText)
      } catch {}
      if (xhr.status === 201 && data.url && s) {
        videoErr = ''
        if (target === 'logo') s.appearance.logo = data.url
        else A[target] = data.url
      } else store.toast(data.error || `Upload failed (${xhr.status})`, 'err')
    }
    xhr.onerror = () => {
      upPct = null
      store.toast('Upload failed: network error', 'err')
    }
    upPct = 0
    xhr.send(fd)
  }
  function checkVideo(el: HTMLVideoElement) {
    videoErr = ''
    el.onerror = () =>
      (videoErr = "This browser can't play this video, often because it's HEVC/H.265. Re-encode it to an H.264 .mp4 (see \"Using a video as wallpaper\" above).")
  }

  const wallpapers = [
    { name: 'Dusk', css: 'linear-gradient(135deg,#1e3c72,#2a5298 40%,#e96443)' },
    { name: 'Aurora', css: 'linear-gradient(160deg,#0f2027,#203a43 45%,#2c5364 70%,#3ecf8e)' },
    { name: 'Grape', css: 'linear-gradient(135deg,#41295a,#2f0743 50%,#ff6a88)' },
    { name: 'Ocean', css: 'linear-gradient(180deg,#00c6ff,#0072ff 60%,#0b1a3a)' },
    { name: 'Sand', css: 'linear-gradient(135deg,#f6d365,#fda085 60%,#a16b8f)' },
    { name: 'Night', css: 'radial-gradient(ellipse at top,#26304a,#0d1017 70%)' },
  ]
  const accents = ['#4f8cff', '#3ecf8e', '#f5b942', '#ff5d8f', '#a46bff', '#ff7a45', '#22c3e6']

  async function test(kind: 'docker', i = 0) {
    if (!s) return
    const key = kind + i
    testMsg[key] = 'Testing…'
    try {
      const r = await api.post<{ containers: number }>('/api/test/docker', s.docker[i])
      testMsg[key] = `✓ ${r.containers} container(s)`
    } catch (e) {
      testMsg[key] = '✗ ' + (e as Error).message
    }
  }

  // ---- import ----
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
    if (!confirm('Replace ALL groups, apps and settings with this backup?')) return
    let data
    try {
      data = JSON.parse(await f.text())
    } catch {
      store.toast('Not a JSON file', 'err')
      return
    }
    const r = await store.run(() => api.post('/api/import/backup', data), 'Backup restored')
    if (r) s = await api.get<Settings>('/api/settings')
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
    if (!f.type.startsWith('image/') || f.size > 2 << 20) {
      store.toast('Choose an image of at most 2 MB', 'err')
      return
    }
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
    const r = await store.run(() => api.post('/api/auth/password', { current: pwCur, new: pwNew }), 'Password changed')
    if (r) pwCur = pwNew = ''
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
    await store.load()
    onclose()
  }

  function close() {
    store.load() // drop unsaved preview
    onclose()
  }
</script>

{#snippet own(k: string, k2 = '')}
  {#if scope && (k in lookOf(scope) || (!!k2 && k2 in lookOf(scope)))}
    <button class="own" title="This page has its own value. Click to use the default again." onclick={() => resetKey(k, k2)}>own · reset</button>
  {/if}
{/snippet}

<Modal title="Settings" onclose={close} side width={520} clear={tab === 'look'} bind:peek>
  {#if !s}
    <p class="muted">Loading…</p>
  {:else}
    <nav class="tabs">
      {#each tabs as [k, label] (k)}
        <button class:active={tab === k} onclick={(e) => ((tab = k as typeof tab), (e.currentTarget as HTMLElement).scrollIntoView({ block: 'nearest', inline: 'nearest' }))}>{label}</button>
      {/each}
    </nav>

    {#if tab === 'look' && !canDefault && !scope}
      <p class="muted">You can style your own pages here. Make one with <strong>+ My page</strong> in edit mode first.</p>
    {:else if tab === 'look'}
      <div class="scope">
        <label class="field">
          <span>Settings for</span>
          <select value={scope} onchange={(e) => pickScope(+(e.target as HTMLSelectElement).value)}>
            {#if canDefault}<option value={0}>Every page (the default)</option>{/if}
            {#each lookPages as p (p.id)}
              <option value={p.id}>Page “{p.name}”{ownCount(p.id) ? ` · ${ownCount(p.id)} own` : ''}</option>
            {/each}
          </select>
        </label>
        {#if scope}
          <p class="muted small">
            What you change here is only for this page; the rest follows the default, also when you change the default later.
            Time zone and formats, the title, logo, greeting text, search engine and weather place are the same on every page.
            {#if ownCount(scope)}<button class="link" onclick={resetPage}>Reset this page to the default</button>{/if}
          </p>
        {/if}
      </div>
      <h4 class="first">Top of the page</h4>
      <label class="check"><input type="checkbox" bind:checked={A.brand} /> Show logo and title (top left) {@render own('brand')}</label>
      {#if A.brand && !scope}
        <div class="two">
          <label class="field"><span>Title</span><input type="text" bind:value={s.title} placeholder="Leave empty for the logo only" /></label>
          <div class="field">
            <span>Logo</span>
            <div class="row nowrap">
              <span class="logo">{#if A.logo}<AppIcon icon={A.logo} name={s.title} size={28} />{:else}<img src="/favicon.svg" alt="" />{/if}</span>
              <input type="text" bind:value={A.logo} placeholder="CasaDash" title="Icon name like on tiles (e.g. home-assistant, mdi-home) or /uploads/…" />
              <button class="icon-btn" title="Upload a logo" onclick={() => logoInput.click()}><Icon name="upload" /></button>
              <input bind:this={logoInput} type="file" accept="image/*" hidden onchange={(e) => uploadTo(e, 'logo')} />
            </div>
          </div>
        </div>
      {/if}

      <div class="field">
        <span>Wallpaper {@render own('wallpaper', 'fallback')}</span>
        <div class="wps">
          {#each wallpapers as w (w.name)}
            <button class="wp" class:sel={A.wallpaper === w.css} style="background:{w.css}" title={w.name} onclick={() => (A.wallpaper = w.css)}></button>
          {/each}
          <button class="wp upload" onclick={() => wpInput.click()} title="Upload image or video" disabled={upPct !== null}><Icon name="upload" /></button>
          <input bind:this={wpInput} type="file" accept="image/*,video/mp4,video/webm,video/quicktime,.mov,.m4v" hidden onchange={uploadWallpaper} />
        </div>
        {#if upPct !== null}
          <div class="progress"><div style="width:{upPct}%"></div></div>
          <small>Uploading… {upPct}%</small>
        {/if}
        <input type="text" bind:value={A.wallpaper} placeholder="Image or video URL, /uploads/…, or a CSS gradient" />
        <small>Images up to 10 MB, videos up to 300 MB (muted, on a loop).</small>
        <details class="guide">
          <summary>Using a video as wallpaper</summary>
          <ol class="small">
            <li>Make or find a video you like: your own clip, a free one (e.g. Pexels or Pixabay), or a macOS aerial (see below).</li>
            <li>
              Check its format. <strong>H.264 .mp4</strong> or <strong>.webm</strong> plays in every browser. HEVC/H.265 (common for
              iPhone and Mac videos) and very large 4K files often don't, or load slowly. To check:
              <pre>ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,width,height -of csv=p=0 in.mov</pre>
            </li>
            <li>
              If needed, re-encode it to a 1080p H.264 .mp4 without sound (usually a few MB per 10 s):
              <pre>ffmpeg -i in.mov -vf scale=1920:-2 -c:v libx264 -crf 24 -preset slow -an -movflags +faststart wallpaper.mp4</pre>
              Don't have ffmpeg? HandBrake does the same with its "Fast 1080p30" preset (untick audio).
            </li>
            <li>Upload it with the upload button above. If CasaDash can't play it, a warning shows here.</li>
          </ol>
          <p class="muted small">
            <strong>Example: macOS aerials.</strong> Pick one in System Settings → Wallpaper so macOS downloads it, then find the
            <code>.mov</code> files in <code>/Library/Application Support/com.apple.idleassetsd/Customer/</code> (Finder → Go → Go to Folder…).
            They are 4K HEVC, so re-encode them as above. They're Apple's: fine on your own dashboard, but don't publish them.
          </p>
        </details>
      </div>
      {#if isVideo(A.wallpaper)}
        {#key A.wallpaper}
          <!-- hidden probe: reports codecs this browser can't decode -->
          <video class="probe" src={A.wallpaper.trim()} preload="metadata" muted {@attach checkVideo}></video>
        {/key}
        {#if videoErr}<p class="err small">{videoErr}</p>{/if}
        <label class="check"><input type="checkbox" bind:checked={A.videoPaused} /> Don't animate: show the video's first frame as a still {@render own('videoPaused')}</label>
        <label class="check" title="Only this browser; others keep playing it. Applies at once.">
          <input type="checkbox" checked={device.videoOn} onchange={(e) => device.setVideo((e.target as HTMLInputElement).checked)} />
          Play the video on <strong>this device</strong>
        </label>
        <div class="field">
          <span>Wallpaper when the video is off or can't play</span>
          <div class="wps">
            {#each wallpapers as w (w.name)}
              <button class="wp" class:sel={A.fallback === w.css} style="background:{w.css}" title={w.name} onclick={() => (A.fallback = w.css)}></button>
            {/each}
            <button class="wp upload" onclick={() => fbInput.click()} title="Upload an image" disabled={upPct !== null}><Icon name="upload" /></button>
            <input bind:this={fbInput} type="file" accept="image/*" hidden onchange={(e) => uploadTo(e, 'fallback')} />
          </div>
          <input type="text" bind:value={A.fallback} placeholder="Image URL, /uploads/…, a CSS gradient or a colour (#1d2b44); empty = default" />
        </div>
      {/if}
      <label class="field"><span>Background blur: {A.blur}px {@render own('blur')}</span><input type="range" min="0" max="40" bind:value={A.blur} /></label>
      <label class="field"><span>Background dim: {A.dim}% {@render own('dim')}</span><input type="range" min="0" max="90" bind:value={A.dim} /></label>

      <div class="field">
        <span>Accent colour {@render own('accent')}</span>
        <div class="row">
          {#each accents as a (a)}
            <button class="swatch" class:sel={A.accent === a} style="background:{a}" aria-label={a} onclick={() => (A.accent = a)}></button>
          {/each}
          <input type="color" bind:value={A.accent} />
        </div>
      </div>
      <div class="two">
        <label class="field">
          <span>Theme {@render own('theme')}</span>
          <select bind:value={A.theme}><option value="dark">Dark glass</option><option value="light">Light glass</option></select>
        </label>
        <label class="field">
          <span>Tile size {@render own('tileSize')}</span>
          <select bind:value={A.tileSize}><option value="s">Small</option><option value="m">Medium</option><option value="l">Large</option></select>
        </label>
      </div>
      <label class="check"><input type="checkbox" bind:checked={A.descriptions} /> Show descriptions on tiles {@render own('descriptions')}</label>
      {#if !scope}
      <label class="check" title="Each app can change it in its editor">
        <input type="checkbox" bind:checked={s.apps.hideDown} /> New apps hide while they're down
      </label>
      <p class="muted small">
        For new apps, including detected ones and those added by an AI assistant. Only apps with an online status check; edit mode still shows
        them.
      </p>
      <label class="field">
        <span>Tile style (custom CSS for every app tile)</span>
        <textarea class="mono" rows="4" spellcheck="false" maxlength="4000" bind:value={A.tileCss} placeholder={'border-radius: 6px;\n&:hover { transform: scale(1.03) }'}></textarea>
      </label>
      <p class="muted small">
        Plain declarations style each tile; <code>&amp;:hover</code>, <code>&amp; .appicon</code>, <code>&amp; .name</code>, <code>&amp; .desc</code>,
        <code>&amp; .status</code> and <code>&amp;::after</code> reach its parts. An app's own CSS (in its editor) comes on top. No <code>url()</code>,
        <code>@import</code> or <code>position</code>. Not applied in edit mode.
      </p>
      <h4>Themes</h4>
      <p class="muted small">
        A theme file holds the theme, accent, wallpaper (unless it's from your media library), blur, dim, tile size, descriptions and tile
        style. Share it, or keep it to switch back later.
      </p>
      <div class="row themes">
        <input type="text" bind:value={themeName} placeholder="Theme name" maxlength="60" />
        <button class="btn" onclick={exportTheme}><Icon name="download" /> Export</button>
        <label class="btn"><Icon name="upload" /> Apply a theme file…<input type="file" accept=".json,application/json" hidden onchange={pickTheme} /></label>
      </div>
      {#if themeInfo}
        <div class="glass themecheck">
          <strong>{themeInfo.name || 'Theme'}</strong>
          {#if themeInfo.description}<p class="muted small">{themeInfo.description}</p>{/if}
          <p class="small">Changes: {themeInfo.changes.join(', ')}. It replaces the default look for every page; the history can undo it. Unsaved changes in this tab are dropped.</p>
          {#if themeInfo.imageHosts.length}
            <label class="check">
              <input type="checkbox" bind:checked={themeWallpaper} /> Use its wallpaper, an image from {themeInfo.imageHosts.join(', ')}
            </label>
            <p class="muted small">Browsers (visitors' too) would load it straight from that site, which then sees their address.</p>
          {/if}
          <div class="row">
            <button class="btn" onclick={() => (themeInfo = null)}>Cancel</button>
            <button class="btn primary" onclick={applyTheme}>Apply theme</button>
          </div>
        </div>
      {/if}
      {/if}
      <h4>Clock, date and weather</h4>
      <label class="check"><input type="checkbox" bind:checked={A.clock} /> Show clock and date {@render own('clock')}</label>
      {#if A.clock}
        <label class="check"><input type="checkbox" bind:checked={A.showGreeting} /> Show greeting {@render own('showGreeting')}</label>
        {#if scope}
          <!-- greeting text, time zone and formats: the same on every page -->
        {:else}
        {#if A.showGreeting}
          <label class="field"><span>Greeting</span><input type="text" bind:value={A.greeting} placeholder="Defaults to Good morning / afternoon / evening" /></label>
        {/if}
        <div class="two">
          <label class="field">
            <span>Time zone</span>
            <select bind:value={A.timeZone}>
              <option value="">This browser ({browserZone})</option>
              {#each zones as z (z)}<option value={z}>{z.replaceAll('_', ' ')}</option>{/each}
            </select>
          </label>
          <label class="field">
            <span>Time format</span>
            <select bind:value={A.timeFormat}>
              <option value="">Language default</option>
              <option value="24h">24-hour (14:30)</option>
              <option value="12h">12-hour (2:30 PM)</option>
            </select>
          </label>
          <label class="field">
            <span>Date format</span>
            <select bind:value={A.dateFormat}>
              <option value="long">Long (Monday, 8 December)</option>
              <option value="short">Short (Mon, 8 Dec)</option>
              <option value="iso">ISO (2026-12-08)</option>
              <option value="dmy">Day first (08.12.2026)</option>
              <option value="mdy">Month first (12/08/2026)</option>
              <option value="custom">Custom…</option>
              <option value="none">Hide date</option>
            </select>
          </label>
          {#if A.dateFormat === 'custom'}
            <label class="field">
              <span>Pattern</span>
              <input type="text" maxlength="40" bind:value={A.dateCustom} placeholder="dddd, D MMMM YYYY" />
            </label>
          {/if}
        </div>
        <label class="check"><input type="checkbox" bind:checked={A.seconds} /> Show seconds</label>
        {#if A.dateFormat === 'custom'}
          <p class="muted small">Tokens: <code>YYYY</code> <code>YY</code> year · <code>MMMM</code> <code>MMM</code> <code>MM</code> <code>M</code> month · <code>DD</code> <code>D</code> day · <code>dddd</code> <code>ddd</code> weekday · <code>[text]</code> literal.</p>
        {/if}
        <p class="muted small">Preview: <strong>{formatTime(preview, A)}</strong>{A.dateFormat !== 'none' ? ' · ' + formatDate(preview, A) : ''}</p>
        {/if}
      {/if}
      {#if scope && draft}
        <label class="check" title={s.weather.enabled ? '' : 'Turn the weather on for the dashboard first (under Every page)'}>
          <input type="checkbox" bind:checked={draft.weather} disabled={!s.weather.enabled} /> Show weather on this page {@render own('weather')}
        </label>
        <h4>Shown on this page</h4>
        <label class="check" title={s.search.enabled ? '' : 'Turn the search bar on under Every page first'}>
          <input type="checkbox" bind:checked={draft.search} disabled={!s.search.enabled} /> Search bar {@render own('search')}
        </label>
        <label class="check" title={s.widgets.host ? '' : 'Turn host stats on in the Widgets tab first'}>
          <input type="checkbox" bind:checked={draft.host} disabled={!s.widgets.host} /> Host stats widget {@render own('host')}
        </label>
        <p class="muted small">These can only hide what's on for the whole dashboard.</p>
      {:else}
      <label class="check">
        <input type="checkbox" checked={s.weather.enabled} disabled={!s.weather.place} onchange={(e) => (s!.weather.enabled = (e.target as HTMLInputElement).checked)} />
        Show weather{s.weather.place ? ` for ${s.weather.place}` : ' (pick a place first)'}
      </label>
      <div class="field">
        <span>{s.weather.place ? 'Change place' : 'Place for the weather'}</span>
        <form class="row nowrap" onsubmit={(e) => (e.preventDefault(), findPlace())}>
          <input type="search" bind:value={placeQ} placeholder="Town or city" />
          <button class="btn" disabled={placeQ.trim().length < 2}>Find</button>
        </form>
        {#if placeMsg}<small>{placeMsg}</small>{/if}
        {#each places as p (p.lat + ',' + p.lon)}
          <button class="place" onclick={() => pickPlace(p)}>{p.name}<span class="muted small">{[p.region, p.country].filter(Boolean).join(', ')}</span></button>
        {/each}
      </div>
      {#if s.weather.place}
        <div class="two">
          <label class="field">
            <span>Temperature</span>
            <select bind:value={s.weather.units}><option value="celsius">°C</option><option value="fahrenheit">°F</option></select>
          </label>
        </div>
      {/if}
      <p class="muted small">From <a href="https://open-meteo.com" target="_blank" rel="noreferrer">Open-Meteo</a>. Only the place's coordinates are sent.</p>

      {#if store.isAdmin}
        <h4>Search</h4>
        <label class="check"><input type="checkbox" bind:checked={s.search.enabled} /> Show search bar</label>
        {#if s.search.enabled}
          <SearchEngines bind:search={s.search} />
        {/if}
      {/if}
      {/if}
    {:else if tab === 'media'}
      <MediaTab bind:s />
    {:else if tab === 'widgets'}
      <h4>Docker host stats</h4>
      <label class="check"><input type="checkbox" bind:checked={s.widgets.host} /> Show CPU / RAM / disk / network of the machine CasaDash runs on</label>
      <p class="muted small">In Docker, mount the host's <code>/proc</code> at <code>/host/proc</code>.</p>

      <h4>Visitors</h4>
      <label class="check"><input type="checkbox" bind:checked={s.widgets.public} /> Host stats visible without login</label>
      <p class="muted small">
        Visitors see what's marked <em>Visible without login</em>: pages, apps and widgets, with the addresses they link to. Reachable from the
        internet? Hide widgets that show private details, for example server or network stats.
      </p>
    {:else if tab === 'plugins'}
      <PluginsTab bind:s={s!} goto={(t) => (tab = t)} />
    {:else if tab === 'docker'}
      <label class="check"><input type="checkbox" bind:checked={s.widgets.docker} /> Show Docker button in the top bar</label>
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
              <input type="password" bind:value={ep.token} placeholder={ep.hasToken ? 'Saved (leave as is to keep)' : 'Generate one, or paste the agent\'s token'} autocomplete="off" />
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
              Prefer no Docker image? Run <code>bash install.sh --agent</code> on the host instead: it installs the agent as a
              systemd service and prints a token to paste here. The agent controls containers, so only let the CasaDash machine
              reach port 9380 (firewall), keep the token secret, and use one token per host.
            </p>
          </details>
          <div class="row">
            <button class="btn small" onclick={() => test('docker', i)}>Test</button>
            <span class="small">{testMsg['docker' + i] ?? ''}</span>
            <span class="spacer"></span>
            <button class="btn small danger" onclick={() => s!.docker.splice(i, 1)}><Icon name="trash" /> Remove</button>
          </div>
        </div>
      {/each}
      <button class="btn" onclick={() => s!.docker.push({ id: '', name: `Docker ${s!.docker.length + 1}`, url: 'http://', token: '', hostAddr: '', manageUrl: '' })}><Icon name="plus" /> Add Docker host</button>
    {:else if tab === 'import'}
      <h4>Import from homepage (gethomepage.dev)</h4>
      <p class="muted small">Added to the page you have open{store.state?.pages && store.state.pages.length > 1 ? ` (${store.state.pages.find((x) => x.id === store.pageId)?.name ?? 'Home'})` : ''}. Groups with the same name merge.</p>
      <div class="two">
        <label class="btn filebtn"><Icon name="upload" /> services.yaml {services ? '✓' : ''}<input type="file" accept=".yaml,.yml" hidden onchange={(e) => readInto(e, 'services')} /></label>
        <label class="btn filebtn"><Icon name="upload" /> bookmarks.yaml {bookmarks ? '✓' : ''}<input type="file" accept=".yaml,.yml" hidden onchange={(e) => readInto(e, 'bookmarks')} /></label>
      </div>
      <textarea rows="6" bind:value={services} placeholder="…or paste services.yaml here"></textarea>
      <div class="row" style="margin-top:10px"><button class="btn primary" disabled={!services && !bookmarks} onclick={importHomepage}>Import</button></div>

      <h4>Backup</h4>
      <div class="row">
        <a class="btn" href="/api/export" download><Icon name="download" /> Download backup</a>
        <label class="btn"><Icon name="upload" /> Restore…<input type="file" accept=".json" hidden onchange={restore} /></label>
      </div>
      <p class="muted small">Without tokens, passwords or other secrets.</p>

      <h4>Diagnostics</h4>
      <div class="row">
        <a class="btn" href="/api/diagnostics" download><Icon name="download" /> Download diagnostics</a>
      </div>
      <p class="muted small">For bug reports. App names, addresses and keys are replaced by placeholders; check it before you share it.</p>
    {:else if tab === 'tokens'}
      <TokensTab />
    {:else if tab === 'users'}
      <UsersTab />
    {:else if tab === 'history'}
      <!-- an undo may change the appearance: reload, so Save doesn't put the old one back -->
      <HistoryTab
        onchanged={async () => {
          const days = s?.history.days
          s = await api.get<Settings>('/api/settings')
          if (s && days) s.history.days = days
        }}
      />
      {#if store.isAdmin}
      <label class="field">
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
    {:else if tab === 'notify'}
      <NotifyTab bind:n={s.notify} timeFormat={s.appearance.timeFormat} />
    {:else if tab === 'account'}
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
        <label class="field"><span>Current password</span><input type="password" bind:value={pwCur} autocomplete="current-password" /></label>
        <label class="field"><span>New password (8+ characters)</span><input type="password" bind:value={pwNew} autocomplete="new-password" /></label>
        <button class="btn" disabled={!pwCur || pwNew.length < 8} onclick={changePw}>Change password</button>
      {:else}
        <p class="muted small">Your account signs in through single sign-on or the proxy. The owner can give it a password.</p>
      {/if}
      <h4>Session</h4>
      <button class="btn danger" onclick={logout}>Log out</button>
    {:else if tab === 'about'}
      <AboutTab />
    {/if}
  {/if}

  
  {#snippet footer()}
    {#if tab === 'look' && s}
      <button class="btn peekbtn" data-peek title="Put the drawer away to see the whole page" onclick={() => (peek = true)}><Icon name="eye" /> Preview</button>
    {/if}
    {#if tab !== 'import' && tab !== 'tokens' && tab !== 'users' && tab !== 'account' && tab !== 'about'}
      <button class="btn" onclick={close}>Close</button>
      <button class="btn primary" onclick={save} disabled={saving || !s}><Icon name="check" /> Save</button>
    {:else}
      <button class="btn" onclick={close}>Close</button>
    {/if}
  {/snippet}
</Modal>

<style>
  .peekbtn {
    margin-right: auto;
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
    background: var(--surface-2, rgba(127, 127, 127, 0.2));
  }
  .grow {
    flex: 1;
  }
  .mono {
    font-family: ui-monospace, monospace;
    font-size: 12.5px;
    width: 100%;
  }
  .themes {
    flex-wrap: wrap;
    gap: 8px;
  }
  .themes input[type='text'] {
    flex: 1;
    min-width: 140px;
  }
  .themecheck {
    padding: 12px 14px;
    border-radius: 14px;
    margin: 8px 0;
  }
  .themecheck p {
    margin: 6px 0;
  }
  .scope {
    margin: 2px 0 6px;
    padding: 8px 10px 2px;
    border-radius: 10px;
    background: var(--input);
  }
  .scope p {
    margin: 0 0 8px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    color: var(--accent);
    cursor: pointer;
    font: inherit;
  }
  .own {
    margin-left: 6px;
    padding: 1px 7px;
    border-radius: 999px;
    border: 1px solid var(--accent);
    background: none;
    color: var(--accent);
    font-size: 11px;
    cursor: pointer;
    vertical-align: middle;
  }
  h4.first {
    margin-top: 4px;
  }
  .logo {
    flex: none;
    display: inline-flex;
    width: 28px;
    height: 28px;
  }
  .logo img {
    width: 28px;
    height: 28px;
  }
  .nowrap input {
    flex: 1;
    min-width: 0;
  }
  .place {
    display: flex;
    gap: 8px;
    align-items: baseline;
    width: 100%;
    text-align: left;
    padding: 6px 10px;
    margin-top: 4px;
    border-radius: 8px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    color: inherit;
    cursor: pointer;
  }
  .tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-bottom: 18px;
    padding: 4px;
    border-radius: 12px;
    background: var(--input);
  }
  .tabs button {
    flex: 1;
    border: none;
    background: none;
    padding: 6px 8px;
    border-radius: 9px;
    cursor: pointer;
    font-size: 13px;
    white-space: nowrap;
  }
  .tabs button.active {
    background: var(--accent);
    color: #fff;
  }
  /* phones: one row that scrolls sideways, not four rows of tabs */
  @media (max-width: 600px) {
    .tabs {
      flex-wrap: nowrap;
      overflow-x: auto;
      scrollbar-width: none;
    }
    .tabs button {
      flex: 0 0 auto;
    }
  }
  h4 {
    margin: 20px 0 10px;
    font-size: 14px;
  }
  h4:first-child {
    margin-top: 0;
  }
  .small {
    font-size: 12.5px;
  }
  .nowrap {
    flex-wrap: nowrap;
  }
  .progress {
    height: 4px;
    border-radius: 2px;
    background: var(--input);
    overflow: hidden;
    margin-bottom: 4px;
  }
  .progress div {
    height: 100%;
    background: var(--accent);
    transition: width 0.2s;
  }
  .probe {
    display: none;
  }
  .err {
    color: #ff6b6b;
  }
  .nowrap input {
    flex: 1;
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
  .guide li {
    margin: 6px 0;
  }
  .guide pre {
    margin: 6px 0;
    padding: 10px;
    border-radius: 8px;
    background: var(--input);
    font-size: 11.5px;
    overflow-x: auto;
    white-space: pre;
  }
  .two {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0 12px;
  }
  .wps {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }
  .wp {
    width: 58px;
    height: 40px;
    border-radius: 10px;
    border: 2px solid transparent;
    cursor: pointer;
  }
  .wp.sel {
    border-color: #fff;
    outline: 2px solid var(--accent);
  }
  .wp.upload {
    display: grid;
    place-items: center;
    background: var(--input);
    border: 1px dashed var(--glass-border);
  }
  .wp :global(svg),
  .btn :global(svg) {
    width: 15px;
    height: 15px;
  }
  .swatch {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 2px solid transparent;
    cursor: pointer;
  }
  .swatch.sel {
    border-color: #fff;
    outline: 2px solid var(--swatch, transparent);
  }
  input[type='color'] {
    width: 34px;
    height: 28px;
    border: none;
    background: none;
    padding: 0;
    cursor: pointer;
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
  textarea {
    font-family: ui-monospace, monospace;
    font-size: 12px;
  }
  code {
    font-size: 12px;
  }
</style>
