// Preferences kept on this device only (in the browser), not on the server:
// a phone can skip the video wallpaper or fold groups while a desktop
// plays it and shows everything.

const KEY = 'casadash.videoWallpaper'
const FOLDED = 'casadash.foldedGroups'

function loadFolded(): number[] {
  try {
    const v = JSON.parse(localStorage.getItem(FOLDED) ?? '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'number') : []
  } catch {
    return []
  }
}

function saveData(): boolean {
  const c = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection
  return !!c?.saveData
}

class Device {
  /** 'on' | 'off' | '' (not chosen: play, unless the browser asks to save data) */
  videoChoice = $state<string>(localStorage.getItem(KEY) ?? '')

  get videoOn(): boolean {
    return this.videoChoice ? this.videoChoice === 'on' : !saveData()
  }

  setVideo(on: boolean) {
    this.videoChoice = on ? 'on' : 'off'
    localStorage.setItem(KEY, this.videoChoice)
  }

  /** groups folded on this device */
  folded = $state<number[]>(loadFolded())

  toggleFold(id: number) {
    this.folded = this.folded.includes(id) ? this.folded.filter((x) => x !== id) : [...this.folded, id]
    localStorage.setItem(FOLDED, JSON.stringify(this.folded))
  }
}

export const device = new Device()

/** Emoji and words for a WMO weather code (Open-Meteo). */
export function weatherLook(code: number, day: boolean): { icon: string; text: string } {
  if (code === 0) return { icon: day ? '☀️' : '🌙', text: 'Clear' }
  if (code <= 2) return { icon: day ? '🌤️' : '☁️', text: code === 1 ? 'Mostly clear' : 'Partly cloudy' }
  if (code === 3) return { icon: '☁️', text: 'Cloudy' }
  if (code === 45 || code === 48) return { icon: '🌫️', text: 'Fog' }
  if (code >= 51 && code <= 57) return { icon: '🌦️', text: 'Drizzle' }
  if ((code >= 61 && code <= 67) || (code >= 80 && code <= 82)) return { icon: '🌧️', text: 'Rain' }
  if ((code >= 71 && code <= 77) || code === 85 || code === 86) return { icon: '❄️', text: 'Snow' }
  if (code >= 95) return { icon: '⛈️', text: 'Thunderstorm' }
  return { icon: '🌡️', text: '' }
}
