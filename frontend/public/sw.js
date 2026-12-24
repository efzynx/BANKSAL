// BANKSAL v2 Service Worker — App Shell & Offline Lossless Audio Cache
const SHELL_CACHE = 'banksal-shell-v2';
const AUDIO_CACHE_PREFIX = 'banksal-offline-audio-';

const SHELL_ASSETS = [
  '/',
  '/index.html',
  '/favicon.svg',
  '/manifest.webmanifest',
];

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

  // Jangan cegat mutasi atau API backend dinamis; serahkan ke jaringan.
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/rest/')) {
    return;
  }

  // Navigasi SPA: network-first, fallback ke index.html cache saat offline.
  if (req.mode === 'navigate') {
    event.respondWith(
      fetch(req)
        .then((resp) => {
          if (resp.ok) {
            const copy = resp.clone();
            void caches.open(SHELL_CACHE).then((c) => c.put('/index.html', copy));
          }
          return resp;
        })
        .catch(async () => (await caches.match('/index.html')) || Response.error()),
    );
    return;
  }

  // Aset statis same-origin (JS/CSS/Font/SVG): stale-while-revalidate.
  if (url.origin === self.location.origin) {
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
