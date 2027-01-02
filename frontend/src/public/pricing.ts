import { animate, hover, stagger } from 'motion';
import { getLang, t, type Lang } from './i18n';

interface BillingPlan {
  slug: string;
  name: string;
  badge_color?: string;
  sort_order?: number;
  description?: string;
  price_monthly_idr: number;
  price_yearly_idr: number;
  can_stream: boolean;
  can_download: boolean;
  exempt_stream_quota: boolean;
  daily_track_quota?: number;
  byo_enabled: boolean;
  vault_quota_gb: number;
  vault_unlimited: boolean;
}

interface BillingBYOAddon {
  enabled: boolean;
  price_idr: number;
  billing_period?: string;
}

interface BillingPlansResponse {
  billing_enabled: boolean;
  active_providers?: string[];
  donation_min_idr?: number;
  donation_max_idr?: number;
  byo_addon?: BillingBYOAddon;
  free_plan?: BillingPlan;
  plans?: BillingPlan[];
}

interface BillingChannel {
  code: string;
  provider?: string;
  name: string;
  type?: string;
}

interface BillingChannelsResponse {
  billing_enabled: boolean;
  channels?: BillingChannel[];
}

const ALLOWED_COLORS = new Set(['neutral', 'blue', 'gold', 'emerald', 'violet', 'rose']);
const EASE = [0.22, 1, 0.36, 1] as const;
const reducedMotion = () =>
  typeof window === 'undefined' || typeof window.matchMedia !== 'function'
    ? true
    : window.matchMedia('(prefers-reduced-motion: reduce)').matches;

function getApiBase(): string {
  const raw = (import.meta.env.VITE_API_BASE as string | undefined) || '';
  return raw.replace(/\/+$/, '');
}

function fmtIDR(v: number): string {
  return new Intl.NumberFormat('id-ID', {
    style: 'currency',
    currency: 'IDR',
    maximumFractionDigits: 0,
  }).format(v);
}

function makeEl<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  className?: string,
  text?: string,
): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  if (className) el.className = className;
  if (text !== undefined) el.textContent = text;
  return el;
}

function bindCardHover(cards: NodeListOf<HTMLElement>) {
  if (reducedMotion()) return;
  hover(Array.from(cards), (el) => {
    animate(el, { y: -4 }, { type: 'spring', stiffness: 320, damping: 26 });
    return () => {
      animate(el, { y: 0 }, { type: 'spring', stiffness: 280, damping: 26 });
    };
  });
}

function formatTierList(names: string[], lang: Lang): string {
  if (names.length <= 1) return names[0] ?? '';
  const conj = lang === 'id' ? 'dan' : 'and';
  if (names.length === 2) return `${names[0]} ${conj} ${names[1]}`;
  const sep = lang === 'id' ? ` ${conj} ` : `, ${conj} `;
  return `${names.slice(0, -1).join(', ')}${sep}${names[names.length - 1]}`;
}

export function buildBYODescription(plans: BillingPlan[], lang: Lang): string {
  const byoTierNames = plans
    .filter((p) => Boolean(p.byo_enabled))
    .map((p) => p.name.trim())
    .filter(Boolean);
  if (byoTierNames.length === 0) {
    return t('pricing.byo_desc', lang);
  }
  const key = byoTierNames.length === 1 ? 'pricing.byo_desc_with_tier' : 'pricing.byo_desc_with_tiers';
  return t(key, lang, { tiers: formatTierList(byoTierNames, lang) });
}

export function buildPlanFeatureTexts(plan: BillingPlan, lang: Lang, byoAddonEnabled: boolean): string[] {
  const items: string[] = [];
  const vaultText = plan.vault_unlimited
    ? t('pricing.vault_unlimited', lang)
    : plan.vault_quota_gb > 0
      ? t('pricing.vault_gb', lang, { n: plan.vault_quota_gb })
      : t('pricing.vault_none', lang);
  items.push(vaultText);

  if (!plan.can_stream) {
    items.push(t('pricing.stream_off', lang));
  } else if (plan.exempt_stream_quota) {
    items.push(t('pricing.stream_exempt', lang));
  } else if (plan.daily_track_quota && plan.daily_track_quota > 0) {
    items.push(t('pricing.stream_quota', lang, { n: plan.daily_track_quota }));
  } else {
    items.push(t('pricing.stream_on', lang));
  }

  const canDownloadCatalog = Boolean(plan.can_stream && plan.can_download);
  items.push(t(canDownloadCatalog ? 'pricing.dl_on' : 'pricing.dl_off', lang));
  items.push(
    t(plan.byo_enabled ? 'pricing.byo_on' : byoAddonEnabled ? 'pricing.byo_addon_hint' : 'pricing.byo_off', lang),
  );
  return items;
}

function appendPlanFeatures(list: HTMLElement, plan: BillingPlan, lang: Lang, byoAddonEnabled: boolean) {
  for (const text of buildPlanFeatureTexts(plan, lang, byoAddonEnabled)) {
    list.append(makeEl('li', undefined, text));
  }
}

function isVisitorSignedIn(): boolean {
  return typeof document !== 'undefined' && document.documentElement.dataset.auth === '1';
}

function syncFreeCta(btn: HTMLAnchorElement, lang: Lang) {
  const signedIn = isVisitorSignedIn();
  btn.setAttribute('data-auth-cta', '');
  btn.href = signedIn ? '/app/player' : '/register';
  btn.textContent = t(signedIn ? 'nav.open_app' : 'nav.signup', lang);
}

export function renderPlanCards(
  container: HTMLElement,
  plans: BillingPlan[],
  billingEnabled: boolean,
  period: 'monthly' | 'yearly',
  compact: boolean,
  lang: Lang,
  shouldAnimate: boolean,
  byoAddonEnabled = false,
  freePlan?: BillingPlan,
) {
  container.replaceChildren();

  if (plans.length === 0 && !freePlan) {
    const empty = makeEl('div', 'card');
    empty.append(makeEl('p', 'muted', t('pricing.empty', lang)));
    container.append(empty);
    return;
  }

  if (freePlan) {
    const article = makeEl('article', 'card pr-card pr-card--free');
    const head = makeEl('div', 'pr-card__head');
    const color = freePlan.badge_color && ALLOWED_COLORS.has(freePlan.badge_color) ? freePlan.badge_color : 'neutral';
    head.append(makeEl('span', `tier-chip tier-chip--${color}`, freePlan.name));
    head.append(makeEl('h3', 't-display-sm', fmtIDR(0)));
    head.append(makeEl('span', 't-label-sm muted', t('pricing.free_forever', lang)));
    article.append(head);

    if (freePlan.description) {
      article.append(makeEl('p', 't-body-sm muted', freePlan.description));
    }

    const list = makeEl('ul', 'pr-list');
    appendPlanFeatures(list, freePlan, lang, byoAddonEnabled);
    article.append(list);

    if (!compact) {
      const btn = makeEl('a', 'btn btn--secondary btn--block');
      syncFreeCta(btn, lang);
      article.append(btn);
    }

    container.append(article);
  }

  for (const plan of plans) {
    const article = makeEl('article', 'card pr-card');
    const head = makeEl('div', 'pr-card__head');
    const color = plan.badge_color && ALLOWED_COLORS.has(plan.badge_color) ? plan.badge_color : 'neutral';
    head.append(makeEl('span', `tier-chip tier-chip--${color}`, plan.name));

    const price = period === 'yearly' ? plan.price_yearly_idr : plan.price_monthly_idr;
    head.append(makeEl('h3', 't-display-sm', price > 0 ? fmtIDR(price) : t('pricing.unavailable', lang)));
    head.append(
      makeEl(
        'span',
        't-label-sm muted',
        period === 'yearly' ? t('pricing.per_year', lang) : t('pricing.per_month', lang),
      ),
    );
    article.append(head);

    if (period === 'yearly' && plan.price_monthly_idr > 0 && plan.price_yearly_idr > 0) {
      const saving = plan.price_monthly_idr * 12 - plan.price_yearly_idr;
      if (saving > 0) {
        article.append(
          makeEl('p', 't-body-sm pr-save', t('pricing.yearly_save', lang, { amount: fmtIDR(saving) })),
        );
      }
    }

    if (plan.description) {
      article.append(makeEl('p', 't-body-sm muted', plan.description));
    }

    const list = makeEl('ul', 'pr-list');
    appendPlanFeatures(list, plan, lang, byoAddonEnabled);
    article.append(list);

    if (!compact) {
      const btn = makeEl('a', 'btn btn--primary btn--block', `${t('pricing.select', lang)} ${plan.name}`);
      btn.href = '/app/plans';
      if (!billingEnabled || price <= 0) {
        btn.setAttribute('aria-disabled', 'true');
        btn.textContent = !billingEnabled ? t('pricing.disabled_btn', lang) : t('pricing.unavailable', lang);
      }
      article.append(btn);
    }

    container.append(article);
  }

  const cards = container.querySelectorAll<HTMLElement>('.pr-card');
  bindCardHover(cards);
  if (shouldAnimate && !reducedMotion() && cards.length > 0) {
    animate(
      cards,
      { opacity: [0, 1], y: [14, 0] },
      { duration: 0.34, delay: stagger(0.05), ease: EASE },
    );
  }
}

function renderBYOAddonCard(
  slot: HTMLElement | null,
  addon: BillingBYOAddon | undefined,
  billingEnabled: boolean,
  lang: Lang,
  plans: BillingPlan[],
) {
  if (!slot) return;
  slot.replaceChildren();
  if (!addon?.enabled || !addon.price_idr || addon.price_idr <= 0) {
    slot.hidden = true;
    return;
  }
  slot.hidden = false;
  const article = makeEl('article', 'card pr-card pr-card--byo');
  const head = makeEl('div', 'pr-card__head');
  head.append(makeEl('span', 'tier-chip tier-chip--emerald', t('pricing.byo_badge', lang)));
  head.append(makeEl('h3', 't-display-sm', fmtIDR(addon.price_idr)));
  head.append(makeEl('span', 't-label-sm muted', t('pricing.byo_once', lang)));
  article.append(head);
  article.append(makeEl('p', 't-body-sm muted', buildBYODescription(plans, lang)));

  const list = makeEl('ul', 'pr-list');
  list.append(makeEl('li', undefined, t('pricing.byo_f1', lang)));
  list.append(makeEl('li', undefined, t('pricing.byo_f2', lang)));
  list.append(makeEl('li', undefined, t('pricing.byo_f3', lang)));
  article.append(list);

  const btn = makeEl(
    'a',
    'btn btn--primary btn--block',
    billingEnabled ? `${t('pricing.byo_cta', lang)} — ${fmtIDR(addon.price_idr)}` : t('pricing.disabled_btn', lang),
  );
  btn.href = '/app/plans';
  if (!billingEnabled) {
    btn.setAttribute('aria-disabled', 'true');
  }
  article.append(btn);
  slot.append(article);
  bindCardHover(slot.querySelectorAll<HTMLElement>('.pr-card'));
}

async function initPricing() {
  const container = document.querySelector<HTMLElement>('[data-plans-grid]');
  if (!container) return;

  const compact = container.dataset.plansMode === 'summary';
  const byoSlot = document.querySelector<HTMLElement>('[data-byo-addon]');
  const statusEl = document.querySelector<HTMLElement>('[data-billing-status]');
  const donationEl = document.querySelector<HTMLElement>('[data-donation-range]');
  const channelsEl = document.querySelector<HTMLElement>('[data-channels-list]');
  const toggleBtns = document.querySelectorAll<HTMLButtonElement>('[data-period]');

  let currentPeriod: 'monthly' | 'yearly' = 'monthly';
  let loadedPlans: BillingPlan[] = [];
  let loadedFreePlan: BillingPlan | undefined;
  let loadedBYOAddon: BillingBYOAddon | undefined;
  let loadedEnabled = false;
  let donationMin = 0;
  let donationMax = 0;
  let channelNames: string[] | null = null;
  let channelsEnabled = false;

  const syncMetaText = (lang: Lang) => {
    if (statusEl && !loadedEnabled && loadedPlans.length > 0) {
      statusEl.hidden = false;
      statusEl.textContent = t('pricing.disabled_notice', lang);
    }
    if (donationEl && donationMin > 0 && donationMax > 0) {
      donationEl.textContent = t('pricing.don_range', lang, {
        min: fmtIDR(donationMin),
        max: fmtIDR(donationMax),
      });
    }
    if (channelsEl && channelNames !== null) {
      if (channelNames.length > 0) {
        channelsEl.textContent = t('pricing.pay_channels_active', lang, {
          list: channelNames.join(', '),
        });
      } else {
        channelsEl.textContent = t(
          channelsEnabled ? 'pricing.pay_channels_app' : 'pricing.pay_channels_none',
          lang,
        );
      }
    }
  };

  bindCardHover(container.querySelectorAll<HTMLElement>('.pr-card'));

  const readSnapshotFallback = (): BillingPlansResponse | null => {
    const el = document.getElementById('billing-snapshot-data');
    if (!el || !el.textContent) return null;
    try {
      return JSON.parse(el.textContent) as BillingPlansResponse;
    } catch {
      return null;
    }
  };

  const base = getApiBase();
  try {
    const res = await fetch(`${base}/api/v1/billing/plans`, {
      headers: { Accept: 'application/json' },
    });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = (await res.json()) as BillingPlansResponse;
    loadedPlans = data.plans ?? [];
    loadedFreePlan = data.free_plan;
    loadedBYOAddon = data.byo_addon;
    loadedEnabled = Boolean(data.billing_enabled);
    donationMin = data.donation_min_idr ?? 0;
    donationMax = data.donation_max_idr ?? 0;

    const lang = getLang();
    renderPlanCards(
      container,
      loadedPlans,
      loadedEnabled,
      currentPeriod,
      compact,
      lang,
      true,
      Boolean(loadedBYOAddon?.enabled),
      loadedFreePlan,
    );
    if (!compact) renderBYOAddonCard(byoSlot, loadedBYOAddon, loadedEnabled, lang, loadedPlans);
    syncMetaText(lang);
  } catch {
    const snap = readSnapshotFallback();
    if (snap && ((Array.isArray(snap.plans) && snap.plans.length > 0) || snap.free_plan)) {
      loadedPlans = snap.plans ?? [];
      loadedFreePlan = snap.free_plan;
      loadedBYOAddon = snap.byo_addon;
      loadedEnabled = Boolean(snap.billing_enabled);
      donationMin = snap.donation_min_idr ?? 0;
      donationMax = snap.donation_max_idr ?? 0;
      const lang = getLang();
      renderPlanCards(
        container,
        loadedPlans,
        loadedEnabled,
        currentPeriod,
        compact,
        lang,
        false,
        Boolean(loadedBYOAddon?.enabled),
        loadedFreePlan,
      );
      if (!compact) renderBYOAddonCard(byoSlot, loadedBYOAddon, loadedEnabled, lang, loadedPlans);
      syncMetaText(lang);
    } else if (!container.hasChildNodes()) {
      const card = makeEl('div', 'card');
      card.append(makeEl('p', 'muted', t('pricing.error', getLang())));
      container.append(card);
    }
  }

  for (const btn of toggleBtns) {
    btn.addEventListener('click', () => {
      const next = btn.dataset.period === 'yearly' ? 'yearly' : 'monthly';
      if (next === currentPeriod) return;
      currentPeriod = next;
      for (const b of toggleBtns) {
        const active = b.dataset.period === currentPeriod;
        b.classList.toggle('is-active', active);
        b.setAttribute('aria-selected', String(active));
      }
      if (loadedPlans.length > 0 || loadedFreePlan) {
        renderPlanCards(
          container,
          loadedPlans,
          loadedEnabled,
          currentPeriod,
          compact,
          getLang(),
          true,
          Boolean(loadedBYOAddon?.enabled),
          loadedFreePlan,
        );
      }
    });
  }

  window.addEventListener('banksal:lang', (ev) => {
    const lang = (ev as CustomEvent<Lang>).detail || getLang();
    if (loadedPlans.length > 0 || loadedFreePlan) {
      renderPlanCards(
        container,
        loadedPlans,
        loadedEnabled,
        currentPeriod,
        compact,
        lang,
        true,
        Boolean(loadedBYOAddon?.enabled),
        loadedFreePlan,
      );
    }
    if (!compact) renderBYOAddonCard(byoSlot, loadedBYOAddon, loadedEnabled, lang, loadedPlans);
    syncMetaText(lang);
  });

  window.addEventListener('banksal:auth', () => {
    const lang = getLang();
    for (const btn of container.querySelectorAll<HTMLAnchorElement>('.pr-card--free [data-auth-cta]')) {
      syncFreeCta(btn, lang);
    }
  });

  if (channelsEl) {
    try {
      const res = await fetch(`${base}/api/v1/billing/channels`, {
        headers: { Accept: 'application/json' },
      });
      if (!res.ok) return;
      const data = (await res.json()) as BillingChannelsResponse;
      channelsEnabled = Boolean(data.billing_enabled);
      channelNames = Array.from(new Set((data.channels ?? []).map((c) => c.name || c.code)));
      syncMetaText(getLang());
    } catch {
      // Keep static fallback copy if channel lookup fails.
    }
  }
}

void initPricing();
