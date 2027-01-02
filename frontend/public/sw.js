// BANKSAL Service Worker — App Shell (/app, auth) & Offline Lossless Audio Cache
const SHELL_CACHE = 'banksal-shell-v6';
const AUDIO_CACHE_PREFIX = 'banksal-offline-audio-';

const SHELL_ASSETS = [
  '/app.html',
  '/favicon.svg',
  '/manifest.webmanifest',
];

const LEGACY_REDIRECT_PATHS = new Set([
  '/masuk',
  '/daftar',
  '/app',
  '/player',
  '/now',
  '/koleksi',
  '/app/koleksi',
  '/vault',
  '/offline',
  '/paket',
  '/app/paket',
  '/saya',
  '/app/saya',
  '/saya/profil',
  '/app/saya/profil',
  '/saya/key',
  '/app/saya/key',
  '/saya/pengaturan',
  '/app/saya/pengaturan',
  '/app/pengaturan',
  '/admin',
  '/admin/key',
  '/admin/pengguna',
  '/app/admin/pengguna',
  '/admin/pengaturan',
  '/app/admin/pengaturan',
  '/admin/storage',
]);

function isAppNavPath(pathname) {
  return (
    pathname === '/app' ||
    pathname.startsWith('/app/') ||
    pathname === '/login' ||
    pathname === '/register' ||
    LEGACY_REDIRECT_PATHS.has(pathname)
  );
}

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(SHELL_CACHE).then((cache) => cache.addAll(SHELL_ASSETS)).catch(() => {}),
  );
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(
        keys
          .filter((k) => k !== SHELL_CACHE && !k.startsWith(AUDIO_CACHE_PREFIX))
          .map((k) => caches.delete(k)),
      ),
    ),
  );
  self.clients.claim();
});

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;

  const url = new URL(req.url);

  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/rest/')) {
    return;
  }

  // Only intercept app and auth navigations; public pages must never receive the app shell.
  if (req.mode === 'navigate') {
    if (!isAppNavPath(url.pathname)) {
      return;
    }
    event.respondWith(
      fetch(req)
        .then((resp) => {
          if (resp.ok && resp.type !== 'opaqueredirect') {
            const copy = resp.clone();
            void caches.open(SHELL_CACHE).then((c) => c.put('/app.html', copy));
          }
          return resp;
        })
        .catch(async () => (await caches.match('/app.html')) || Response.error()),
    );
    return;
  }

  // Cache same-origin static assets (JS/CSS/Font/SVG) excluding HTML documents.
  if (url.origin === self.location.origin && !url.pathname.endsWith('.html')) {
    event.respondWith(
      caches.match(req).then((cached) => {
        const netFetch = fetch(req)
          .then((resp) => {
            if (resp.ok && resp.type === 'basic') {
              const copy = resp.clone();
              void caches.open(SHELL_CACHE).then((c) => c.put(req, copy));
            }
            return resp;
          })
          .catch(() => cached || Response.error());
        return cached || netFetch;
      }),
    );
  }
});

self.addEventListener('push', (event) => {
  let payload = {};
  try {
    payload = event.data ? event.data.json() : {};
  } catch {
    payload = { title: 'BANKSAL', body: event.data ? event.data.text() : '' };
  }
  const title = typeof payload.title === 'string' && payload.title.trim() ? payload.title.trim() : 'BANKSAL';
  const body = typeof payload.body === 'string' ? payload.body : '';
  const url = typeof payload.url === 'string' && payload.url.startsWith('/') ? payload.url : '/app/player';
  event.waitUntil(
    self.registration.showNotification(title, {
      body,
      icon: '/favicon.svg',
      badge: '/favicon.svg',
      data: { url },
      tag: payload.id ? `banksal-ann-${payload.id}` : 'banksal-announcement',
    }),
  );
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const targetUrl =
    event.notification && event.notification.data && typeof event.notification.data.url === 'string'
      ? event.notification.data.url
      : '/app/player';
  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((clientsList) => {
      for (const client of clientsList) {
        if ('focus' in client) {
          void client.focus();
          if ('navigate' in client) {
            return client.navigate(targetUrl);
          }
          return client;
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(targetUrl);
      }
      return undefined;
    }),
  );
});
