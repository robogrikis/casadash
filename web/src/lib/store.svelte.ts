import { api, type Appearance, type AppState, type HealthResult, type Page, type Perm, type Tile } from './api'

class Store {
  state = $state<AppState | null>(null)
  health = $state<Record<string, HealthResult>>({})
  editing = $state(false)
  /** the page shown is one this user may change (set by App) */
  pageEditable = $state(true)
  /** the page being shown (id); 0 until the state has loaded */
  pageId = $state(0)
  /** set by the appearance editor: show this page behind the drawer */
  showPage = $state(0)
  /** the look of the page being shown: its own settings on top of the default */
  look = $state<Appearance | null>(null)
  /** counts widget saves: widgets reload their data when it changes */
  widgetRev = $state(0)
  error = $state('')
  toasts = $state<{ id: number; text: string; kind: 'ok' | 'err' }[]>([])

  // UI panels
  tileEditor = $state<{ tile: Partial<Tile>; groupId?: number } | null>(null)
  settingsOpen = $state(false)
  /** the settings tab to open with (then cleared) */
  settingsTab = $state('')
  dockerOpen = $state(false)
  /** plugin widgets whose last result offered apps to add (header button) */
  suggesting = $state<Record<string, boolean>>({})
  loginOpen = $state(false)

  private seq = 0

  async load() {
    try {
      this.state = await api.get<AppState>('/api/state')
      this.error = ''
      if (!this.state.authed || !this.canEdit) this.editing = false
    } catch (e) {
      this.error = (e as Error).message
    }
  }

  async loadHealth() {
    try {
      this.health = await api.get('/api/health')
    } catch {
      /* ignore */
    }
  }

  toast(text: string, kind: 'ok' | 'err' = 'ok') {
    const id = ++this.seq
    this.toasts.push({ id, text, kind })
    setTimeout(() => (this.toasts = this.toasts.filter((t) => t.id !== id)), kind === 'err' ? 6000 : 3000)
  }

  /** Run an API call, toast errors, reload state on success. */
  async run<T>(fn: () => Promise<T>, okMsg?: string): Promise<T | undefined> {
    try {
      const r = await fn()
      if (okMsg) this.toast(okMsg)
      await this.load()
      return r
    } catch (e) {
      const err = e as { status?: number; message: string }
      if (err.status === 401) {
        this.loginOpen = true
        await this.load()
      }
      this.toast(err.message, 'err')
      return undefined
    }
  }

  /** the signed-in user's switches; an install from before users had one admin */
  get perms(): Perm[] {
    const u = this.state?.user
    if (u) return u.perms ?? []
    return this.state?.authed ? ['own_pages', 'edit', 'containers', 'plugins', 'users', 'system', 'tokens'] : []
  }
  can(p: Perm) {
    return this.isOwner || this.perms.includes(p)
  }
  get me() {
    return this.state?.user?.id ?? 0
  }
  get isOwner() {
    return this.state?.user ? this.state.user.group === 'owner' : !!this.state?.authed
  }
  /** an admin: sees and manages the whole dashboard and CasaDash itself */
  get isAdmin() {
    return this.can('system')
  }
  /** edit mode, on a page this user may change */
  get editHere() {
    return this.editing && this.pageEditable
  }
  /** may switch to edit mode: the shared dashboard or their own pages */
  get canEdit() {
    return this.can('edit') || this.can('own_pages')
  }
  /** may change this page and what's on it (the server checks again) */
  editsPage(p: Page | undefined) {
    if (!p) return false
    return p.owner ? p.owner === this.me && this.can('own_pages') : this.can('edit')
  }

  requireAuth(then: () => void) {
    if (this.state?.authed) then()
    else this.loginOpen = true
  }
}

export const store = new Store()
