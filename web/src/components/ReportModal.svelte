<script lang="ts">
  // "Something wrong?": a short message to the admin's bell. The server adds
  // the last log lines with addresses and secrets hidden, and allows a few
  // reports an hour.
  import { api } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Modal from './Modal.svelte'
  import Icon from './Icon.svelte'

  let { page, onclose }: { page: string; onclose: () => void } = $props()
  const MAX = 1000
  let text = $state('')
  let busy = $state(false)

  async function send() {
    busy = true
    const r = await store.run(() => api.post('/api/report', { message: text.trim(), page }), 'Sent to the admin. Thank you!')
    busy = false
    if (r) onclose()
  }
</script>

<Modal title="Report a problem" {onclose} width={460}>
  <p class="muted small">Tell the admin what went wrong, for example which app or widget. CasaDash adds its recent log lines, with addresses and passwords hidden.</p>
  <label class="field">
    <span>What happened?</span>
    <!-- svelte-ignore a11y_autofocus -->
    <textarea rows="5" maxlength={MAX} bind:value={text} autofocus placeholder="e.g. The weather widget on the Home page stays empty"></textarea>
  </label>
  <small class="muted">{text.length} / {MAX}</small>
  {#snippet footer()}
    <button class="btn" onclick={onclose}>Cancel</button>
    <button class="btn primary" disabled={busy || !text.trim()} onclick={send}><Icon name="flag" /> Send</button>
  {/snippet}
</Modal>

<style>
  textarea {
    width: 100%;
  }
</style>
