<script lang="ts">
  import { api } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import Modal from './Modal.svelte'

  let { onclose }: { onclose: () => void } = $props()
  let setup = $derived(store.state?.needsSetup ?? false)
  let sso = $derived(store.state?.sso ?? '')
  let name = $state('')
  let pw = $state('')
  let pw2 = $state('')
  let err = $state(ssoError())
  let busy = $state(false)
  let tried = $state(false) // a login failed: then say the owner may leave the name empty

  // after a failed single sign-on, CasaDash comes back with ?login_error=...
  function ssoError(): string {
    const code = new URLSearchParams(location.search).get('login_error')
    if (!code) return ''
    history.replaceState(null, '', location.pathname + location.hash)
    const msgs: Record<string, string> = {
      user: "Single sign-on worked, but that account is not a CasaDash user (or is tied to another account). Ask the owner.",
      admin: 'The owner and admins sign in with their name and password here.',
      email: 'Your provider has not verified your email address.',
      denied: 'The sign-in was cancelled at the provider.',
      state: 'That sign-in expired or was started in another browser. Try again.',
      provider: "CasaDash couldn't reach the sign-in provider, or it refused. The password login still works.",
      token: "The provider's answer didn't check out. The owner can find the reason in the log.",
      off: 'Single sign-on is turned off.',
    }
    return msgs[code] ?? 'Single sign-on failed. The password login still works.'
  }

  async function submit(e: Event) {
    e.preventDefault()
    err = ''
    if (setup && pw !== pw2) {
      err = 'Passwords do not match'
      return
    }
    busy = true
    try {
      await api.post(setup ? '/api/auth/setup' : '/api/auth/login', setup ? { password: pw } : { name: name.trim(), password: pw })
      await store.load()
      store.toast(setup ? 'Admin password set. Welcome!' : 'Logged in')
      onclose()
    } catch (e) {
      err = (e as Error).message
      tried = true
    }
    busy = false
  }
</script>

<Modal title={setup ? 'Set admin password' : 'Log in'} {onclose} width={400}>
  <form id="login" onsubmit={submit}>
    {#if setup}
      <p class="muted">First run: choose a password. You'll need it to edit the dashboard. Anyone can still view it.</p>
    {:else}
      <label class="field">
        <span>Name {#if tried && !name}<span class="muted small">(the owner may leave it empty)</span>{/if}</span>
        <input type="text" bind:value={name} autocomplete="username" autocapitalize="off" spellcheck="false" />
      </label>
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
    {#if sso && !setup}
      <div class="or muted small">or</div>
      <a class="btn sso" href="/api/auth/oidc/start">Sign in with {sso}</a>
    {/if}
  </form>
  {#snippet footer()}
    <button class="btn primary" type="submit" form="login" disabled={busy}>{setup ? 'Set password' : 'Log in'}</button>
  {/snippet}
</Modal>

<style>
  .or {
    text-align: center;
    margin: 12px 0 8px;
  }
  .sso {
    display: flex;
    justify-content: center;
    text-decoration: none;
  }
</style>
