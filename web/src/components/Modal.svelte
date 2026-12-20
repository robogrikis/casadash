<script lang="ts">
  import type { Snippet } from 'svelte'
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'

  let {
    title,
    onclose,
    children,
    footer,
    width = 520,
    side = false,
    sheet = false,
    clear = false,
    peek = $bindable(false),
  }: {
    title: string
    onclose: () => void
    children: Snippet
    footer?: Snippet
    width?: number
    side?: boolean
    sheet?: boolean
    /** no tint or blur over the page, and a click beside the panel doesn't
        close it: for settings whose effect on the page should be seen live */
    clear?: boolean
    /** the panel is put away so the whole page shows; a button brings it back */
    peek?: boolean
  } = $props()

  let back = $state<HTMLButtonElement>()
  let panel = $state<HTMLDivElement>()
  let dlg = $state<HTMLDialogElement>()
  let gone = false

  // The browser's own modal dialog: it keeps keyboard focus inside, hides the
  // rest of the page from screen readers, and Escape reaches only the
  // topmost dialog. The page can still be scrolled (no scroll lock).
  $effect(() => {
    const d = dlg!
    const opener = document.activeElement as HTMLElement | null
    d.showModal()
    ;(d.querySelector<HTMLElement>('[autofocus]') ?? panel)?.focus()
    return () => {
      gone = true
      // focus goes back to what opened the dialog
      queueMicrotask(() => opener?.isConnected && !document.querySelector('dialog[open]') && opener.focus())
    }
  })

  // keyboard focus follows the panel: to the "back" button while peeking,
  // and into the panel again afterwards
  let was = false
  $effect(() => {
    const p = peek
    if (p === was) return
    was = p
    tick().then(() => {
      if (p) back?.focus()
      else (panel?.querySelector<HTMLElement>('[data-peek]') ?? panel)?.focus()
    })
  })

  // Escape: first brings a put-away panel back, so nothing is lost by
  // accident, then asks the owner to close
  function oncancel(e: Event) {
    if (!e.cancelable) return // the browser closes it anyway: handled in onclosed
    e.preventDefault()
    if (peek) peek = false
    else onclose()
  }
  // The browser may close the dialog itself (a second Escape with no click in
  // between). Keep it open until the owner removes it: it may ask first.
  function onclosed() {
    if (gone) return
    if (peek) peek = false
    else onclose()
    tick().then(() => !gone && !dlg?.open && dlg?.showModal())
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog
  bind:this={dlg}
  class="modal backdrop"
  class:side
  class:sheet
  class:clear
  class:peek
  aria-label={title}
  {oncancel}
  onclose={onclosed}
  onclick={(e) => !clear && e.target === e.currentTarget && onclose()}
>
  <div class="panel" bind:this={panel} tabindex="-1" style="--w:{width}px" inert={peek}>
    <header>
      <h2>{title}</h2>
      <button class="icon-btn" onclick={onclose} aria-label="Close"><Icon name="x" /></button>
    </header>
    <div class="body">{@render children()}</div>
    {#if footer}<footer>{@render footer()}</footer>{/if}
  </div>
  {#if peek}
    <button class="btn primary back" bind:this={back} onclick={() => (peek = false)}><Icon name="gear" /> Back to {title.toLowerCase()}</button>
  {/if}
</dialog>

<style>
  /* the dialog element itself is the full-screen layer; the browser's own
     ::backdrop stays empty */
  .backdrop {
    position: fixed;
    inset: 0;
    width: auto;
    height: auto;
    max-width: none;
    max-height: none;
    margin: 0;
    border: 0;
    color: inherit;
    overflow: hidden;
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
  .backdrop::backdrop {
    background: transparent;
  }
  /* the page stays as it is: wallpaper, blur and dim are seen live.
     The layer still catches clicks (nothing on the page opens by accident
     while settings are unsaved), but the wheel and touch still scroll it. */
  .clear {
    background: transparent;
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
  .panel:focus {
    outline: none;
  }
  .panel {
    transition:
      transform 0.2s ease,
      opacity 0.2s ease;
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
  .peek .panel {
    transform: translateX(105%);
    opacity: 0;
    pointer-events: none;
  }
  .back {
    position: fixed;
    right: max(16px, env(safe-area-inset-right));
    bottom: max(16px, env(safe-area-inset-bottom));
    box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
    animation: fade 0.15s ease;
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
