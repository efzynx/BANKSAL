import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import PricingPage from './PricingPage.svelte';
import { session } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

function jsonRes(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('PricingPage BYO R2 one-time add-on', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.localStorage.clear();
    setLang('en');
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 100000001, username: 'alice', display: 'Alice', role: 'member', email: 'alice@example.com' };
  });

  function stubBillingApis(subOverride: Record<string, unknown> = {}) {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/billing/plans')) {
        return Promise.resolve(
          jsonRes({
            billing_enabled: true,
            active_providers: ['qris_manual'],
            donation_min_idr: 10000,
            donation_max_idr: 10000000,
            byo_addon: {
              enabled: true,
              price_idr: 149000,
              billing_period: 'once',
            },
            plans: [
              {
                slug: 'pro',
                name: 'Pro',
                badge_color: 'blue',
                sort_order: 20,
                description: 'Server Vault plan',
                price_monthly_idr: 30000,
                price_yearly_idr: 300000,
                can_stream: true,
                can_download: true,
                exempt_stream_quota: false,
                byo_enabled: false,
                vault_quota_gb: 10,
                vault_unlimited: false,
              },
            ],
          }),
        );
      }
      if (url.includes('/api/v1/billing/channels')) {
        return Promise.resolve(
          jsonRes({
            billing_enabled: true,
            channels: [{ code: 'qris_manual', provider: 'qris_manual', name: 'Direct QRIS', type: 'qris' }],
          }),
        );
      }
      if (url.includes('/api/v1/billing/subscription')) {
        return Promise.resolve(
          jsonRes({
            billing_enabled: true,
            is_owner: false,
            tier: 'free',
            tier_name: 'Free',
            tier_color: 'neutral',
            tier_source: 'manual',
            access_active: true,
            in_grace: false,
            byo_active: false,
            byo_purchased: false,
            byo_purchased_at: 0,
            byo_permanent: false,
            byo_source: 'none',
            subscription: null,
            ...subOverride,
          }),
        );
      }
      if (url.includes('/api/v1/billing/orders')) {
        return Promise.resolve(jsonRes({ orders: [] }));
      }
      return Promise.resolve(jsonRes({}));
    });
  }

  it('renders BYO R2 one-time unlock card with exact price and opens checkout modal', async () => {
    const user = userEvent.setup();
    stubBillingApis();

    render(PricingPage);

    const unlockBtn = await screen.findByRole('button', { name: /Unlock BYO R2 — Rp\s*149\.000/i });
    expect(unlockBtn).toBeEnabled();
    expect(screen.getByText(/BYO R2 via One-Time Add-On/i)).toBeInTheDocument();

    await user.click(unlockBtn);
    expect(await screen.findByRole('heading', { name: /BYO R2 Storage \(Lifetime Unlock\)/i })).toBeInTheDocument();
  });

  it('disables BYO R2 button once permanently purchased', async () => {
    stubBillingApis({
      byo_active: true,
      byo_purchased: true,
      byo_purchased_at: 1798816000,
      byo_permanent: true,
      byo_source: 'lifetime',
    });

    render(PricingPage);

    const unlockedBtn = await screen.findByRole('button', { name: /BYO R2 Unlocked/i });
    expect(unlockedBtn).toBeDisabled();
    expect(screen.getByText(/Lifetime access unlocked on/i)).toBeInTheDocument();
  });

  it('allows keeping BYO R2 permanently when currently only included in an active tier', async () => {
    stubBillingApis({
      tier: 'pro',
      tier_name: 'Pro',
      tier_source: 'subscription',
      byo_active: true,
      byo_purchased: false,
      byo_permanent: false,
      byo_source: 'tier',
    });

    render(PricingPage);

    const keepBtn = await screen.findByRole('button', { name: /Keep Permanently — Rp\s*149\.000/i });
    expect(keepBtn).toBeEnabled();
  });

  it('blocks BYO R2 checkout and shows retry when subscription status fails to load', async () => {
    stubBillingApis();
    const baseImpl = fetchMock.getMockImplementation()!;
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).includes('/api/v1/billing/subscription')) {
        return Promise.resolve(new Response('error', { status: 500 }));
      }
      return baseImpl(input, init);
    });

    render(PricingPage);

    expect(await screen.findByRole('button', { name: /Retry Status/i })).toBeEnabled();
    expect(screen.queryByRole('button', { name: /Unlock BYO R2/i })).not.toBeInTheDocument();
  });
});
