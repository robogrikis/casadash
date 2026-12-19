<script lang="ts">
  import type { Snippet } from 'svelte'
  import Icon from './Icon.svelte'

  let {
    title,
    onclose,
    children,
    footer,
    width = 520,
    side = false,
    sheet = false,
  }: { title: string; onclose: () => void; children: Snippet; footer?: Snippet; width?: number; side?: boolean; sheet?: boolean } = $props()

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') onclose()
  }
</script>

<svelte:window {onkeydown} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="backdrop" class:side class:sheet onclick={(e) => e.target === e.currentTarget && onclose()}>
  <div class="panel" role="dialog" aria-modal="true" aria-label={title} style="--w:{width}px">
    <header>
      <h2>{title}</h2>
      <button class="icon-btn" onclick={onclose} aria-label="Close"><Icon name="x" /></button>
    </header>
    <div class="body">{@render children()}</div>
    {#if footer}<footer>{@render footer()}</footer>{/if}
  </div>
</div>

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 50;
    background: rgba(5, 8, 14, 0.5);
    backdrop-filter: blur(6px);
    -webkit-backdrop-filter: blur(6px);
    display: grid;
    grid-template-columns: minmax(0, 1fr); /* the panel never grows wider than the screen */
    place-items: center;
    padding: max(20px, env(safe-area-inset-top)) max(20px, env(safe-area-inset-right)) max(20px, env(safe-area-inset-bottom))
      max(20px, env(safe-area-inset-left));
    animation: fade 0.15s ease;
  }
  .panel {
    width: min(var(--w), 100%);
    min-width: 0;
    max-height: calc(100vh - 40px);
    max-height: calc(100dvh - 40px); /* phones: the visible height, without the browser bars */
    display: flex;
    flex-direction: column;
    background: var(--glass-strong);
    border: 1px solid var(--glass-border);
    border-radius: 20px;
    backdrop-filter: blur(30px);
    -webkit-backdrop-filter: blur(30px);
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.4);
    animation: pop 0.18s ease;
  }
  .side {
    place-items: stretch end;
    padding: 0;
  }
  .side .panel {
    max-height: 100vh;
    height: 100vh;
    max-height: 100dvh;
    height: 100dvh;
    padding-top: env(safe-area-inset-top);
    padding-bottom: env(safe-area-inset-bottom);
    border-radius: 20px 0 0 20px;
    animation: slide 0.2s ease;
  }
  /* sheet: a drawer from the bottom on phones */
  @media (max-width: 640px) {
    .sheet {
      place-items: end stretch;
      padding: 0;
    }
    .sheet .panel {
      width: 100%;
      max-height: 85vh;
      max-height: 85dvh;
      padding-bottom: env(safe-area-inset-bottom);
      border-radius: 20px 20px 0 0;
      animation: rise 0.2s ease;
    }
  }
  @keyframes rise {
    from {
      transform: translateY(40px);
      opacity: 0;
    }
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 16px 18px 10px 22px;
  }
  h2 {
    margin: 0;
    font-size: 18px;
    font-weight: 650;
  }
  header .icon-btn {
    background: transparent;
    border: none;
    backdrop-filter: none;
  }
  .body {
    flex: 1;
    padding: 6px 22px 18px;
    overflow-y: auto;
    /* never sideways: long names wrap, wide lists scroll in their own box */
    overflow-x: hidden;
    overflow-wrap: anywhere;
  }
  footer {
    display: flex;
    gap: 8px;
    justify-content: flex-end;
    padding: 12px 22px 18px;
    border-top: 1px solid var(--glass-border);
  }
  @keyframes fade {
    from {
      opacity: 0;
    }
  }
  @keyframes pop {
    from {
      transform: scale(0.96);
      opacity: 0;
    }
  }
  @keyframes slide {
    from {
      transform: translateX(40px);
      opacity: 0;
    }
  }
</style>
