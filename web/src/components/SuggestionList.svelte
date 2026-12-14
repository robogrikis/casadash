<script lang="ts">
  // Suggested apps (from Docker or a plugin): + opens the tile editor with
  // the link filled in (rename it there), × dismisses a plugin suggestion
  // for good (restore it in the widget's settings).
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  export interface Sug {
    id: string
    name: string
    url: string
    icon?: string
    description?: string
    group?: string
    /** tooltip next to the URL, e.g. where it was found */
    from?: string
    dismiss?: () => void
  }

  let { items, title = 'Detected apps not on the dashboard' }: { items: Sug[]; title?: string } = $props()

  // hide what was just added, without waiting for the next refresh
  const norm = (u: string) => u.toLowerCase().replace(/\/+$/, '')
  let shown = $derived.by(() => {
    const tiles = store.state?.groups.flatMap((g) => g.tiles) ?? []
    const urls = new Set(tiles.map((t) => norm(t.url ?? '')))
    const names = new Set(tiles.map((t) => (t.name ?? '').toLowerCase()))
    return items.filter((s) => !urls.has(norm(s.url)) && !names.has(s.name.toLowerCase()))
  })

  function add(s: Sug) {
    const group = s.group ? store.state?.groups.find((g) => g.name.toLowerCase() === s.group!.toLowerCase()) : undefined
    store.tileEditor = {
      tile: { name: s.name, url: s.url, icon: s.icon ?? '', description: s.description ?? '', newTab: true, ping: true, groupId: group?.id },
    }
  }
</script>

{#if shown.length}
  <section class="sugs">
    <h4><Icon name="sparkle" /> {title}</h4>
    <div class="suglist">
      {#each shown as s (s.id)}
        <span class="sugwrap">
          <button class="sug" onclick={() => add(s)} title="Add as an app: {s.url}{s.from ? ` (${s.from})` : ''}">
            <AppIcon icon={s.icon ?? ''} name={s.name} size={26} />
            <span>{s.name}</span>
            <Icon name="plus" />
          </button>
          {#if s.dismiss}
            <button class="icon-btn dismiss" title="Don't suggest {s.name} again" aria-label="Dismiss {s.name}" onclick={s.dismiss}>×</button>
          {/if}
        </span>
      {/each}
    </div>
  </section>
{/if}

<style>
  h4 {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 4px 0 8px;
    font-size: 13px;
    font-weight: 600;
  }
  h4 :global(svg),
  .sug :global(svg) {
    width: 14px;
    height: 14px;
  }
  .sugs {
    padding: 12px;
    border-radius: 14px;
    background: color-mix(in srgb, var(--accent) 14%, transparent);
    border: 1px solid color-mix(in srgb, var(--accent) 40%, transparent);
  }
  .suglist {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .sugwrap {
    display: inline-flex;
    align-items: center;
  }
  .sug {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px 4px 5px;
    border-radius: 10px;
    border: 1px solid var(--glass-border);
    background: var(--input);
    color: inherit;
    cursor: pointer;
    font-size: 13px;
  }
  .sug:hover {
    background: var(--glass-hover);
  }
  .dismiss {
    width: 24px;
    height: 24px;
    font-size: 16px;
    line-height: 1;
  }
</style>
