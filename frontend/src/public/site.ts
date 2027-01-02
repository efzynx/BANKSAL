import { animate, hover, inView, press, scroll, stagger } from 'motion';
import { getLang, initLang, safeGetStorage, safeSetStorage, t } from './i18n';

const THEME_KEY = 'banksal-theme';
const EASE = [0.16, 1, 0.3, 1] as const;

let isAuthenticated = false;
const reducedMotion = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches;

function getApiBase(): string {
  const raw = (import.meta.env.VITE_API_BASE as string | undefined) || '';
  return raw.replace(/\/+$/, '');
}

function applyTheme(mode: 'light' | 'dark' | 'system') {
  let meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
  if (!meta) {
    meta = document.createElement('meta');
    meta.name = 'color-scheme';
    document.head.prepend(meta);
  }
  meta.content = mode === 'system' ? 'light dark' : mode;
}

function syncThemeLabel() {
  const btns = document.querySelectorAll<HTMLButtonElement>('[data-theme-toggle]');
  if (btns.length === 0) return;
  const cur = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')?.content;
  const isLight =
    cur === 'light' ||
    (cur !== 'dark' && window.matchMedia('(prefers-color-scheme: light)').matches);
  const label = t(isLight ? 'theme.to_dark' : 'theme.to_light', getLang());
  for (const btn of btns) {
    btn.setAttribute('aria-label', label);
    btn.title = label;
  }
}

function initThemeToggle() {
  const stored = safeGetStorage(THEME_KEY);
  if (stored === 'light' || stored === 'dark') {
    applyTheme(stored);
  }
  syncThemeLabel();
  const btns = document.querySelectorAll<HTMLButtonElement>('[data-theme-toggle]');
  for (const btn of btns) {
    btn.addEventListener('click', () => {
      const cur = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')?.content;
      const currentlyLight =
        cur === 'light' ||
        (cur !== 'dark' && window.matchMedia('(prefers-color-scheme: light)').matches);
      const next: 'light' | 'dark' = currentlyLight ? 'dark' : 'light';
      applyTheme(next);
      safeSetStorage(THEME_KEY, next);
      syncThemeLabel();
      if (!reducedMotion()) {
        const icon = btn.querySelector('svg');
        if (icon) {
          animate(icon, { rotate: [0, 180] }, { duration: 0.46, ease: EASE });
        }
      }
    });
  }
}

function syncAuthCTA() {
  if (!isAuthenticated) return;
  const targets = document.querySelectorAll<HTMLAnchorElement>('[data-auth-cta]');
  for (const el of targets) {
    el.href = '/app/player';
    el.textContent = t('nav.open_app', getLang());
  }
  for (const el of document.querySelectorAll<HTMLAnchorElement>('[data-auth-login]')) {
    el.hidden = true;
  }
}

async function checkSessionCTA() {
  const targets = document.querySelectorAll<HTMLAnchorElement>('[data-auth-cta]');
  if (targets.length === 0) return;
  try {
    const res = await fetch(`${getApiBase()}/api/v1/session`, {
      credentials: 'include',
      headers: { Accept: 'application/json' },
    });
    if (!res.ok) return;
    const data = (await res.json()) as { authenticated?: boolean };
    if (!data?.authenticated) return;
    isAuthenticated = true;
    document.documentElement.dataset.auth = '1';
    syncAuthCTA();
    window.dispatchEvent(new CustomEvent('banksal:auth', { detail: true }));
  } catch {
    // Public pages remain usable when the API is unreachable or cross-origin cookies are absent.
  }
}

function initHeaderState() {
  const header = document.querySelector<HTMLElement>('.site-header');
  if (!header) return;
  const update = () => {
    header.dataset.scrolled = window.scrollY > 12 ? 'true' : 'false';
  };
  update();
  window.addEventListener('scroll', update, { passive: true });

  const mobileMenu = document.querySelector<HTMLDetailsElement>('.mobile-menu');
  if (mobileMenu) {
    for (const link of mobileMenu.querySelectorAll('a')) {
      link.addEventListener('click', () => {
        mobileMenu.open = false;
      });
    }
    document.addEventListener('click', (ev) => {
      if (mobileMenu.open && !mobileMenu.contains(ev.target as Node)) {
        mobileMenu.open = false;
      }
    });
  }
}

function resolveFragmentTarget(rawHash: string): HTMLElement | null {
  if (!rawHash || rawHash === '#' || !rawHash.startsWith('#')) return null;
  let id = rawHash.slice(1);
  try {
    id = decodeURIComponent(id);
  } catch {
    return null;
  }
  return id ? document.getElementById(id) : null;
}

function initMotion() {
  if (reducedMotion()) return;

  const progressBar = document.querySelector<HTMLElement>('.scroll-progress');
  if (progressBar) {
    scroll(animate(progressBar, { scaleX: [0, 1] }, { ease: 'linear' }));
  }

  const hero = document.querySelector<HTMLElement>('.hero');
  if (hero) {
    const desk = hero.querySelector<HTMLElement>('.stage-desk');
    const phone = hero.querySelector<HTMLElement>('.stage-phone');
    if (desk) {
      scroll(animate(desk, { y: [0, 20] }, { ease: 'linear' }), {
        target: hero,
        offset: ['start start', 'end start'],
      });
    }
    if (phone) {
      scroll(animate(phone, { y: [0, -28] }, { ease: 'linear' }), {
        target: hero,
        offset: ['start start', 'end start'],
      });
    }
  }

  const revealEl = (el: HTMLElement) => {
    if (el.dataset.revealed === 'true') return;
    el.dataset.revealed = 'true';
    animate(el, { opacity: [0, 1], y: [30, 0] }, { duration: 0.92, ease: EASE });

    const children = el.querySelectorAll<HTMLElement>(
      '.pipeline-item, .spec-list__item, .phone-tile, .req-item',
    );
    if (children.length > 0) {
      animate(
        children,
        { opacity: [0, 1], y: [18, 0] },
        { duration: 0.68, delay: stagger(0.09, { startDelay: 0.14 }), ease: EASE },
      );
    }
  };

  const revealNodes = document.querySelectorAll<HTMLElement>('[data-reveal]');
  const hashTarget = resolveFragmentTarget(window.location.hash);
  for (const el of revealNodes) {
    const rect = el.getBoundingClientRect();
    const alreadyVisible =
      rect.top < window.innerHeight * 0.88 ||
      el === hashTarget ||
      (hashTarget !== null && el.contains(hashTarget));
    if (alreadyVisible) {
      el.dataset.revealed = 'true';
      continue;
    }
    el.style.opacity = '0';
    el.style.transform = 'translateY(30px)';
    const isTall = el.offsetHeight > window.innerHeight * 0.85;
    inView(
      el,
      () => {
        revealEl(el);
      },
      {
        amount: isTall ? 0.08 : 0.2,
        margin: '0px 0px -12% 0px',
      },
    );
  }

  for (const link of document.querySelectorAll<HTMLAnchorElement>('a[href^="#"]')) {
    link.addEventListener('click', () => {
      const target = resolveFragmentTarget(link.getAttribute('href') ?? '');
      if (target && target.hasAttribute('data-reveal')) {
        revealEl(target);
      }
    });
  }

  hover('.btn:not([aria-disabled="true"])', (el) => {
    animate(el, { y: -2, scale: 1.02 }, { duration: 0.2, ease: EASE });
    return () => {
      animate(el, { y: 0, scale: 1 }, { duration: 0.22, ease: EASE });
    };
  });

  press('.btn:not([aria-disabled="true"])', (el) => {
    animate(el, { scale: 0.96 }, { duration: 0.1, ease: EASE });
    return () => {
      animate(el, { scale: 1 }, { duration: 0.18, ease: EASE });
    };
  });

  hover('.phone-tile', (el) => {
    const baseLift = el.classList.contains('phone-tile--raised') ? -14 : 0;
    animate(el, { y: baseLift - 8 }, { type: 'spring', stiffness: 320, damping: 24 });
    return () => {
      animate(el, { y: baseLift }, { type: 'spring', stiffness: 280, damping: 24 });
    };
  });

  const wbInputs = document.querySelectorAll<HTMLInputElement>('input[name="wb"]');
  for (const input of wbInputs) {
    input.addEventListener('change', () => {
      if (!input.checked) return;
      const key = input.id.replace('wb-', '');
      const panel = document.querySelector<HTMLElement>(`.workbench__panel[data-wb="${key}"]`);
      const note = document.querySelector<HTMLElement>(`.workbench__note[data-wb="${key}"]`);
      if (panel) {
        animate(
          panel,
          { opacity: [0, 1], y: [10, 0], scale: [0.992, 1] },
          { duration: 0.34, ease: EASE },
        );
      }
      if (note) {
        animate(note, { opacity: [0, 1], y: [6, 0] }, { duration: 0.28, ease: EASE });
      }
    });
  }

  for (const btn of document.querySelectorAll<HTMLButtonElement>('[data-set-lang]')) {
    btn.addEventListener('click', () => {
      const main = document.querySelector<HTMLElement>('main');
      if (main) {
        animate(main, { opacity: [0.72, 1] }, { duration: 0.26, ease: EASE });
      }
    });
  }
}

initLang();
initThemeToggle();
initHeaderState();
try {
  initMotion();
} catch {
  // Optional animations must not block session checks or static navigation.
}
void checkSessionCTA();

window.addEventListener('banksal:lang', () => {
  syncThemeLabel();
  syncAuthCTA();
});
