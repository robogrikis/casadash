<script lang="ts">
  import { hue, iconUrl, initials, isGlyph } from '../lib/util'

  let { icon, name, size = 48, direct = false }: { icon: string; name: string; size?: number; direct?: boolean } = $props()
  let failed = $state(false)
  let triedSvg = $state(false)
  let src = $derived(iconUrl(icon, triedSvg ? 'svg' : 'png', direct))

  $effect(() => {
    // reset when icon changes
    icon
    failed = false
    triedSvg = false
  })

  function onerror() {
    // dashboard-icons: some only exist as svg
    const plainName = icon && !icon.includes('/') && !isGlyph(icon) && !icon.startsWith('sh-')
    if (!triedSvg && plainName) {
      triedSvg = true
    } else {
      failed = true
    }
  }
</script>

{#if src && !failed}
  <span class="wrap appicon" class:glyph={isGlyph(icon)} style="--s:{size}px">
    <img {src} alt="" loading="lazy" {onerror} draggable="false" />
  </span>
{:else}
  <span class="letter appicon" style="--s:{size}px; background:{hue(name)}">{initials(name)}</span>
{/if}

<style>
  .wrap {
    width: var(--s);
    height: var(--s);
    flex: none;
    display: flex;
    overflow: hidden;
  }
  .wrap img {
    display: block;
    width: 100%;
    height: 100%;
    min-width: 0;
    min-height: 0;
    object-fit: contain;
    filter: drop-shadow(0 2px 6px rgba(0, 0, 0, 0.25));
  }
  .wrap.glyph {
    border-radius: 28%;
    background: var(--accent);
    /* of the icon's own size, not the parent's width (% padding would be) */
    padding: calc(var(--s) * 0.18);
  }
  .letter {
    width: var(--s);
    height: var(--s);
    border-radius: 28%;
    display: grid;
    place-items: center;
    color: #fff;
    font-weight: 700;
    font-size: calc(var(--s) * 0.36);
    letter-spacing: 0.5px;
  }
</style>
