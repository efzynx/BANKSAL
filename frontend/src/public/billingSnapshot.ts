export interface SnapshotPlan {
  slug?: string;
  name?: string;
  badge_color?: string;
  sort_order?: number;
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

export interface SnapshotPayload {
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
}

const ALLOWED_COLORS = new Set(['neutral', 'blue', 'gold', 'emerald', 'violet', 'rose']);

export function escapeHtml(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

export function formatIdr(v: number): string {
  return new Intl.NumberFormat('id-ID', {
    style: 'currency',
    currency: 'IDR',
    maximumFractionDigits: 0,
  }).format(v);
}

export function escapeJsonForHtml(value: unknown): string {
  return JSON.stringify(value)
    .replaceAll('<', '\\u003c')
    .replaceAll('>', '\\u003e')
    .replaceAll('&', '\\u0026')
    .replaceAll('\u2028', '\\u2028')
    .replaceAll('\u2029', '\\u2029');
}

function formatEnglishList(names: string[]): string {
  if (names.length <= 1) return names[0] ?? '';
  if (names.length === 2) return `${names[0]} and ${names[1]}`;
  return `${names.slice(0, -1).join(', ')}, and ${names[names.length - 1]}`;
}

function buildStaticByoDescription(plans: SnapshotPlan[]): string {
  const names = plans
    .filter((p) => Boolean(p.byo_enabled))
    .map((p) => String(p.name ?? '').trim())
    .filter(Boolean);
  if (names.length === 0) {
    return 'Connect your own Cloudflare R2 bucket permanently on any tier, independent of monthly or yearly subscriptions. Subscription-included BYO R2 lasts only while an eligible plan is active.';
  }
  const verb = names.length === 1 ? 'already includes' : 'already include';
  return `For accounts without included BYO R2 and after a subscription expires: ${formatEnglishList(names)} ${verb} BYO R2 while active. This one-time add-on connects your own Cloudflare R2 bucket permanently, on any tier.`;
}

function renderFeatureItems(plan: SnapshotPlan, byoAddonEnabled: boolean): string {
  const vaultGb = Number(plan.vault_quota_gb ?? 0);
  const vault = plan.vault_unlimited
    ? 'Vault Unlimited'
    : vaultGb > 0
      ? `Vault ${vaultGb} GB`
      : 'No server Vault storage';
  const canStream = Boolean(plan.can_stream);
  const stream = !canStream
    ? 'Global catalog: streaming disabled'
    : plan.exempt_stream_quota
      ? 'Global catalog: exempt from daily stream quota'
      : plan.daily_track_quota && plan.daily_track_quota > 0
        ? `Global catalog: stream quota ${Number(plan.daily_track_quota)} tracks/day`
        : 'Global catalog: streaming enabled';
  const dl = canStream && plan.can_download
    ? 'Global catalog: offline download enabled'
    : 'Global catalog: offline download disabled (own Vault always allowed)';
  const byo = plan.byo_enabled
    ? 'BYO R2 enabled'
    : byoAddonEnabled
      ? 'BYO R2 available as one-time add-on'
      : 'BYO R2 locked';
  return `<ul class="pr-list"><li>${vault}</li><li>${stream}</li><li>${dl}</li><li>${byo}</li></ul>`;
}

export function renderBillingSnapshotHtml(
  data: SnapshotPayload,
  compact: boolean,
): { plansHtml: string; byoHtml: string } | null {
  const plans = data.plans ?? [];
  const freePlan = data.free_plan;
  if (plans.length === 0 && !freePlan) return null;

  const byoAddonEnabled = Boolean(data.byo_addon?.enabled && Number(data.byo_addon?.price_idr ?? 0) > 0);

  const freeCard = freePlan
    ? (() => {
        const name = escapeHtml(String(freePlan.name ?? 'Free'));
        const color = freePlan.badge_color && ALLOWED_COLORS.has(freePlan.badge_color) ? freePlan.badge_color : 'neutral';
        const desc = freePlan.description ? `<p class="t-body-sm muted">${escapeHtml(freePlan.description)}</p>` : '';
        const cta = compact
          ? ''
          : `<a class="btn btn--secondary btn--block" href="/register" data-auth-cta>Create Account</a>`;
        return `<article class="card pr-card pr-card--free"><div class="pr-card__head"><span class="tier-chip tier-chip--${color}">${name}</span><h3 class="t-display-sm">${escapeHtml(formatIdr(0))}</h3><span class="t-label-sm muted">free forever · default tier</span></div>${desc}${renderFeatureItems(freePlan, byoAddonEnabled)}${cta}</article>`;
      })()
    : '';

  const cards =
    freeCard +
    plans
      .map((plan) => {
        const name = escapeHtml(String(plan.name ?? 'Plan'));
        const color = plan.badge_color && ALLOWED_COLORS.has(plan.badge_color) ? plan.badge_color : 'neutral';
        const price = Number(plan.price_monthly_idr ?? 0);
        const priceLabel = price > 0 ? escapeHtml(formatIdr(price)) : 'Unavailable';
        const desc = plan.description ? `<p class="t-body-sm muted">${escapeHtml(plan.description)}</p>` : '';
        const cta = compact
          ? ''
          : `<a class="btn btn--primary btn--block" href="/app/plans"${!data.billing_enabled || price <= 0 ? ' aria-disabled="true"' : ''}>${!data.billing_enabled ? 'Billing Disabled' : price > 0 ? `Select ${name}` : 'Unavailable'}</a>`;
        return `<article class="card pr-card"><div class="pr-card__head"><span class="tier-chip tier-chip--${color}">${name}</span><h3 class="t-display-sm">${priceLabel}</h3><span class="t-label-sm muted">per month (30 days)</span></div>${desc}${renderFeatureItems(plan, byoAddonEnabled)}${cta}</article>`;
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
    const byoDesc = escapeHtml(buildStaticByoDescription(plans));
    const byoCta = `<a class="btn btn--primary btn--block" href="/app/plans"${!data.billing_enabled ? ' aria-disabled="true"' : ''}>${data.billing_enabled ? `Unlock BYO R2 — ${byoPriceLabel}` : 'Billing Disabled'}</a>`;
    byoHtml = `<article class="card pr-card pr-card--byo"><div class="pr-card__head"><span class="tier-chip tier-chip--emerald">One-Time Add-On · BYO R2</span><h3 class="t-display-sm">${byoPriceLabel}</h3><span class="t-label-sm muted">pay once · lifetime access (no renewal)</span></div><p class="t-body-sm muted">${byoDesc}</p><ul class="pr-list"><li>Uses your own Cloudflare R2 bucket (zero server storage quota)</li><li>AES-256-GCM encrypted credentials across Web, Desktop, Android &amp; OpenSubsonic</li><li>Stays unlocked permanently regardless of monthly or yearly tier</li></ul>${byoCta}</article>`;
  }

  return {
    plansHtml: `${cards}<script type="application/json" id="billing-snapshot-data">${snapshotJson}</script>`,
    byoHtml,
  };
}

export function replaceLiteral(source: string, marker: string, value: string): string {
  if (!source.includes(marker)) return source;
  return source.replace(marker, () => value);
}
