<script lang="ts">
  import type { Tile } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let { tile, onedit, ondelete }: { tile: Tile; onedit: () => void; ondelete: () => void } = $props()

  let h = $derived(store.health[String(tile.id)])
  let size = $derived(store.state?.settings.appearance.tileSize ?? 'm')
  let showDesc = $derived(store.state?.settings.appearance.descriptions ?? true)
  let iconPx = $derived(size === 's' ? 38 : size === 'l' ? 60 : 48)
  let title = $derived(
    [tile.description, tile.url, h ? (h.up ? `up · ${h.code} · ${h.latencyMs} ms` : `down · ${h.error ?? h.code}`) : '']
      .filter(Boolean)
      .join('\n'),
  )
</script>

{#if store.editing}
  <div class="tile editing size-{size}" {title}>
    <div class="actions">
      <button class="mini" onclick={onedit} aria-label="Edit {tile.name}"><Icon name="edit" /></button>
      <button class="mini danger" onclick={ondelete} aria-label="Delete {tile.name}"><Icon name="trash" /></button>
    </div>
    <AppIcon icon={tile.icon} name={tile.name} size={iconPx} />
    <span class="name">{tile.name}</span>
  </div>
{:else}
  <a class="tile size-{size}" href={tile.url || undefined} target={tile.newTab ? '_blank' : undefined} rel="noopener noreferrer" {title}>
    {#if tile.ping && h}
      <span class="dot status" class:up={h.up} class:down={!h.up}></span>
    {/if}
    <AppIcon icon={tile.icon} name={tile.name} size={iconPx} />
    <span class="name">{tile.name}</span>
    {#if showDesc && tile.description && size !== 's'}
      <span class="desc">{tile.description}</span>
    {/if}
  </a>
{/if}

<style>
  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: flex-start;
    gap: 7px;
    padding: 16px 8px 12px;
    text-decoration: none;
    text-align: center;
    border-radius: var(--radius);
    background: var(--glass);
    border: 1px solid var(--glass-border);
    backdrop-filter: blur(18px) saturate(140%);
    -webkit-backdrop-filter: blur(18px) saturate(140%);
    transition:
      transform 0.15s ease,
      background 0.15s ease,
      box-shadow 0.15s ease;
    min-height: 100%;
    user-select: none;
  }
  a.tile:hover {
    transform: translateY(-3px);
    background: var(--glass-hover);
    box-shadow: var(--shadow);
  }
  a.tile:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .tile.size-s {
    padding: 11px 6px 9px;
    gap: 5px;
  }
  .tile.size-l {
    padding: 22px 10px 16px;
  }
  .name {
    font-weight: 600;
    font-size: 14px;
    line-height: 1.2;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .size-s .name {
    font-size: 12.5px;
  }
  .desc {
    font-size: 12px;
    color: var(--text-dim);
    line-height: 1.25;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .status {
    position: absolute;
    top: 10px;
    right: 10px;
  }
  .editing {
    cursor: grab;
    animation: wiggle 0.35s ease-in-out infinite alternate;
    border-style: dashed;
  }
  .editing:active {
    cursor: grabbing;
  }
  .actions {
    position: absolute;
    top: 6px;
    right: 6px;
    display: flex;
    gap: 4px;
    z-index: 2;
  }
  .mini {
    width: 26px;
    height: 26px;
    display: grid;
    place-items: center;
    border-radius: 8px;
    border: none;
    cursor: pointer;
    background: rgba(0, 0, 0, 0.45);
    color: #fff;
  }
  .mini:hover {
    background: var(--accent);
  }
  .mini.danger:hover {
    background: var(--crit);
  }
  .mini :global(svg) {
    width: 14px;
    height: 14px;
  }
  @keyframes wiggle {
    from {
      transform: rotate(-0.6deg);
    }
    to {
      transform: rotate(0.6deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .editing {
      animation: none;
    }
  }
</style>
