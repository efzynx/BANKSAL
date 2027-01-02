// Router SPA tipis berbasis History API tanpa dependensi tambahan.

export interface RouteState {
  pathname: string;
  search: string;
}

export const router: RouteState = $state({
  pathname: typeof window !== 'undefined' ? window.location.pathname : '/',
  search: typeof window !== 'undefined' ? window.location.search : '',
});

let bound = false;

export function syncRoute() {
  if (typeof window === 'undefined') return;
  router.pathname = window.location.pathname;
  router.search = window.location.search;
}

export function startRouter() {
  if (typeof window === 'undefined' || bound) return;
  bound = true;
  syncRoute();
  window.addEventListener('popstate', syncRoute);
}

export function navigate(to: string, opts?: { replace?: boolean }) {
  if (typeof window === 'undefined') return;
  const url = new URL(to, window.location.origin);
  const full = url.pathname + url.search + url.hash;
  if (opts?.replace) {
    window.history.replaceState(null, '', full);
  } else {
    window.history.pushState(null, '', full);
  }
  router.pathname = url.pathname;
  router.search = url.search;
  if (!url.hash) {
    window.scrollTo?.({ top: 0 });
  }
}

export const LEGACY_APP_REDIRECTS: Record<string, string> = {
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

export function isSafeNext(next: string, disallowPrefix?: string): boolean {
  if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) {
    return false;
  }
  if (next.includes('\n') || next.includes('\r')) return false;
  if (disallowPrefix && (next === disallowPrefix || next.startsWith(`${disallowPrefix}/`) || next.startsWith(`${disallowPrefix}?`))) {
    return false;
  }
  return true;
}

export function normalizeAppNext(raw: string | null | undefined): string | null {
  if (
    !raw ||
    !isSafeNext(raw, '/login') ||
    !isSafeNext(raw, '/register') ||
    !isSafeNext(raw, '/masuk') ||
    !isSafeNext(raw, '/daftar')
  ) {
    return null;
  }
  const parsed = new URL(raw, 'https://banksal.local');
  const mappedPath = LEGACY_APP_REDIRECTS[parsed.pathname] ?? parsed.pathname;
  if (mappedPath === '/app' || !mappedPath.startsWith('/app/')) {
    return null;
  }
  return `${mappedPath}${parsed.search}${parsed.hash}`;
}

export function linkClick(event: MouseEvent, to: string) {
  if (
    event.defaultPrevented ||
    event.button !== 0 ||
    event.metaKey ||
    event.ctrlKey ||
    event.shiftKey ||
    event.altKey
  ) {
    return;
  }
  event.preventDefault();
  navigate(to);
}
