<script lang="ts">
  import { api } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Modal from './Modal.svelte'

  let { onclose }: { onclose: () => void } = $props()
  let setup = $derived(store.state?.needsSetup ?? false)
  let pw = $state('')
  let pw2 = $state('')
  let err = $state('')
  let busy = $state(false)

  async function submit(e: Event) {
    e.preventDefault()
    err = ''
    if (setup && pw !== pw2) {
      err = 'Passwords do not match'
      return
    }
    busy = true
    try {
      await api.post(setup ? '/api/auth/setup' : '/api/auth/login', { password: pw })
      await store.load()
      store.toast(setup ? 'Admin password set. Welcome!' : 'Logged in')
      onclose()
    } catch (e) {
      err = (e as Error).message
    }
    busy = false
  }
</script>

<Modal title={setup ? 'Set admin password' : 'Log in'} {onclose} width={400}>
  <form id="login" onsubmit={submit}>
    {#if setup}
      <p class="muted">First run: choose a password. You'll need it to edit the dashboard. Anyone can still view it.</p>
    {/if}
    <label class="field">
      <span>Password</span>
      <!-- svelte-ignore a11y_autofocus -->
      <input type="password" bind:value={pw} autocomplete={setup ? 'new-password' : 'current-password'} minlength={setup ? 8 : undefined} required autofocus />
    </label>
    {#if setup}
      <label class="field">
        <span>Repeat password</span>
        <input type="password" bind:value={pw2} autocomplete="new-password" required />
      </label>
    {/if}
    {#if err}<p class="err-text">{err}</p>{/if}
  </form>
  {#snippet footer()}
    <button class="btn primary" type="submit" form="login" disabled={busy}>{setup ? 'Set password' : 'Log in'}</button>
  {/snippet}
</Modal>
