import path from 'node:path';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { loadEnv } from 'vite';
import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const LEGACY_REDIRECTS: Record<string, string> = {
  '/masuk': '/login',
  '/daftar': '/register',
  '/app': '/app/player',
  '/player': '/app/player',
  '/now': '/app/now',
  '/koleksi': '/app/collections',
  '/app/koleksi': '/app/collections',
  '/vault': '/app/vault',
  '/offline': '/app/offline',
  '/paket': '/app/plans',
  '/app/paket': '/app/plans',
  '/saya': '/app/profile',
  '/app/saya': '/app/profile',
  '/saya/profil': '/app/profile/account',
  '/app/saya/profil': '/app/profile/account',
  '/saya/key': '/app/profile/keys',
  '/app/saya/key': '/app/profile/keys',
  '/saya/pengaturan': '/app/settings',
  '/app/saya/pengaturan': '/app/settings',
  '/app/pengaturan': '/app/settings',
  '/admin': '/app/admin',
  '/admin/key': '/app/admin/key',
  '/admin/pengguna': '/app/admin/users',
  '/app/admin/pengguna': '/app/admin/users',
  '/admin/pengaturan': '/app/admin/settings',
  '/app/admin/pengaturan': '/app/admin/settings',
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

const PUBLIC_MEDIA_ORIGIN = 'https://raw.githubusercontent.com';

function buildPublicCsp(apiOrigins: string[]): string {
  const uniq = (items: string[]) => Array.from(new Set(items)).join(' ');
  return [
    "default-src 'self'",
    "script-src 'self'",
    `img-src 'self' data: ${PUBLIC_MEDIA_ORIGIN}`,
    "style-src 'self'",
    `connect-src ${uniq(["'self'", ...apiOrigins])}`,
    "base-uri 'self'",
    "form-action 'self'",
  ].join('; ');
}

interface SnapshotPlan {
  name?: string;
  badge_color?: string;
  description?: string;
  price_monthly_idr?: number;
  price_yearly_idr?: number;
  can_stream?: boolean;
  can_download?: boolean;
  exempt_stream_quota?: boolean;
  daily_track_quota?: number;
  byo_enabled?: boolean;
  vault_quota_gb?: number;
  vault_unlimited?: boolean;
}

function escapeHtml(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

function formatIdr(v: number): string {
  return new Intl.NumberFormat('id-ID', {
    style: 'currency',
    currency: 'IDR',
    maximumFractionDigits: 0,
  }).format(v);
}

function escapeJsonForHtml(value: unknown): string {
  return JSON.stringify(value)
    .replaceAll('<', '\\u003c')
    .replaceAll('>', '\\u003e')
    .replaceAll('&', '\\u0026')
    .replaceAll('\u2028', '\\u2028')
    .replaceAll('\u2029', '\\u2029');
}

async function fetchBillingSnapshotHtml(
  apiBase: string,
  compact: boolean,
): Promise<{ plansHtml: string; byoHtml: string } | null> {
  const base = apiBase.replace(/\/+$/, '');
  if (!base) return null;
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 3000);
  try {
    const res = await fetch(`${base}/api/v1/billing/plans`, {
      signal: ctrl.signal,
      headers: { Accept: 'application/json' },
    });
    if (!res.ok) return null;
    const data = (await res.json()) as {
      billing_enabled?: boolean;
      donation_min_idr?: number;
      donation_max_idr?: number;
      byo_addon?: {
        enabled?: boolean;
        price_idr?: number;
        billing_period?: string;
      };
      free_plan?: SnapshotPlan;
      plans?: SnapshotPlan[];
    };
    const plans = data.plans ?? [];
    const freePlan = data.free_plan;
    if (plans.length === 0 && !freePlan) return null;
    const colors = new Set(['neutral', 'blue', 'gold', 'emerald', 'violet', 'rose']);
    const byoAddonEnabled = Boolean(data.byo_addon?.enabled && Number(data.byo_addon?.price_idr ?? 0) > 0);
    const renderFeatureItems = (plan: SnapshotPlan) => {
      const vaultGb = Number(plan.vault_quota_gb ?? 0);
      const vault = plan.vault_unlimited
        ? 'Vault Unlimited'
        : vaultGb > 0
          ? `Vault ${vaultGb} GB`
          : 'No server Vault storage';
      const stream = plan.exempt_stream_quota
        ? 'Exempt from daily stream quota'
        : plan.daily_track_quota && plan.daily_track_quota > 0
          ? `Stream quota ${Number(plan.daily_track_quota)} tracks/day`
          : `Streaming ${plan.can_stream ? 'enabled' : 'disabled'}`;
      const dl = `Offline download ${plan.can_download ? 'enabled' : 'disabled'}`;
      const byo = plan.byo_enabled
        ? 'BYO R2 enabled'
        : byoAddonEnabled
          ? 'BYO R2 available as one-time add-on'
          : 'BYO R2 locked';
      return `<ul class="pr-list"><li>${vault}</li><li>${stream}</li><li>${dl}</li><li>${byo}</li></ul>`;
    };
    const freeCard = freePlan
      ? (() => {
          const name = escapeHtml(String(freePlan.name ?? 'Free'));
          const color = freePlan.badge_color && colors.has(freePlan.badge_color) ? freePlan.badge_color : 'neutral';
          const desc = freePlan.description ? `<p class="t-body-sm muted">${escapeHtml(freePlan.description)}</p>` : '';
          const cta = compact ? '' : `<a class="btn btn--secondary btn--block" href="/register">Create Account</a>`;
          return `<article class="card pr-card pr-card--free"><div class="pr-card__head"><span class="tier-chip tier-chip--${color}">${name}</span><h3 class="t-display-sm">${escapeHtml(formatIdr(0))}</h3><span class="t-label-sm muted">free forever · default tier</span></div>${desc}${renderFeatureItems(freePlan)}${cta}</article>`;
        })()
      : '';
    const cards =
      freeCard +
      plans
        .map((plan) => {
          const name = escapeHtml(String(plan.name ?? 'Plan'));
          const color = plan.badge_color && colors.has(plan.badge_color) ? plan.badge_color : 'neutral';
          const price = Number(plan.price_monthly_idr ?? 0);
          const priceLabel = price > 0 ? escapeHtml(formatIdr(price)) : 'Unavailable';
          const desc = plan.description ? `<p class="t-body-sm muted">${escapeHtml(plan.description)}</p>` : '';
          const cta = compact
            ? ''
            : `<a class="btn btn--primary btn--block" href="/app/plans"${!data.billing_enabled || price <= 0 ? ' aria-disabled="true"' : ''}>${!data.billing_enabled ? 'Billing Disabled' : price > 0 ? `Select ${name}` : 'Unavailable'}</a>`;
          return `<article class="card pr-card"><div class="pr-card__head"><span class="tier-chip tier-chip--${color}">${name}</span><h3 class="t-display-sm">${priceLabel}</h3><span class="t-label-sm muted">per month (30 days)</span></div>${desc}${renderFeatureItems(plan)}${cta}</article>`;
        })
        .join('');
    const snapshotJson = escapeJsonForHtml({
      billing_enabled: Boolean(data.billing_enabled),
      donation_min_idr: Number(data.donation_min_idr ?? 0),
      donation_max_idr: Number(data.donation_max_idr ?? 0),
      byo_addon: data.byo_addon ?? undefined,
      free_plan: freePlan ?? undefined,
      plans,
    });
    let byoHtml = '';
    const byoPrice = Number(data.byo_addon?.price_idr ?? 0);
    if (!compact && data.byo_addon?.enabled && byoPrice > 0) {
      const byoPriceLabel = escapeHtml(formatIdr(byoPrice));
      const byoCta = `<a class="btn btn--primary btn--block" href="/app/plans"${!data.billing_enabled ? ' aria-disabled="true"' : ''}>${data.billing_enabled ? `Unlock BYO R2 — ${byoPriceLabel}` : 'Billing Disabled'}</a>`;
      byoHtml = `<article class="card pr-card pr-card--byo"><div class="pr-card__head"><span class="tier-chip tier-chip--emerald">One-Time Add-On · BYO R2</span><h3 class="t-display-sm">${byoPriceLabel}</h3><span class="t-label-sm muted">pay once · lifetime access (no renewal)</span></div><p class="t-body-sm muted">For Free accounts and after a subscription expires: Pro and Premium already include BYO R2 while active. This one-time add-on connects your own Cloudflare R2 bucket permanently, on any tier.</p><ul class="pr-list"><li>Uses your own Cloudflare R2 bucket (zero server storage quota)</li><li>AES-256-GCM encrypted credentials across Web, Desktop, Android &amp; OpenSubsonic</li><li>Stays unlocked permanently regardless of monthly or yearly tier</li></ul>${byoCta}</article>`;
    }
    return {
      plansHtml: `${cards}<script type="application/json" id="billing-snapshot-data">${snapshotJson}</script>`,
      byoHtml,
    };
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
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
    pathname === '/login' ||
    pathname === '/register' ||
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
        async transformIndexHtml(html, ctx) {
          const normalized = ctx.filename.replace(/\\/g, '/');
          const isAppEntry = normalized.endsWith('/app.html');
          const cspContent = isAppEntry ? appCspContent : publicCspContent;
          const metaTag = `<meta http-equiv="Content-Security-Policy" content="${cspContent}" />`;
          const charsetMarker = '<meta charset="utf-8" />';
          let out = html.includes(charsetMarker)
            ? html.replace(charsetMarker, `${charsetMarker}\n    ${metaTag}`)
            : html;

          if (command === 'build' && apiOrigins.length > 0) {
            if (normalized.endsWith('/index.html') && out.includes('<!-- BILLING_SNAPSHOT_SUMMARY -->')) {
              const snap = await fetchBillingSnapshotHtml(apiOrigins[0], true);
              if (snap) out = out.replace('<!-- BILLING_SNAPSHOT_SUMMARY -->', snap.plansHtml);
            } else if (normalized.endsWith('/pricing.html') && out.includes('<!-- BILLING_SNAPSHOT_FULL -->')) {
              const snap = await fetchBillingSnapshotHtml(apiOrigins[0], false);
              if (snap) {
                out = out.replace('<!-- BILLING_SNAPSHOT_FULL -->', snap.plansHtml);
                const emptySlot = '<div id="pricing-byo-addon" class="pr-byo-slot" data-byo-addon hidden></div>';
                if (snap.byoHtml && out.includes(emptySlot)) {
                  out = out.replace(
                    emptySlot,
                    `<div id="pricing-byo-addon" class="pr-byo-slot" data-byo-addon>${snap.byoHtml}</div>`,
                  );
                }
              }
            }
          }
          if (out !== html) {
            return out;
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
