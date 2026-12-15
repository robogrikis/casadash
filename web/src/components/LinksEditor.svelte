<script lang="ts">
  // The Links widget's list: name, address and an optional icon per link.
  import AppIcon from './AppIcon.svelte'
  import Icon from './Icon.svelte'

  type Link = { name: string; url: string; icon?: string }
  let { links = $bindable() }: { links: Link[] } = $props()

  function add() {
    links = [...links, { name: '', url: 'https://', icon: '' }]
  }
  function remove(i: number) {
    links = links.filter((_, j) => j !== i)
  }
  function move(i: number, d: -1 | 1) {
    const j = i + d
    if (j < 0 || j >= links.length) return
    const l = [...links]
    ;[l[i], l[j]] = [l[j], l[i]]
    links = l
  }
  const bad = (u: string) => !!u && u !== 'https://' && !/^https?:\/\/[^\s/]+/i.test(u.trim())
</script>

<div class="links-ed">
  {#each links as l, i (i)}
    <div class="lrow">
      <span class="ico">{#if l.icon || l.name}<AppIcon icon={l.icon ?? ''} name={l.name || l.url} size={20} />{/if}</span>
      <div class="inputs">
        <input type="text" maxlength="80" bind:value={l.name} placeholder="Name" aria-label="Link name" />
        <input type="url" bind:value={l.url} placeholder="https://…" aria-label="Link address" class:bad={bad(l.url)} />
        <input type="text" bind:value={l.icon} placeholder="Icon (optional): home-assistant, mdi-home, /uploads/…" aria-label="Link icon" />
      </div>
      <div class="btns">
        <button class="icon-btn" title="Move up" aria-label="Move up" onclick={() => move(i, -1)} disabled={i === 0}>↑</button>
        <button class="icon-btn" title="Move down" aria-label="Move down" onclick={() => move(i, 1)} disabled={i === links.length - 1}>↓</button>
        <button class="icon-btn" title="Remove" aria-label="Remove link" onclick={() => remove(i)}><Icon name="trash" /></button>
      </div>
    </div>
  {/each}
  <button class="btn small" onclick={add}><Icon name="plus" /> Add link</button>
  <small>Addresses must start with http:// or https://. Icons work like on app tiles; without one, the first letter shows.</small>
</div>

<style>
  .links-ed {
    display: flex;
    flex-direction: column;
    gap: 8px;
    align-items: flex-start;
  }
  .lrow {
    display: flex;
    gap: 8px;
    width: 100%;
    padding: 8px;
    border-radius: 10px;
    background: var(--input);
  }
  .ico {
    flex: none;
    width: 22px;
    padding-top: 6px;
  }
  .inputs {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .inputs input {
    width: 100%;
  }
  .bad {
    border-color: var(--danger, #e5484d);
  }
  .btns {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
</style>
