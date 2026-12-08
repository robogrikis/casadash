/** True when the wallpaper setting points at a video file (by extension). */
export function isVideo(w: string | undefined): boolean {
  return /\.(mp4|webm|mov|m4v)([?#].*)?$/i.test((w ?? '').trim())
}
