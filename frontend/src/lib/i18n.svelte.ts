export type AppLang = 'en' | 'id';

export const LANG_KEY = 'banksal-lang';

function readInitialLang(): AppLang {
  if (typeof window === 'undefined') return 'en';
  try {
    const qp = new URLSearchParams(window.location.search).get('lang');
    if (qp === 'id' || qp === 'en') {
      try {
        window.localStorage.setItem(LANG_KEY, qp);
      } catch {
        // Ignore storage write errors in restricted browsing contexts.
      }
      return qp;
    }
    const stored = window.localStorage.getItem(LANG_KEY);
    return stored === 'id' ? 'id' : 'en';
  } catch {
    return 'en';
  }
}

export const i18n = $state<{ lang: AppLang }>({ lang: readInitialLang() });

let initialized = false;

export function initAppLang(): void {
  const initial = readInitialLang();
  i18n.lang = initial;
  if (typeof document !== 'undefined') {
    document.documentElement.lang = initial;
  }
  if (initialized || typeof window === 'undefined') return;
  initialized = true;

  window.addEventListener('storage', (e) => {
    if (e.key !== LANG_KEY) return;
    const next: AppLang = e.newValue === 'id' ? 'id' : 'en';
    if (i18n.lang !== next) {
      i18n.lang = next;
      document.documentElement.lang = next;
    }
  });

  window.addEventListener('banksal:lang', (e) => {
    const detail = (e as CustomEvent<string>).detail;
    const next: AppLang = detail === 'id' ? 'id' : 'en';
    if (i18n.lang !== next) {
      i18n.lang = next;
      document.documentElement.lang = next;
    }
  });
}

export function setLang(next: AppLang): void {
  i18n.lang = next;
  if (typeof window !== 'undefined') {
    try {
      window.localStorage.setItem(LANG_KEY, next);
    } catch {
      // Ignore storage write errors in restricted browsing contexts.
    }
    document.documentElement.lang = next;
    window.dispatchEvent(new CustomEvent('banksal:lang', { detail: next }));
  }
}

export function tr(en: string, id: string): string {
  return i18n.lang === 'id' ? id : en;
}

export function dateLocale(): string {
  return i18n.lang === 'id' ? 'id-ID' : 'en-US';
}
