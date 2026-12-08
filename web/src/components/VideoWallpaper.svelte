<script lang="ts">
  // Looping, muted background video. Pauses when the tab is hidden, when the
  // user's system asks for reduced motion, or when "paused" is set (then the
  // first frame is shown as a still).
  let { src, paused = false, onerror }: { src: string; paused?: boolean; onerror?: (msg: string) => void } = $props()

  let el = $state<HTMLVideoElement>()
  let hidden = $state(document.hidden)
  let reduced = $state(matchMedia('(prefers-reduced-motion: reduce)').matches)
  let failed = $state(false)

  $effect(() => {
    const mq = matchMedia('(prefers-reduced-motion: reduce)')
    const onMq = () => (reduced = mq.matches)
    const onVis = () => (hidden = document.hidden)
    mq.addEventListener('change', onMq)
    document.addEventListener('visibilitychange', onVis)
    return () => {
      mq.removeEventListener('change', onMq)
      document.removeEventListener('visibilitychange', onVis)
    }
  })

  $effect(() => {
    void src
    failed = false
  })

  $effect(() => {
    if (!el) return
    el.muted = true // required for autoplay
    if (paused || reduced || hidden) el.pause()
    else el.play().catch(() => {}) // autoplay blocked: stays on the first frame
  })

  // Safari counts a video with a sound track as playing media even when
  // muted; switching its tracks off keeps it out of Now Playing. (CasaDash
  // also removes the sound track from MP4/MOV uploads.)
  function quiet() {
    if (!el) return
    el.setAttribute('x-webkit-airplay', 'deny')
    const tracks = (el as HTMLVideoElement & { audioTracks?: ArrayLike<{ enabled: boolean }> }).audioTracks
    for (let i = 0; tracks && i < tracks.length; i++) tracks[i].enabled = false
  }

  function error() {
    failed = true
    onerror?.("This browser can't play the video. HEVC/.mov often fails outside Safari: re-encode to H.264 .mp4 or .webm.")
  }
</script>

{#if !failed}
  <!-- svelte-ignore a11y_media_has_caption -->
  <video
    bind:this={el}
    {src}
    muted
    loop
    playsinline
    preload="auto"
    disablepictureinpicture
    disableremoteplayback
    aria-hidden="true"
    tabindex="-1"
    onloadedmetadata={quiet}
    onerror={error}
  ></video>
{/if}

<style>
  video {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    pointer-events: none;
  }
</style>
