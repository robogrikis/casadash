<script lang="ts">
  // Shows the questions from ask() (lib/ask.svelte.ts) in a native modal
  // <dialog>, above any other open dialog.
  import { asker } from '../lib/ask.svelte'

  let q = $derived(asker.q)
  // a short question is its own title; a longer text gets a short one
  let title = $derived(q?.title ?? (q && q.text.length <= 90 ? q.text : 'Are you sure?'))
  let body = $derived(q && !q.title && q.text.length <= 90 ? '' : (q?.text ?? ''))
  let dlg = $state<HTMLDialogElement>()
  let cancel = $state<HTMLButtonElement>()

  $effect(() => {
    if (!q || !dlg) return
    const opener = document.activeElement as HTMLElement | null
    const d = dlg
    if (!d.open) d.showModal()
    cancel?.focus() // a stray Enter never confirms
    return () => {
      if (d.open) d.close()
      queueMicrotask(() => opener?.isConnected && opener.focus())
    }
  })
</script>

{#if q}
  <dialog
    bind:this={dlg}
    class="ask"
    role="alertdialog"
    aria-labelledby="ask-title"
    aria-describedby={body ? 'ask-text' : undefined}
    oncancel={(e) => (e.preventDefault(), asker.answer(false))}
  >
    <h2 id="ask-title">{title}</h2>
    {#if body}<p id="ask-text">{body}</p>{/if}
    <div class="acts">
      <button class="btn" bind:this={cancel} onclick={() => asker.answer(false)}>{q.cancel ?? 'Cancel'}</button>
      <button class="btn" class:primary={!q.danger} class:solid-danger={q.danger} onclick={() => asker.answer(true)}>{q.ok ?? 'OK'}</button>
    </div>
  </dialog>
{/if}

<style>
  .ask {
    width: min(420px, calc(100vw - 32px));
    padding: 20px 22px 18px;
    color: inherit;
    background: var(--glass-strong);
    border: 1px solid var(--glass-border);
    border-radius: 20px;
    backdrop-filter: blur(30px);
    -webkit-backdrop-filter: blur(30px);
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.4);
    animation: pop 0.16s ease;
  }
  .ask::backdrop {
    background: rgba(5, 8, 14, 0.5);
    backdrop-filter: blur(6px);
    -webkit-backdrop-filter: blur(6px);
  }
  h2 {
    margin: 0 0 6px;
    font-size: 17px;
    font-weight: 650;
  }
  p {
    margin: 0;
    color: var(--text-dim);
    white-space: pre-line;
  }
  .acts {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 18px;
  }
  .solid-danger {
    background: var(--crit);
    border-color: var(--crit);
    color: #fff;
  }
  @media (max-width: 480px) {
    .acts {
      flex-direction: column-reverse;
    }
  }
  @keyframes pop {
    from {
      transform: scale(0.96);
      opacity: 0;
    }
  }
</style>
