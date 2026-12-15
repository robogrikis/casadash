<script lang="ts">
  import type { Tile } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  let {
    tile,
    onedit,
    ondelete,
    cells = [1, 1],
    layout = '',
  }: { tile: Tile; onedit: () => void; ondelete: () => void; cells?: [number, number]; layout?: '' | 'list' | 'compact' } = $props()

  // 2x1 and wider: icon beside the text. Two rows or more: a bigger icon.
  // A group shown as a list: one row per app; compact: small icon, name.
  let row = $derived(layout === 'list')
  let chip = $derived(layout === 'compact')
  let wide = $derived(row || (!chip && cells[0] >= 2 && cells[1] === 1))
  let big = $derived(!layout && cells[1] >= 2 && cells[0] >= 2)

  let h = $derived(store.health[String(tile.id)])
  // this page's look (a page can have its own tile size and descriptions)
  let look = $derived(store.look ?? store.state?.settings.appearance)
  let size = $derived(look?.tileSize ?? 'm')
  let showDesc = $derived(!chip && (look?.descriptions ?? true))
  let iconPx = $derived(chip ? (size === 's' ? 24 : size === 'l' ? 36 : 30) : row ? (size === 's' ? 26 : size === 'l' ? 40 : 32) : (size === 's' ? 38 : size === 'l' ? 60 : 48) * (big ? 1.5 : 1))
  let title = $derived(
    [tile.description, tile.url, h ? (h.up ? `up · ${h.code} · ${h.latencyMs} ms` : `down · ${h.error ?? h.code}`) : '']
      .filter(Boolean)
      .join('\n'),
  )
</script>

{#if store.editHere}
  <div class="tile editing size-{size}" class:wide class:big class:row class:chip {title}>
    <div class="actions">
      <button class="mini" onclick={onedit} aria-label="Edit {tile.name}"><Icon name="edit" /></button>
      <button class="mini danger" onclick={ondelete} aria-label="Delete {tile.name}"><Icon name="trash" /></button>
    </div>
    <AppIcon icon={tile.icon} name={tile.name} size={iconPx} />
    <span class="text"><span class="name">{tile.name}</span></span>
  </div>
{:else}
  <a class="tile size-{size}" data-tile={tile.id} class:wide class:big class:row class:chip href={tile.url || undefined} target={tile.newTab ? '_blank' : undefined} rel="noopener noreferrer" {title}>
    {#if tile.ping && h}
      <span class="dot status" class:up={h.up} class:down={!h.up}></span>
    {/if}
    <AppIcon icon={tile.icon} name={tile.name} size={iconPx} />
    <span class="text">
      <span class="name">{tile.name}</span>
      {#if showDesc && tile.description && (size !== 's' || wide || big)}
        <!-- rows: the description on one line next to the name -->
        <span class="desc">{tile.description}</span>
      {/if}
    </span>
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
    height: 100%;
    box-sizing: border-box;
    overflow: hidden;
    user-select: none;
  }
  .text {
    display: flex;
    flex-direction: column;
    align-items: inherit;
    gap: 4px;
    min-width: 0;
    max-width: 100%;
  }
  .tile.wide {
    flex-direction: row;
    justify-content: flex-start;
    align-items: center;
    text-align: left;
    gap: 14px;
    padding: 12px 16px;
  }
  .tile.wide .text {
    align-items: flex-start;
  }
  .tile.big {
    justify-content: center;
  }
  /* list: one row per app */
  .tile.row {
    padding: 6px 12px;
    gap: 12px;
    border-radius: 12px;
  }
  .tile.row .text {
    flex: 1;
    flex-direction: row;
    align-items: baseline;
    gap: 10px;
    min-width: 0;
  }
  .tile.row .name {
    flex: none;
    max-width: 60%;
  }
  .tile.row .desc {
    display: block;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .tile.row .status {
    position: static;
    margin-left: auto;
    order: 3;
    flex: none;
  }
  .tile.row.editing .actions {
    top: 50%;
    transform: translateY(-50%);
  }
  /* compact: small icon, name under it */
  .tile.chip {
    padding: 8px 4px 6px;
    gap: 4px;
    justify-content: center;
    border-radius: 12px;
  }
  .tile.chip .name {
    font-size: 12px;
    font-weight: 500;
  }
  .tile.chip .status {
    top: 6px;
    right: 6px;
  }
  .tile.chip.editing .actions {
    top: 2px;
    right: 2px;
    transform: scale(0.85);
  }
  .tile.big .name {
    font-size: 16px;
  }
  .tile.big .desc {
    -webkit-line-clamp: 4;
    line-clamp: 4;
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
  /* phones: the whole name on up to two lines instead of "Home-assi…" */
  @media (max-width: 600px) {
    .tile:not(.wide) {
      padding-inline: 4px;
    }
    .name {
      white-space: normal;
      overflow-wrap: break-word;
      hyphens: auto;
      display: -webkit-box;
      -webkit-line-clamp: 2;
      line-clamp: 2;
      -webkit-box-orient: vertical;
      font-size: 12.5px;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .editing {
      animation: none;
    }
  }
</style>
