import path from 'node:path';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { loadEnv } from 'vite';
import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const LEGACY_REDIRECTS: Record<string, string> = {
  '/app': '/app/player',
  '/player': '/app/player',
  '/now': '/app/now',
  '/koleksi': '/app/koleksi',
  '/vault': '/app/vault',
  '/offline': '/app/offline',
  '/paket': '/app/paket',
  '/saya': '/app/saya',
  '/saya/key': '/app/saya/key',
  '/admin': '/app/admin',
  '/admin/key': '/app/admin/key',
  '/admin/pengguna': '/app/admin/pengguna',
  '/admin/pengaturan': '/app/admin/pengaturan',
  '/admin/storage': '/app/admin/storage',
};

const STATIC_HTML_REWRITES: Record<string, string> = {
  '/pricing': '/pricing.html',
  '/terms': '/terms.html',
  '/privacy': '/privacy.html',
  '/refund': '/refund.html',
};

function extractOrigins(raw: string | undefined): string[] {
  if (!raw) return [];
  const seen = new Set<string>();
  for (const part of raw.split(',')) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    try {
      const u = new URL(trimmed);
      if (u.protocol === 'https:' || u.protocol === 'http:') {
        seen.add(u.origin);
      }
    } catch {
      // Skip malformed origin entries so build-time env mistakes cannot break CSP syntax.
    }
  }
  return Array.from(seen);
}

function buildAppCsp(apiOrigins: string[], streamOrigins: string[]): string {
  const uniq = (items: string[]) => Array.from(new Set(items)).join(' ');
  const imgSrc = uniq(["'self'", 'data:', 'blob:', ...apiOrigins]);
  const mediaSrc = uniq([
    "'self'",
    'blob:',
    'https://*.r2.cloudflarestorage.com',
    ...apiOrigins,
    ...streamOrigins,
  ]);
  const connectSrc = uniq([
    "'self'",
    ...apiOrigins,
    'https://*.r2.cloudflarestorage.com',
    ...streamOrigins,
  ]);
  return [
    "default-src 'self'",
    "script-src 'self' 'sha256-1O1d4tPtgXbwDU6VVyQX7nPLkDeSOEyF8Egb2sNePeg='",
    `img-src ${imgSrc}`,
    `media-src ${mediaSrc}`,
    "style-src 'self' 'unsafe-inline'",
    `connect-src ${connectSrc}`,
    "worker-src 'self'",
  ].join('; ');
}

function buildPublicCsp(apiOrigins: string[]): string {
  const uniq = (items: string[]) => Array.from(new Set(items)).join(' ');
  return [
    "default-src 'self'",
    "script-src 'self'",
    "img-src 'self' data:",
    "style-src 'self'",
    `connect-src ${uniq(["'self'", ...apiOrigins])}`,
    "base-uri 'self'",
    "form-action 'self'",
  ].join('; ');
}

function applyRouteMiddleware(req: IncomingMessage, res: ServerResponse, next: () => void) {
  const rawUrl = req.url || '/';
  const qIdx = rawUrl.indexOf('?');
  const pathname = qIdx >= 0 ? rawUrl.slice(0, qIdx) : rawUrl;
  const search = qIdx >= 0 ? rawUrl.slice(qIdx) : '';

  if (LEGACY_REDIRECTS[pathname]) {
    res.statusCode = 308;
    res.setHeader('Location', `${LEGACY_REDIRECTS[pathname]}${search}`);
    res.end();
    return;
  }

  if (STATIC_HTML_REWRITES[pathname]) {
    req.url = `${STATIC_HTML_REWRITES[pathname]}${search}`;
  } else if (
    pathname === '/masuk' ||
    pathname === '/daftar' ||
    pathname.startsWith('/app/')
  ) {
    req.url = `/app.html${search}`;
  }
  next();
}

export default defineConfig(({ command, mode }) => {
  const env = loadEnv(mode, process.cwd(), 'VITE_');
  const apiOrigins = extractOrigins(env.VITE_API_BASE);
  const streamOrigins = extractOrigins(env.VITE_STREAM_WORKER_URL);
  if (command === 'build' && apiOrigins.length === 0) {
    console.warn('[banksal-csp] VITE_API_BASE is empty; CSP allows only same-origin API requests.');
  }
  const appCspContent = buildAppCsp(apiOrigins, streamOrigins);
  const publicCspContent = buildPublicCsp(apiOrigins);

  return {
    plugins: [
      svelte(),
      {
        name: 'banksal-env-csp',
        transformIndexHtml(html, ctx) {
          const isAppEntry = ctx.filename.replace(/\\/g, '/').endsWith('/app.html');
          const cspContent = isAppEntry ? appCspContent : publicCspContent;
          const metaTag = `<meta http-equiv="Content-Security-Policy" content="${cspContent}" />`;
          const charsetMarker = '<meta charset="utf-8" />';
          if (html.includes(charsetMarker)) {
            return html.replace(charsetMarker, `${charsetMarker}\n    ${metaTag}`);
          }
          return [
            {
              tag: 'meta',
              attrs: {
                'http-equiv': 'Content-Security-Policy',
                content: cspContent,
              },
              injectTo: 'head-prepend',
            },
          ];
        },
        configureServer(server) {
          server.middlewares.use(applyRouteMiddleware);
        },
        configurePreviewServer(server) {
          server.middlewares.use(applyRouteMiddleware);
        },
      },
    ],
    build: {
      rollupOptions: {
        input: {
          main: path.resolve(__dirname, 'index.html'),
          pricing: path.resolve(__dirname, 'pricing.html'),
          terms: path.resolve(__dirname, 'terms.html'),
          privacy: path.resolve(__dirname, 'privacy.html'),
          refund: path.resolve(__dirname, 'refund.html'),
          app: path.resolve(__dirname, 'app.html'),
        },
      },
    },
    server: {
      port: 5173,
      proxy: {
        '/api': {
          target: 'http://127.0.0.1:8080',
          changeOrigin: true,
        },
        '/rest': {
          target: 'http://127.0.0.1:8080',
          changeOrigin: true,
        },
      },
    },
    resolve: {
      conditions: ['browser'],
    },
    test: {
      environment: 'jsdom',
      globals: true,
      testTimeout: 15000,
      setupFiles: ['./src/test/setup.ts'],
    },
  };
});
