// Manajemen Dual Theme BANKSAL v2 (Dark Matte Warm Hi-Fi Hardware <-> Light Retro Sage/Silver)
// Mengikuti standar modern-web-guidance `dark-mode-toggle`:
// - <meta name="color-scheme"> bertindak sebagai sumber kebenaran CSS `light-dark()`.
// - Nilai tersimpan di localStorage: "dark", "light", atau tidak ada ("light dark" / ikut sistem).
// - Tombol cepat 2-status memilih kebalikan skema yang sedang tampil, dan menghapus
//   entri localStorage bila kembali cocok dengan preferensi OS.

export type ThemePreference = 'system' | 'dark' | 'light';

const STORAGE_KEY = 'color-scheme';
const DEPTH_AURA_KEY = 'banksal_depth_aura';

export interface ThemeState {
  preference: ThemePreference;
  resolved: 'dark' | 'light';
  depthAura: boolean;
}

function getSystemScheme(): 'dark' | 'light' {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return 'dark';
  }
  return window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

function readStoredPreference(): ThemePreference {
  if (typeof window === 'undefined') return 'dark';
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === 'dark' || raw === 'light') return raw;
  } catch {
    // Abaikan bila storage diblokir browser.
  }
  return 'system';
}

function readStoredDepthAura(): boolean {
  if (typeof window === 'undefined') return true;
  try {
    return window.localStorage.getItem(DEPTH_AURA_KEY) !== '0';
  } catch {
    return true;
  }
}

function resolveScheme(pref: ThemePreference): 'dark' | 'light' {
  return pref === 'system' ? getSystemScheme() : pref;
}

export const themeState: ThemeState = $state({
  preference: 'system',
  resolved: 'dark',
  depthAura: true,
});

function syncDocumentMeta(pref: ThemePreference) {
  if (typeof document === 'undefined') return;
  const content = pref === 'system' ? 'light dark' : pref;
  let meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
  if (!meta) {
    meta = document.createElement('meta');
    meta.name = 'color-scheme';
    document.head.appendChild(meta);
  }
  meta.content = content;
  const resolved = resolveScheme(pref);
  document.documentElement.dataset.theme = resolved;
  const themeColor = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (themeColor) {
    themeColor.content = resolved === 'light' ? '#d7e0dc' : '#0c0c0e';
  }
  themeState.preference = pref;
  themeState.resolved = resolved;
}

let initialized = false;

export function initTheme() {
  const pref = readStoredPreference();
  themeState.depthAura = readStoredDepthAura();
  syncDocumentMeta(pref);
  if (initialized || typeof window === 'undefined') return;
  initialized = true;

  // Sinkronkan antar tab saat localStorage berubah.
  window.addEventListener('storage', (ev) => {
    if (ev.key === STORAGE_KEY) {
      syncDocumentMeta(readStoredPreference());
    } else if (ev.key === DEPTH_AURA_KEY) {
      themeState.depthAura = readStoredDepthAura();
    }
  });

  // Perbarui tampilan saat OS berpindah terang/gelap (tanpa pernah menghapus override user).
  if (typeof window.matchMedia === 'function') {
    const mql = window.matchMedia('(prefers-color-scheme: light)');
    const onChange = () => {
      if (themeState.preference === 'system') {
        syncDocumentMeta('system');
      }
    };
    if (typeof mql.addEventListener === 'function') {
      mql.addEventListener('change', onChange);
    }
  }
}

export function setThemePreference(pref: ThemePreference) {
  try {
    if (pref === 'system') {
      window.localStorage.removeItem(STORAGE_KEY);
    } else {
      window.localStorage.setItem(STORAGE_KEY, pref);
    }
  } catch {
    // Tetap terapkan di memori walau localStorage tidak tersedia.
  }
  syncDocumentMeta(pref);
}

// Toggle cepat 2-status sesuai modern-web-guidance:
// memilih kebalikan skema yang sedang tampil, dan menghapus override jika kembali ke sistem.
export function toggleTheme() {
  const currentRendered = themeState.resolved;
  const target: 'dark' | 'light' = currentRendered === 'dark' ? 'light' : 'dark';
  const sys = getSystemScheme();
  if (target === sys) {
    setThemePreference('system');
  } else {
    setThemePreference(target);
  }
}

export function setDepthAura(enabled: boolean) {
  themeState.depthAura = enabled;
  if (typeof window === 'undefined') return;
  try {
    if (enabled) {
      window.localStorage.removeItem(DEPTH_AURA_KEY);
    } else {
      window.localStorage.setItem(DEPTH_AURA_KEY, '0');
    }
  } catch {
    // Abaikan bila localStorage dibatasi browser.
  }
}

export function toggleDepthAura() {
  setDepthAura(!themeState.depthAura);
}
