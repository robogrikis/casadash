export interface Tile {
  id: number
  groupId: number
  name: string
  url: string
  icon: string
  description: string
  statusUrl: string
  position: number
  newTab: boolean
  ping: boolean
  /** "WxH" grid cells; empty means 1x1 */
  size?: string
  /** set when this grid item shows a widget: "host" or "plugin:<id>" */
  widget?: string
  /** shown only to the logged-in admin */
  private?: boolean
  /** hidden from the normal view while its health check says it is down */
  hideDown?: boolean
  /** custom CSS, checked by the server; "&" stands for the tile */
  css?: string
}

/** A dashboard page; the first one is the home page. */
export interface Page {
  id: number
  name: string
  position: number
  /** visible to visitors who are not logged in */
  public: boolean
  /** show the side column of widgets */
  sidebar: boolean
  /** the page's own appearance settings; the rest follows Settings → Appearance */
  look?: PageLook
  /** 0: the shared dashboard; otherwise the user whose own page it is */
  owner: number
  /** who else sees it: "u:<id>", "g:<group>" or "all" (every signed-in user) */
  shared: string[]
  /** this page is the phone version of that page: it shows that page's
   * groups and apps (the same ones) in its own arrangement */
  phoneOf?: number
  arrange?: Arrangement
}

/** how a phone version lays out its full page's items (see lib/phone.ts) */
export interface Arrangement {
  groups: { groupId: number; tileIds: number[] }[]
  hidden?: number[]
  hiddenGroups?: number[]
  folded?: number[]
  /** tile id → the phone's own size ("2x1": an app two columns wide) */
  sizes?: Record<string, string>
}

/** what a page can set for itself (left out = same as the default) */
export interface PageLook {
  wallpaper?: string
  blur?: number
  dim?: number
  fallback?: string
  videoPaused?: boolean
  theme?: 'dark' | 'light'
  accent?: string
  tileSize?: 's' | 'm' | 'l'
  descriptions?: boolean
  clock?: boolean
  showGreeting?: boolean
  brand?: boolean
  /** shown on this page (only when on in the settings) */
  weather?: boolean
  search?: boolean
  host?: boolean
}

export interface Group {
  id: number
  pageId: number
  name: string
  position: number
  /** how its apps show: '' = tiles, list, compact */
  layout?: '' | 'list' | 'compact'
  tiles: Tile[]
}

export interface Appearance {
  wallpaper: string
  blur: number
  dim: number
  accent: string
  theme: 'dark' | 'light'
  tileSize: 's' | 'm' | 'l'
  /** custom CSS for every app tile (themes carry it) */
  tileCss?: string
  descriptions: boolean
  clock: boolean
  greeting: string
  timeZone: string
  timeFormat: '' | '24h' | '12h'
  seconds: boolean
  dateFormat: 'long' | 'short' | 'iso' | 'dmy' | 'mdy' | 'custom' | 'none'
  dateCustom: string
  videoPaused: boolean
  /** shown instead of a video wallpaper where it can't play or is switched off */
  fallback: string
  /** logo and title at the top left */
  brand: boolean
  /** icon like a tile's; '' = CasaDash's */
  logo: string
  showGreeting: boolean
}

/** a web search engine of the header search: the browser opens url with the query in place of %s */
export interface SearchEngine {
  id: string
  name: string
  url: string
  /** typed before the query, such as "!yt" or "yt:" ("" for none) */
  shortcut: string
}

export interface Settings {
  title: string
  appearance: Appearance
  widgets: { host: boolean; docker: boolean; public: boolean }
  search: { enabled: boolean; provider: string; engines: SearchEngine[]; default: string }
  weather: WeatherSettings
  docker: DockerEndpoint[]
  /** how long the change history is kept */
  history: { days: number }
  notify: NotifySettings
  /** what new apps start with */
  apps: { hideDown: boolean }
}

export interface DockerEndpoint {
  id: string
  name: string
  url: string
  token?: string
  hasToken?: boolean
  hostAddr: string
  manageUrl: string
}

export interface AppState {
  pages: Page[]
  groups: Group[]
  settings: Settings
  widgets: WidgetSummary[]
  /** widgets placed in a group (on any page), so not in the side column */
  placed: string[]
  /** display names of the users whose own pages you see (not yours) */
  owners?: Record<number, string>
  /** the host stats widget may be shown to this visitor */
  hostVisible: boolean
  authed: boolean
  /** who is signed in (null for visitors) */
  user?: SignedIn | null
  /** the single sign-on button's label, "" when it's off */
  sso?: string
  /** admin: a plugin widget (shown or hidden) found apps to add */
  suggests?: boolean
  needsSetup: boolean
  dockerEndpoints: { id: string; name: string }[]
}

export interface HealthResult {
  up: boolean
  code: number
  latencyMs: number
  error?: string
  /** failed checks in a row */
  fails?: number
}

export interface HostStats {
  cpuPercent: number
  cpuCores: number
  load1: number
  memTotal: number
  memUsed: number
  diskPath: string
  diskTotal: number
  diskUsed: number
  netRxRate: number
  netTxRate: number
  uptime: number
  hostname: string
}

export interface Container {
  id: string
  name: string
  image: string
  state: string
  status: string
  project?: string
  ports: { private: number; public: number; type: string }[]
}

export interface EndpointContainers {
  id: string
  name: string
  manageUrl?: string
  hostAddr?: string
  error?: string
  containers: Container[]
}

/** A suggested app tile, from a Docker container or a plugin (GET /api/suggestions). */
export interface Suggestion {
  source: 'docker' | 'plugin' | 'network'
  name: string
  url: string
  icon: string
  description: string
  group?: string
  /** the Docker endpoint or the widget's title */
  from: string
  container?: string
  /** plugin suggestions: the widget */
  widget?: string
  /** for dismissing */
  key: string
  /** Docker: the image and compose stack */
  image?: string
  stack?: string
}

/** The admin's network scan (GET/POST /api/scan). */
export interface ScanStatus {
  running: boolean
  started?: string
  finished?: string
  networks?: string[]
  found: number
  error?: string
}

export interface Suggestions {
  items: Suggestion[]
  /** how many the admin dismissed (all kinds) */
  dismissed: number
}

export interface PluginSuggestion {
  key: string
  name: string
  url: string
  icon?: string
  description?: string
}

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public data: any = null,
  ) {
    super(message)
  }
}

// While the dashboard is in edit mode, every change carries the same batch
// id, so the history keeps the whole session as one change.
let batch = ''
export function setBatch(id: string) {
  batch = id
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { 'X-CasaDash': '1' }
  if (batch && method !== 'GET') headers['X-CasaDash-Batch'] = batch
  const init: RequestInit = { method, headers, credentials: 'same-origin' }
  if (body instanceof FormData) {
    init.body = body
  } else if (body !== undefined) {
    ;(init.headers as Record<string, string>)['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body)
  }
  const res = await fetch(path, init)
  const text = await res.text()
  let data: any = null
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    /* not json */
  }
  if (!res.ok) throw new ApiError(res.status, data?.error ?? res.statusText, data)
  return data as T
}

export const api = {
  get: <T>(p: string) => req<T>('GET', p),
  post: <T>(p: string, b?: unknown) => req<T>('POST', p, b),
  put: <T>(p: string, b?: unknown) => req<T>('PUT', p, b),
  del: <T>(p: string) => req<T>('DELETE', p),
}

// ---- plugins (see docs/plugins.md) ----

export interface PluginField {
  key: string
  label: string
  type: 'text' | 'url' | 'urls' | 'number' | 'bool' | 'select' | 'secret' | 'links' | 'note' | 'projects'
  required?: boolean
  default?: unknown
  help?: string
  placeholder?: string
  pattern?: string
  min?: number
  max?: number
  options?: { value: string; label: string }[]
}

export interface PluginManifest {
  api: number
  id: string
  name: string
  version: string
  description?: string
  author?: string
  license?: string
  homepage?: string
  icon?: string
  settings?: PluginField[]
  /** lan: may ask CasaDash to search the local network (native plugins only) */
  permissions?: { hosts?: string[]; lan?: boolean }
  widget?: { type: string }
  /** an HTML file that draws the widget in a sandboxed frame */
  ui?: string
  /** buttons the admin can press, e.g. Scan */
  actions?: PluginAction[]
  /** set for code (WebAssembly) plugins */
  code?: { wasm: string; sha256: string; every?: string }
}

export interface PluginView {
  manifest: PluginManifest
  readme: string
  /** "native", or the manifest URL it was installed from */
  source: string
  kind?: PluginKind
  /** native, or from the official repository (casadash-plugins) */
  verified?: boolean
  missing?: boolean
  /** compiled into CasaDash: installs without a download, updates come with CasaDash */
  native?: boolean
  /** permissions the admin allowed at install, e.g. "lan" */
  grants?: string[]
}

export type PluginKind = 'light' | 'sandboxed' | 'native'

export interface CatalogEntry {
  id: string
  name: string
  version: string
  description: string
  icon?: string
  homepage?: string
  kind?: PluginKind
  /** "" when needs is set: no release runs on this CasaDash */
  manifest: string
  /** the CasaDash version this plugin needs (none of its releases runs here) */
  needs?: string
  /** a newer release than version exists, but it needs a newer CasaDash */
  later?: { version: string; needs: string }
  /** newer than the version installed from this repository (compared by the server) */
  update?: boolean
}

export interface RepoCatalog {
  url: string
  name: string
  verified: boolean
  error?: string
  plugins: CatalogEntry[]
}

export interface PluginWidget {
  id: string
  plugin: string
  title: string
  enabled: boolean
  private?: boolean
  settings: Record<string, unknown>
  /** keys of suggested apps the admin dismissed */
  dismissed?: string[]
  /** a user's own widget (0 or missing: the dashboard's) */
  owner?: number
  /** the connection it takes its address and secrets from */
  connection?: string
}

/** A service several widgets share: its address and secrets, kept once. */
export interface Connection {
  id: string
  name: string
  kind: string
  /** the address CasaDash calls */
  url?: string
  /** the address browsers open (links to the service) */
  externalUrl?: string
  values?: Record<string, unknown>
  /** write-only: set ones come back masked */
  secrets?: Record<string, string>
  /** linked app tile id */
  tile?: number
  /** ids of the widgets using it */
  widgets: string[]
}

export interface ConnKind {
  kind: string
  name: string
  icon?: string
  /** plugin ids whose widgets can use it */
  plugins: string[]
  /** the plugin settings a connection of this kind holds */
  fields: PluginField[]
  /** which of them is the address CasaDash calls */
  urlKey?: string
}

export interface ConnList {
  connections: Connection[]
  kinds: ConnKind[]
}

export interface PluginList {
  installed: PluginView[]
  available: PluginView[]
  widgets: PluginWidget[]
  /** extra plugin repositories (catalog links) the admin added */
  repos: string[]
  /** widgets that are part of CasaDash (Links) */
  builtin?: PluginManifest[]
  /** how each widget last ran (by widget id), for the status badges */
  runs?: Record<string, WidgetRun>
}

export interface WidgetRun {
  lastRun?: string
  lastError?: string
  failsInRow?: number
}

/** Settings → Background tasks (GET /api/tasks) */
export interface BgTask {
  id: string
  name: string
  kind: 'system' | 'widget'
  every: string
  on: boolean
  lastRun?: string
  nextRun?: string
  lastError?: string
  detail?: string
  canRun: boolean
}

export interface PluginAction {
  id: string
  label: string
  confirm?: string
}

export interface WidgetSummary {
  id: string
  plugin: string
  name: string
  title: string
  icon?: string
  type: string
  /** the plugin draws its own UI in a sandboxed iframe */
  ui?: boolean
  /** only sent to logged-in admins */
  actions?: PluginAction[]
  private?: boolean
  /** a user's own widget */
  owner?: number
}

export interface AboutInfo {
  version: string
  go: string
  os: string
  started: string
  latest: { version: string; url: string; published: string; notes?: string } | null
  checked: string
  checkError: string
  newer: boolean
  repo: string
  releases: string
  pluginsRepo: string
  issues: string
  docs: string
  review: string
  credits: string
  license: string
  plugins: { id: string; name: string; version: string; kind: string }[]
  update: UpdateInfo
}

/** updating from the dashboard (installs made with install.sh) */
export interface UpdateInfo {
  kind: 'script' | 'docker' | 'manual'
  running: boolean
  status: {
    state: 'running' | 'done' | 'failed' | 'rolledback'
    from: string
    to: string
    step: string
    message?: string
    started: string
    finished?: string
    backup?: string
  } | null
}

export interface WidgetResult {
  type: 'list' | 'stats' | 'auto' | 'links' | 'notes' | 'embed' | 'releases'
  title?: string
  link?: string
  /** list widgets: image is a CasaDash address (/api/widgets/plugin/…/img/…) */
  items?: { title: string; link?: string; meta?: string; icon?: string; image?: string; text?: string; source?: string }[]
  /** list widgets: how items are drawn (default list), summary lines, links in this tab */
  layout?: 'list' | 'cards' | 'compact'
  lines?: number
  sameTab?: boolean
  /** admin only: a problem that didn't stop the widget, e.g. one feed of several failed */
  warning?: string
  stats?: { label: string; value: string }[]
  /** code plugins only */
  meters?: { label: string; value?: string; percent: number }[]
  /** free-form data for the plugin's own UI */
  data?: unknown
  /** links the plugin proposes as app tiles (only sent to the admin) */
  suggestions?: PluginSuggestion[]
  /** admin only: values the plugin found for its settings, e.g. an address */
  found?: Record<string, string>
  fetched: string
  error?: string
}

/** One project of a Releases widget (internal/api/releases.go). */
export interface ReleaseRow {
  i: number
  key: string
  name: string
  icon: string
  link: string
  provider: string
  version?: string
  title?: string
  url?: string
  published?: string
  pre?: boolean
  notes?: boolean
  /** signed-in users only */
  installed?: string
  from?: 'typed' | 'container'
  status?: 'new' | 'current'
  error?: string
}

export interface ReleasesData {
  tracked: number
  new: number
  /** signed in: New / Up to date and mark as viewed */
  personal: boolean
  projects: ReleaseRow[]
}

/** A tracked project as stored in the widget's settings. */
export interface ReleaseProject {
  provider: 'github' | 'forgejo' | 'dockerhub' | 'ghcr'
  repo: string
  base?: string
  name?: string
  icon?: string
  filter?: string
  pre?: boolean
  installed?: string
  container?: string
}

export interface WeatherSettings {
  enabled: boolean
  /** place name, lat and lon are only sent to the logged-in admin */
  place: string
  lat: number
  lon: number
  units: 'celsius' | 'fahrenheit'
}

export interface WeatherNow {
  temp: number
  high: number
  low: number
  /** WMO weather code */
  code: number
  day: boolean
  units: 'celsius' | 'fahrenheit'
  place?: string
}

export interface Place {
  name: string
  region?: string
  country?: string
  lat: number
  lon: number
}

export interface UploadFile {
  name: string
  url: string
  kind: 'image' | 'video'
  size: number
  modified: string
  usedBy: string[]
  video?: { codec?: string; sound: boolean; fragmented?: boolean }
}

// ---- API tokens (for MCP clients; see docs/mcp.md) ----

export interface ApiToken {
  id: number
  name: string
  /** the first characters, to tell tokens apart */
  prefix: string
  scopes: string[]
  created: string
  expires?: string
  lastUsed?: string
}

/** A change an AI assistant asked for through MCP; it waits for the admin. */
export interface ActionRequest {
  id: string
  tool: string
  summary: string
  details?: Record<string, unknown>
  destructive?: boolean
  /** the admin may approve only some parts (details.items), e.g. a proposed setup */
  selectable?: boolean
  /** the name of the API token that asked */
  token: string
  created: string
  expires: string
  status: 'pending' | 'running' | 'done' | 'failed' | 'rejected' | 'expired'
  result?: Record<string, unknown>
  error?: string
}

// ---- change history (internal/api/history.go) ----

export interface NotifySource {
  on: boolean
  push: boolean
}

/** a push destination; url and token come back masked */
export interface NotifyDest {
  id: string
  kind: 'discord' | 'webhook'
  name: string
  url: string
  token?: string
  enabled: boolean
  hasUrl?: boolean
  hasToken?: boolean
}

export interface NotifySettings {
  health: NotifySource
  actions: NotifySource
  ai: NotifySource
  detected: NotifySource
  tokens: NotifySource
  releases: NotifySource
  projects: NotifySource
  reports: NotifySource
  healthSkip: number[]
  quiet: { on: boolean; from: string; to: string }
  dests: NotifyDest[]
}

/** A bell entry: an event with a state (notify.go, store/notifications.go). */
export interface Notification {
  id: number
  /** first time */
  at: string
  /** last time (repeats count up on the same entry) */
  lastAt: string
  resolvedAt?: string
  source: string
  /** the old three-step scale, kept for webhooks */
  level: 'info' | 'warn' | 'ok'
  severity: 'critical' | 'problem' | 'notice' | 'ok'
  /** open: still there; resolved: went away by itself; done: decided or marked done; info: news */
  state: 'open' | 'resolved' | 'done' | 'info'
  /** what it is about: app:12, action:ab12, token:3, ... */
  subject?: string
  /** the event: down, flapping, request, ai-change, detected, expiry, release, plugin-release, report, update */
  kind?: string
  count: number
  title: string
  body?: string
  link?: string
  /** what the bell's buttons need (a request id, detected apps, a token id) */
  data?: Record<string, any>
  read: boolean
}

export interface HistoryEntry {
  id: number
  at: string
  /** "you", or an API token's name */
  actor: string
  source: 'browser' | 'mcp' | 'undo' | 'restore'
  summary: string
  lines: string[]
  undoable: boolean
  undoneBy?: number
  undoes?: number
}

export interface RestorePoint {
  id: number
  at: string
  reason: string
}

/** a permission switch */
export type Perm = 'own_pages' | 'edit' | 'containers' | 'plugins' | 'users' | 'system' | 'tokens'

export interface SignedIn {
  id: number
  name: string
  /** the group's id: owner, admin, manager, user or a custom group */
  group: string
  perms: Perm[]
  displayName?: string
  avatar?: string
  /** session (password or SSO) or proxy */
  via: 'session' | 'proxy'
  /** has a password (else SSO or proxy only) */
  password: boolean
  /** the proxy's own logout address */
  logoutUrl?: string
}

export interface User {
  id: number
  name: string
  group: string
  created: number
  password: boolean
  you: boolean
  /** you may change or remove them */
  managed: boolean
  displayName?: string
  avatar?: string
}

export interface UserGroup {
  id: string
  name: string
  perms: Perm[]
  preset: boolean
  users: number
  /** you may put people in it */
  assignable: boolean
}

export interface SignInSettings {
  proxy: { enabled: boolean; header: string; trusted: string[]; autoCreate: string; logoutUrl: string; admins: boolean }
  oidc: {
    enabled: boolean
    issuer: string
    clientId: string
    clientSecret: string
    label: string
    claim: 'preferred_username' | 'email'
    autoCreate: string
    publicUrl: string
    admins: boolean
  }
}
