<script lang="ts">
  // Corner handle that resizes a grid item in whole cells: drag it, or focus
  // it and use the arrow keys. It reports live sizes with onchange and calls
  // oncommit once when the user lets go.
  let {
    w,
    h,
    maxW,
    maxH = 4,
    minW = 1,
    minH = 1,
    cellW,
    cellH,
    gap,
    onchange,
    oncommit,
  }: {
    w: number
    h: number
    maxW: number
    maxH?: number
    minW?: number
    minH?: number
    cellW: number
    cellH: number
    gap: number
    onchange: (w: number, h: number) => void
    oncommit: () => void
  } = $props()

  let start: { x: number; y: number; w: number; h: number } | null = null
  const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v))

  function down(e: PointerEvent) {
    e.preventDefault()
    e.stopPropagation()
    ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    start = { x: e.clientX, y: e.clientY, w, h }
  }
  function move(e: PointerEvent) {
    if (!start) return
    const nw = clamp(Math.round(start.w + (e.clientX - start.x) / (cellW + gap)), minW, Math.max(minW, maxW))
    const nh = clamp(Math.round(start.h + (e.clientY - start.y) / (cellH + gap)), minH, maxH)
    if (nw !== w || nh !== h) onchange(nw, nh)
  }
  function up() {
    if (!start) return
    const changed = start.w !== w || start.h !== h
    start = null
    if (changed) oncommit()
  }
  function key(e: KeyboardEvent) {
    const d: Record<string, [number, number]> = { ArrowRight: [1, 0], ArrowLeft: [-1, 0], ArrowDown: [0, 1], ArrowUp: [0, -1] }
    const k = d[e.key]
    if (!k) return
    e.preventDefault()
    e.stopPropagation()
    const nw = clamp(w + k[0], minW, Math.max(minW, maxW))
    const nh = clamp(h + k[1], minH, maxH)
    if (nw === w && nh === h) return
    onchange(nw, nh)
    oncommit()
  }
  const stop = (e: Event) => e.stopPropagation()
</script>

<button
  type="button"
  class="rh"
  title="Drag to resize ({w}×{h})"
  aria-label="Resize, now {w} by {h}. Use the arrow keys to change it."
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={up}
  onmousedown={stop}
  ontouchstart={stop}
  onkeydown={key}
>
  <svg viewBox="0 0 12 12" aria-hidden="true"><path d="M11 4v7H4M11 8v3H8" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
</button>

<style>
  .rh {
    position: absolute;
    right: 3px;
    bottom: 3px;
    width: 24px;
    height: 24px;
    display: grid;
    place-items: center;
    border: none;
    border-radius: 8px;
    background: rgba(0, 0, 0, 0.45);
    color: #fff;
    cursor: nwse-resize;
    touch-action: none;
    z-index: 3;
    padding: 0;
  }
  .rh:hover,
  .rh:focus-visible {
    background: var(--accent);
  }
  svg {
    width: 12px;
    height: 12px;
  }
</style>
