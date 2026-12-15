// CasaDash service worker. Kept small on purpose: its only job is an
// offline page when the dashboard can't be reached (for example the phone
// app opened away from home). It caches nothing else and never touches
// API calls, uploads, downloads or anything but a top-level page load, so
// logins, the CSRF guard and what visitors may see work exactly as they
// do without it.
const CACHE = 'casadash-offline-1'
const OFFLINE = '/offline.html'

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.add(new Request(OFFLINE, { cache: 'reload' }))))
  self.skipWaiting()
})

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

self.addEventListener('fetch', (e) => {
  const r = e.request
  if (r.method !== 'GET' || r.mode !== 'navigate' || r.destination !== 'document') return
  const path = new URL(r.url).pathname
  if (path.startsWith('/api/') || path.startsWith('/mcp') || path.startsWith('/uploads/')) return
  // the page itself always comes from the network; only if that fails, the offline page
  e.respondWith(fetch(r).catch(() => caches.match(OFFLINE)))
})
