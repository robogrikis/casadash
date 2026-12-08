<script lang="ts">
  // A widget placed inside a group, filling its grid cells.
  import { store } from '../lib/store.svelte'
  import HostWidget from './HostWidget.svelte'
  import Icon from './Icon.svelte'
  import PluginWidget from './PluginWidget.svelte'
  import PulseWidget from './PulseWidget.svelte'

  let { ref, visible, onremove }: { ref: string; visible: boolean; onremove: () => void } = $props()

  let plugin = $derived(ref.startsWith('plugin:') ? store.state?.widgets.find((w) => w.id === ref.slice(7)) : undefined)
</script>

<div class="gw" class:editing={store.editing}>
  {#if !visible}
    <section class="glass widget hidden">
      <p class="muted small">This widget is turned off or was removed. It is only shown while editing.</p>
    </section>
  {:else if ref === 'host'}
    <HostWidget />
  {:else if ref === 'pulse'}
    <PulseWidget />
  {:else if plugin}
    <PluginWidget w={plugin} />
  {/if}
  {#if store.editing}
    <div class="cover" aria-hidden="true"></div>
    <div class="actions">
      <button class="mini" title="Move back to the sidebar" aria-label="Move widget back to the sidebar" onclick={onremove}><Icon name="trash" /></button>
    </div>
  {/if}
</div>

<style>
  .gw {
    position: relative;
    height: 100%;
    min-height: 0;
  }
  .gw > :global(.widget) {
    height: 100%;
    box-sizing: border-box;
    overflow: auto;
  }
  .editing > :global(.widget) {
    border-style: dashed;
  }
  .hidden {
    display: grid;
    place-items: center;
    text-align: center;
  }
  .cover {
    position: absolute;
    inset: 0;
    cursor: grab;
    z-index: 1;
  }
  .actions {
    position: absolute;
    top: 6px;
    right: 6px;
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
    background: var(--crit);
  }
  .mini :global(svg) {
    width: 14px;
    height: 14px;
  }
</style>
