import { describe, expect, it, beforeEach } from 'vitest';
import { renderBillingSnapshotHtml, replaceLiteral, type SnapshotPayload } from './billingSnapshot';
import { buildBYODescription, buildPlanFeatureTexts, renderPlanCards } from './pricing';

describe('billingSnapshot & public pricing helpers', () => {
  beforeEach(() => {
    delete document.documentElement.dataset.auth;
    document.body.innerHTML = '';
  });
  it('preserves literal dollar replacement tokens ($&, $$, $\') in free plan HTML and embedded JSON', () => {
    const payload: SnapshotPayload = {
      billing_enabled: true,
      free_plan: {
        slug: 'free',
        name: "Free $& $$ $'",
        badge_color: 'neutral',
        description: "Keep $& and $' intact with $0 cost.",
        can_stream: true,
        can_download: false,
        exempt_stream_quota: false,
        daily_track_quota: 120,
        byo_enabled: false,
        vault_quota_gb: 1,
        vault_unlimited: false,
      },
      plans: [],
    };

    const snap = renderBillingSnapshotHtml(payload, false);
    expect(snap).not.toBeNull();
    const template = '<div id="pricing-plans"><!-- BILLING_SNAPSHOT_FULL --></div>';
    const rendered = replaceLiteral(template, '<!-- BILLING_SNAPSHOT_FULL -->', snap!.plansHtml);

    expect(rendered).toContain("Free $&amp; $$ $&#39;");
    expect(rendered).toContain("Keep $&amp; and $&#39; intact with $0 cost.");
    expect(rendered).not.toContain('<!-- BILLING_SNAPSHOT_FULL -->');
    expect(rendered).toContain('data-auth-cta');

    const jsonMatch = rendered.match(/<script type="application\/json" id="billing-snapshot-data">([\s\S]*?)<\/script>/);
    expect(jsonMatch).not.toBeNull();
    const parsed = JSON.parse(jsonMatch![1]);
    expect(parsed.free_plan.name).toBe("Free $& $$ $'");
    expect(parsed.free_plan.description).toBe("Keep $& and $' intact with $0 cost.");
  });

  it('checks can_stream before exempt_stream_quota and can_download and scopes download text to Global catalog', () => {
    const blockedButExempt = {
      slug: 'restricted',
      name: 'Restricted',
      price_monthly_idr: 0,
      price_yearly_idr: 0,
      can_stream: false,
      can_download: true,
      exempt_stream_quota: true,
      daily_track_quota: 0,
      byo_enabled: false,
      vault_quota_gb: 1,
      vault_unlimited: false,
    };

    const featuresEn = buildPlanFeatureTexts(blockedButExempt, 'en', true);
    expect(featuresEn).toEqual([
      'Vault 1 GB',
      'Global catalog: streaming disabled',
      'Global catalog: offline download disabled (own Vault always allowed)',
      'BYO R2 available as one-time add-on',
    ]);

    const featuresId = buildPlanFeatureTexts(blockedButExempt, 'id', true);
    expect(featuresId).toEqual([
      'Vault 1 GB',
      'Katalog Global: stream nonaktif',
      'Katalog Global: unduh offline nonaktif (Vault sendiri tetap bisa)',
      'BYO R2 tersedia via add-on sekali bayar',
    ]);

    const snap = renderBillingSnapshotHtml({ billing_enabled: true, free_plan: blockedButExempt, plans: [] }, false);
    expect(snap!.plansHtml).toContain('Global catalog: streaming disabled');
    expect(snap!.plansHtml).toContain('Global catalog: offline download disabled (own Vault always allowed)');
    expect(snap!.plansHtml).not.toContain('exempt from daily stream quota');
  });

  it('derives BYO R2 add-on copy dynamically from plans with byo_enabled instead of hardcoding tier names', () => {
    const renamedPlans = [
      {
        slug: 'studio',
        name: 'Studio',
        price_monthly_idr: 15000,
        price_yearly_idr: 150000,
        can_stream: true,
        can_download: true,
        exempt_stream_quota: false,
        byo_enabled: true,
        vault_quota_gb: 15,
        vault_unlimited: false,
      },
      {
        slug: 'master',
        name: 'Master',
        price_monthly_idr: 30000,
        price_yearly_idr: 300000,
        can_stream: true,
        can_download: true,
        exempt_stream_quota: true,
        byo_enabled: false,
        vault_quota_gb: 40,
        vault_unlimited: false,
      },
    ];

    expect(buildBYODescription(renamedPlans, 'en')).toContain('Studio already includes BYO R2 while active');
    expect(buildBYODescription(renamedPlans, 'en')).not.toContain('Pro and Premium');
    expect(buildBYODescription(renamedPlans, 'id')).toContain('Studio sudah termasuk BYO R2 selama aktif');

    const noByoPlans = renamedPlans.map((p) => ({ ...p, byo_enabled: false }));
    expect(buildBYODescription(noByoPlans, 'en')).toContain('Subscription-included BYO R2 lasts only while an eligible plan is active.');
    expect(buildBYODescription(noByoPlans, 'id')).toContain('Akses BYO R2 bawaan paket hanya berlaku selama paket yang menyertakannya masih aktif.');

    const snap = renderBillingSnapshotHtml(
      {
        billing_enabled: true,
        byo_addon: { enabled: true, price_idr: 10000, billing_period: 'once' },
        plans: renamedPlans,
      },
      false,
    );
    expect(snap!.byoHtml).toContain('Studio already includes BYO R2 while active');
    expect(snap!.byoHtml).not.toContain('Pro and Premium');
  });

  it('syncs Free card CTA with signed-in session state across re-renders', () => {
    const container = document.createElement('div');
    document.body.append(container);
    const freePlan = {
      slug: 'free',
      name: 'Free',
      price_monthly_idr: 0,
      price_yearly_idr: 0,
      can_stream: true,
      can_download: false,
      exempt_stream_quota: false,
      daily_track_quota: 120,
      byo_enabled: false,
      vault_quota_gb: 1,
      vault_unlimited: false,
    };

    renderPlanCards(container, [], true, 'monthly', false, 'en', false, true, freePlan);
    const signedOutBtn = container.querySelector<HTMLAnchorElement>('.pr-card--free [data-auth-cta]');
    expect(signedOutBtn?.getAttribute('href')).toBe('/register');
    expect(signedOutBtn?.textContent).toBe('Create Account');

    document.documentElement.dataset.auth = '1';
    renderPlanCards(container, [], true, 'yearly', false, 'id', false, true, freePlan);
    const signedInBtn = container.querySelector<HTMLAnchorElement>('.pr-card--free [data-auth-cta]');
    expect(signedInBtn?.getAttribute('href')).toBe('/app/player');
    expect(signedInBtn?.textContent).toBe('Buka Aplikasi');
  });
});
