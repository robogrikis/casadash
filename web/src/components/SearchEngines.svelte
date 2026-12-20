<script lang="ts">
  // Settings → Appearance → Search: the web search engines and their shortcuts.
  import { tick } from 'svelte'
  import type { Settings, SearchEngine } from '../lib/api'
  import { engineProblem, searchPresets } from '../lib/search'
  import Icon from './Icon.svelte'

  let { search = $bindable() }: { search: Settings['search'] } = $props()

  if (!search.engines) search.engines = []
  let missing = $derived(searchPresets.filter((p) => !search.engines.some((e) => e.id === p.id || e.url === p.url)))
  let list = $state<HTMLElement>()

  function add(e: SearchEngine) {
    let id = e.id
    for (let n = 2; search.engines.some((o) => o.id === id); n++) id = `${e.id}-${n}`
    search.engines.push({ ...e, id })
    if (!search.engines.some((o) => o.id === search.default)) search.default = id
  }
  async function addCustom() {
    add({ id: 'engine-' + Date.now().toString(36), name: '', url: '', shortcut: '' })
    await tick()
    list?.querySelector<HTMLInputElement>('.engine:last-of-type .name')?.focus()
  }
  function remove(i: number) {
    const [gone] = search.engines.splice(i, 1)
    if (gone.id === search.default) search.default = search.engines[0]?.id ?? ''
  }
  function move(i: number, d: number) {
    const j = i + d
    if (j < 0 || j >= search.engines.length) return
    ;[search.engines[i], search.engines[j]] = [search.engines[j], search.engines[i]]
  }
</script>

<div class="engines" bind:this={list}>
  {#each search.engines as e, i (e.id)}
    <!-- a row just added and still empty is left out when saving, so no complaint yet -->
    {@const problem = e.name.trim() || e.url.trim() ? engineProblem(e, search.engines) : ''}
    <fieldset class="engine" class:bad={!!problem}>
      <legend class="sr-only">Search engine {e.name || i + 1}</legend>
      <div class="top">
        <label class="def" title="Enter searches this one when no shortcut is typed">
          <input type="radio" name="search-default" value={e.id} bind:group={search.default} aria-label="Default: {e.name || 'this engine'}" /> Default
        </label>
        <input class="name" type="text" maxlength="40" bind:value={e.name} placeholder="Name" aria-label="Name" />
        <input class="cut" type="text" maxlength="12" bind:value={e.shortcut} placeholder="!x" aria-label="Shortcut" spellcheck="false" autocapitalize="off" />
        <span class="tools">
          <button type="button" class="icon-btn" title="Move up" aria-label="Move {e.name} up" disabled={i === 0} onclick={() => move(i, -1)}><Icon name="up" /></button>
          <button type="button" class="icon-btn" title="Remove" aria-label="Remove {e.name}" onclick={() => remove(i)}><Icon name="trash" /></button>
        </span>
      </div>
      <input type="url" bind:value={e.url} placeholder="https://search.example.com/?q=%s" aria-label="Address with %s" spellcheck="false" autocapitalize="off" />
      {#if problem}<small class="err">{problem}</small>{/if}
    </fieldset>
  {/each}
  {#if !search.engines.length}
    <p class="muted small">No web search: the bar only finds your apps.</p>
  {/if}
  <div class="row add">
    <button type="button" class="btn small" onclick={addCustom} disabled={search.engines.length >= 20}><Icon name="plus" /> Add engine</button>
    {#if missing.length}
      <select
        value=""
        aria-label="Add a preset"
        onchange={(ev) => {
          const el = ev.currentTarget
          const p = missing.find((m) => m.id === el.value)
          if (p) add(p)
          el.value = ''
        }}
      >
        <option value="">Add a preset…</option>
        {#each missing as m (m.id)}<option value={m.id}>{m.name} ({m.shortcut})</option>{/each}
      </select>
    {/if}
  </div>
  <p class="muted small">
    Type a shortcut before the search words, such as <code>!yt cats</code>, to use that engine; without one, typing filters your apps and Enter
    searches the default. Your browser opens the engine with the words in place of <code>%s</code>; CasaDash itself never contacts it. Visitors
    get the same engines, so their addresses aren’t private.
  </p>
</div>

<style>
  .engines {
    display: grid;
    gap: 8px;
    margin-bottom: 8px;
  }
  .engine {
    border: 1px solid var(--glass-border);
    border-radius: 12px;
    padding: 8px;
    margin: 0;
    display: grid;
    gap: 6px;
    min-width: 0;
  }
  .engine.bad {
    border-color: var(--crit);
  }
  .top {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .def {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: 12.5px;
    white-space: nowrap;
    cursor: pointer;
  }
  .def input {
    accent-color: var(--accent);
  }
  .name {
    flex: 1 1 120px;
    min-width: 0;
  }
  .cut {
    flex: 0 0 72px;
    font-family: ui-monospace, monospace;
  }
  .tools {
    display: flex;
    gap: 2px;
    margin-left: auto;
  }
  .add select {
    width: auto;
    flex: 1;
  }
  .err {
    color: var(--crit);
  }
</style>
