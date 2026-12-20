<script lang="ts">
  // The Releases widget's projects: where each one is published, and
  // optionally the version that runs here (typed, or a container's image tag).
  import { onMount } from 'svelte'
  import { api, type ReleaseProject } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let { projects = $bindable() }: { projects: ReleaseProject[] } = $props()

  const providers: { id: ReleaseProject['provider']; label: string; repo: string }[] = [
    { id: 'github', label: 'GitHub', repo: 'owner/name, e.g. jellyfin/jellyfin' },
    { id: 'forgejo', label: 'Forgejo / Gitea / Codeberg', repo: 'owner/name, e.g. forgejo/forgejo' },
    { id: 'dockerhub', label: 'Docker Hub tags', repo: 'image, e.g. nginx or linuxserver/sonarr' },
    { id: 'ghcr', label: 'GHCR tags (ghcr.io)', repo: 'owner/name, e.g. home-assistant/home-assistant' },
  ]
  let more = $state<Record<number, boolean>>({})
  let containers = $state<{ name: string; image: string }[]>([])

  onMount(async () => {
    if (!store.can('containers') && !store.isAdmin) return
    try {
      const eps = await api.get<{ containers: { name: string; image: string }[] }[]>('/api/docker')
      containers = eps.flatMap((e) => e.containers ?? []).sort((a, b) => a.name.localeCompare(b.name))
    } catch {
      /* no Docker hosts: type the name */
    }
  })

  function add() {
    projects = [...projects, { provider: 'github', repo: '' }]
  }
  function remove(i: number) {
    projects = projects.filter((_, j) => j !== i)
  }
  function move(i: number, d: -1 | 1) {
    const j = i + d
    if (j < 0 || j >= projects.length) return
    const l = [...projects]
    ;[l[i], l[j]] = [l[j], l[i]]
    projects = l
  }
  const iconOf = (p: ReleaseProject) => p.icon || (p.repo.split('/').pop() ?? '').toLowerCase()
  const tagOf = (name?: string) => {
    const c = containers.find((c) => c.name === name)
    if (!c) return ''
    const img = c.image.split('@')[0]
    const i = img.lastIndexOf(':')
    return i > img.lastIndexOf('/') ? img.slice(i + 1) : 'latest'
  }
</script>

<div class="proj-ed">
  {#each projects as p, i (i)}
    <div class="prow">
      <span class="ico">{#if p.repo}<AppIcon icon={iconOf(p)} name={p.name || p.repo} size={20} />{/if}</span>
      <div class="inputs">
        <div class="two">
          <select bind:value={p.provider} aria-label="Where it is published">
            {#each providers as pr (pr.id)}<option value={pr.id}>{pr.label}</option>{/each}
          </select>
          <input type="text" bind:value={p.repo} placeholder={providers.find((x) => x.id === p.provider)?.repo} aria-label="Repository or image" />
        </div>
        {#if p.provider === 'forgejo'}
          <input type="url" bind:value={p.base} placeholder="Server (default https://codeberg.org; your own Forgejo or Gitea works too)" aria-label="Server" />
        {/if}
        <div class="two">
          <input type="text" maxlength="60" bind:value={p.name} placeholder="Name (optional)" aria-label="Name" />
          <input type="text" maxlength="60" bind:value={p.installed} placeholder="Version that runs here (optional)" aria-label="Installed version" />
        </div>
        {#if more[i]}
          <input type="text" list="rel-containers" bind:value={p.container} placeholder="Container (optional): its image tag is the version that runs here" aria-label="Container" />
          {#if p.container && tagOf(p.container)}<small>Its image tag now: <code>{tagOf(p.container)}</code>{tagOf(p.container) === 'latest' ? ' (not a version: the typed one is used, if any)' : ''}</small>{/if}
          <div class="two">
            <input type="text" maxlength="200" bind:value={p.filter} placeholder="Version filter (optional), e.g. ^v2\." aria-label="Version filter" />
            <input type="text" bind:value={p.icon} placeholder="Icon (optional): jellyfin, mdi-home, /uploads/…" aria-label="Icon" />
          </div>
          <label class="check small"><input type="checkbox" role="switch" bind:checked={p.pre} /> Include pre-releases (beta, rc, …)</label>
        {:else}
          <button class="link small" onclick={() => (more[i] = true)}>More: container, version filter, icon, pre-releases</button>
        {/if}
      </div>
      <div class="btns">
        <button class="icon-btn" title="Move up" aria-label="Move up" onclick={() => move(i, -1)} disabled={i === 0}>↑</button>
        <button class="icon-btn" title="Move down" aria-label="Move down" onclick={() => move(i, 1)} disabled={i === projects.length - 1}>↓</button>
        <button class="icon-btn" title="Remove" aria-label="Remove project" onclick={() => remove(i)}><Icon name="trash" /></button>
      </div>
    </div>
  {/each}
  <datalist id="rel-containers">
    {#each containers as c (c.name)}<option value={c.name}>{c.image}</option>{/each}
  </datalist>
  <button class="btn small" onclick={add}><Icon name="plus" /> Add project</button>
  <small>
    You can also paste an address, like https://github.com/owner/name or https://hub.docker.com/_/nginx. "New" means newer than what you marked as viewed, or
    than the version that runs here when you give one. Container images show their highest version tag (plain numbers first; a filter picks variants like
    <code>-alpine$</code>).
  </small>
</div>

<style>
  .proj-ed {
    display: flex;
    flex-direction: column;
    gap: 8px;
    align-items: flex-start;
  }
  .prow {
    display: flex;
    gap: 8px;
    width: 100%;
    padding: 8px;
    border-radius: 10px;
    background: var(--input);
  }
  .ico {
    flex: none;
    width: 22px;
    padding-top: 6px;
  }
  .inputs {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .inputs input,
  .inputs select {
    width: 100%;
    min-width: 0;
  }
  .two {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: 4px;
  }
  .btns {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .link {
    align-self: flex-start;
  }
</style>
