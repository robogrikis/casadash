<script lang="ts">
  import { ask } from '../lib/ask.svelte'
  // The bell in the header (admin only): what needs attention. The server
  // collects it (notify.go); this asks every 30 seconds while the tab shows.
  import { onMount } from 'svelte'
  import { api, type Notification } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { every, when } from '../lib/util'
  import Icon from './Icon.svelte'

  let list = $state<Notification[]>([])
  let unread = $state(0)
  let open = $state(false)
  let box = $state<HTMLDivElement>()

  async function load() {
    try {
      const r = await api.get<{ list: Notification[]; unread: number }>('/api/notifications')
      list = r.list
      unread = r.unread
    } catch {
      /* logged out or offline: try again next round */
    }
  }
  onMount(() => {
    load()
    const stop = every(load, 30_000)
    const away = (e: MouseEvent) => open && box && !box.contains(e.target as Node) && (open = false)
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && (open = false)
    document.addEventListener('mousedown', away)
    document.addEventListener('keydown', esc)
    return () => {
      stop()
      document.removeEventListener('mousedown', away)
      document.removeEventListener('keydown', esc)
    }
  })

  async function read(ids: number[]) {
    try {
      await api.post('/api/notifications/read', { ids })
    } catch {
      /* not important */
    }
    await load()
  }
  async function clear() {
    if (!(await ask({ text: 'Delete all notifications?', ok: 'Delete', danger: true }))) return
    await api.del('/api/notifications')
    await load()
  }

  const settings = (section: string) => store.openSettings(section)
  /** follow a notification's link */
  function follow(n: Notification) {
    if (!n.read) read([n.id])
    open = false
    const l = n.link ?? ''
    if (l === 'history') settings('history')
    else if (l.startsWith('settings:')) settings(l.slice(9))
    else if (l === 'detected') store.dockerOpen = true
    else if (/^https?:\/\//i.test(l)) window.open(l, '_blank', 'noopener,noreferrer') // e.g. a project's new release
    else if (l.startsWith('app:')) {
      // show the page the app is on
      const id = Number(l.slice(4))
      const g = store.state?.groups.find((g) => g.tiles.some((t) => t.id === id))
      if (g) store.pageId = g.pageId
    }
    // "actions": the request cards are already on the dashboard
  }
  const label = (n: Notification) => (n.link && n.link !== 'actions' ? 'Open' : '')
</script>

<div class="bell" bind:this={box}>
  <button
    class="icon-btn"
    class:active={open}
    title={unread ? `${unread} new notification${unread === 1 ? '' : 's'}` : 'Notifications'}
    aria-label={unread ? `Notifications, ${unread} new` : 'Notifications'}
    aria-expanded={open}
    onclick={() => {
      open = !open
      if (open) load()
    }}
  >
    <Icon name="bell" />
    {#if unread}<span class="count">{unread > 99 ? '99+' : unread}</span>{/if}
  </button>
  {#if open}
    <div class="panel" role="dialog" aria-label="Notifications">
      <div class="head">
        <strong>Notifications</strong>
        <span class="spacer"></span>
        {#if unread}<button class="link" onclick={() => read([])}>Mark all read</button>{/if}
        {#if list.length}<button class="link" onclick={clear}>Clear</button>{/if}
        <button class="link" title="Choose what is notified, and send it to Discord or a webhook" onclick={() => ((open = false), settings('notify'))}><Icon name="gear" /></button>
      </div>
      {#if !list.length}
        <p class="empty">Nothing yet. Apps going down, AI requests waiting for you, new apps found and expiring tokens show up here.</p>
      {:else}
        <ul>
          {#each list as n (n.id)}
            <li class:unread={!n.read}>
              <button class="item" onclick={() => follow(n)}>
                <span class="dot {n.level}"></span>
                <span class="text">
                  <span class="title">{n.title}</span>
                  {#if n.body}<span class="body">{n.body}</span>{/if}
                  <span class="at">{when(n.at) + (label(n) ? ' · ' + label(n) : '')}</span>
                </span>
              </button>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {/if}
</div>

<style>
  .bell {
    position: relative;
  }
  .count {
    position: absolute;
    top: -5px;
    right: -5px;
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 9px;
    background: var(--crit);
    color: #fff;
    font-size: 11px;
    font-weight: 600;
    line-height: 18px;
    text-align: center;
  }
  .panel {
    position: absolute;
    right: 0;
    top: 46px;
    z-index: 60;
    width: min(380px, calc(100vw - 24px));
    max-height: min(520px, 75vh);
    display: flex;
    flex-direction: column;
    border-radius: 14px;
    border: 1px solid var(--glass-border);
    background: var(--glass-strong);
    box-shadow: var(--shadow);
    overflow: hidden;
  }
  /* phones: under the header, the full width, whatever button the bell is */
  @media (max-width: 600px) {
    .panel {
      position: fixed;
      top: calc(64px + env(safe-area-inset-top));
      left: max(10px, env(safe-area-inset-left));
      right: max(10px, env(safe-area-inset-right));
      width: auto;
      max-height: calc(100dvh - 90px - env(safe-area-inset-top));
    }
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--glass-border);
  }
  .spacer {
    flex: 1;
  }
  .link {
    background: none;
    border: 0;
    color: var(--accent);
    cursor: pointer;
    font: inherit;
    padding: 2px;
    display: grid;
    place-items: center;
  }
  .link :global(svg) {
    width: 16px;
    height: 16px;
    color: var(--text-dim);
  }
  .empty {
    margin: 0;
    padding: 16px 14px;
    color: var(--text-dim);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 4px;
    overflow-y: auto;
  }
  .item {
    display: flex;
    gap: 10px;
    width: 100%;
    padding: 9px 10px;
    border: 0;
    border-radius: 10px;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .item:hover {
    background: var(--glass-hover);
  }
  .dot {
    flex: none;
    width: 8px;
    height: 8px;
    margin-top: 6px;
    border-radius: 50%;
    background: var(--accent);
  }
  .dot.warn {
    background: var(--warn);
  }
  .dot.ok {
    background: var(--ok);
  }
  li:not(.unread) .dot {
    opacity: 0.35;
  }
  li:not(.unread) .title {
    font-weight: 400;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .title {
    font-weight: 600;
  }
  .body {
    color: var(--text-dim);
    overflow-wrap: anywhere;
  }
  .at {
    color: var(--text-dim);
    font-size: 12px;
  }
</style>
