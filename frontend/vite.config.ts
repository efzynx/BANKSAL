import { loadEnv } from 'vite';
import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';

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

function buildCsp(apiOrigins: string[], streamOrigins: string[]): string {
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

export default defineConfig(({ command, mode }) => {
  const env = loadEnv(mode, process.cwd(), 'VITE_');
  const apiOrigins = extractOrigins(env.VITE_API_BASE);
  const streamOrigins = extractOrigins(env.VITE_STREAM_WORKER_URL);
  if (command === 'build' && apiOrigins.length === 0) {
    console.warn('[banksal-csp] VITE_API_BASE is empty; CSP allows only same-origin API requests.');
  }
  const cspContent = buildCsp(apiOrigins, streamOrigins);

  return {
    plugins: [
      svelte(),
      {
        name: 'banksal-env-csp',
        transformIndexHtml(html) {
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
      },
    ],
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
