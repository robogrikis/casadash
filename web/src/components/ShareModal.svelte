<script lang="ts">
  // Who else sees a page: everyone logged in, groups, or single users.
  // Admins always see every page; visitors only public ones.
  import Modal from './Modal.svelte'
  import Icon from './Icon.svelte'

  let {
    name,
    targets,
    chosen = $bindable(),
    onsave,
    onclose,
  }: { name: string; targets: { id: string; name: string }[]; chosen: string[]; onsave: () => void; onclose: () => void } = $props()

  function toggle(id: string, on: boolean) {
    chosen = on ? [...chosen, id] : chosen.filter((x) => x !== id)
  }
</script>

<Modal title={`Share “${name}”`} {onclose} width={420}>
  <p class="muted small">Pick who else sees this page. They can look and use it, not change it.</p>
  <div class="targets">
    {#each targets as t (t.id)}
      <label class="check"><input type="checkbox" checked={chosen.includes(t.id)} onchange={(e) => toggle(t.id, e.currentTarget.checked)} /> {t.name}</label>
    {/each}
  </div>
  {#snippet footer()}
    <button class="btn" onclick={onclose}>Cancel</button>
    <button class="btn primary" onclick={onsave}><Icon name="check" /> Save</button>
  {/snippet}
</Modal>

<style>
  .targets {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-height: 50vh;
    overflow: auto;
  }
</style>
