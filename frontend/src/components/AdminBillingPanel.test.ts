import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminBillingPanel from './AdminBillingPanel.svelte';
import { session } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

describe('AdminBillingPanel', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.localStorage.clear();
    setLang('en');
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 1, username: 'owner', display: 'Owner', role: 'owner' };
  });

  it('uses a single bottom unsaved-changes bar with discard and save instead of duplicate per-card save buttons', async () => {
    const user = userEvent.setup();
    const initialCfg = {
      mayar_enabled: true,
      mayar_configured: true,
      mayar_env: 'production',
      qris_manual_enabled: false,
      qris_static_payload: '',
      qris_unique_code: true,
      qris_ttl_minutes: 15,
      qris_inject_meta: false,
      byo_enabled: false,
      byo_price_idr: 0,
      byo_min_price_idr: 10000,
      byo_max_price_idr: 10000000,
      pending_review_count: 0,
    };

    fetchMock
      .mockResolvedValueOnce(
        new Response(JSON.stringify(initialCfg), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ transactions: [], pending_review_count: 0 }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );

    render(AdminBillingPanel);
    const byoSwitch = await screen.findByRole('switch', { name: 'Enable one-time BYO R2 add-on' });
    expect(screen.queryByRole('button', { name: /Save Payment Settings/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/You have unsaved changes/i)).not.toBeInTheDocument();

    await user.click(byoSwitch);
    const priceInput = screen.getByLabelText('One-time price (IDR)');
    await user.clear(priceInput);
    await user.type(priceInput, '50000');

    expect(screen.getByText(/You have unsaved changes \(2\)\./i)).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Save$/i })).toHaveLength(1);

    await user.click(screen.getByRole('button', { name: /^Discard$/i }));
    expect(screen.queryByText(/You have unsaved changes/i)).not.toBeInTheDocument();
    expect(byoSwitch).not.toBeChecked();

    await user.click(byoSwitch);
    await user.clear(priceInput);
    await user.type(priceInput, '75000');

    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          ...initialCfg,
          byo_enabled: true,
          byo_price_idr: 75000,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await user.click(screen.getByRole('button', { name: /^Save$/i }));
    expect(await screen.findByText(/Payment settings saved/i)).toBeInTheDocument();
    expect(screen.queryByText(/You have unsaved changes/i)).not.toBeInTheDocument();
    const putCall = fetchMock.mock.calls.find(
      (call) => String(call[0]).includes('/api/v1/admin/billing/config') && call[1]?.method === 'PUT',
    );
    expect(putCall).toBeTruthy();
    const body = JSON.parse(String(putCall?.[1]?.body));
    expect(body.byo_enabled).toBe(true);
    expect(body.byo_price_idr).toBe(75000);
  });

  it('keeps Discard available for invalid negative prices and isolates transaction-list failures from payment settings', async () => {
    const user = userEvent.setup();
    const initialCfg = {
      mayar_enabled: true,
      mayar_configured: true,
      mayar_env: 'production',
      qris_manual_enabled: false,
      qris_static_payload: '',
      qris_unique_code: true,
      qris_ttl_minutes: 15,
      qris_inject_meta: false,
      byo_enabled: false,
      byo_price_idr: 0,
      byo_min_price_idr: 10000,
      byo_max_price_idr: 10000000,
      pending_review_count: 0,
    };

    fetchMock
      .mockResolvedValueOnce(
        new Response(JSON.stringify(initialCfg), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ detail: 'Transaction store busy' }), {
          status: 503,
          headers: { 'Content-Type': 'application/json' },
        }),
      );

    render(AdminBillingPanel);
    const priceInput = await screen.findByLabelText('One-time price (IDR)');
    expect(screen.getByText(/Transaction store busy/i)).toBeInTheDocument();

    await user.clear(priceInput);
    await user.type(priceInput, '-500');
    expect(screen.getByText(/You have unsaved changes \(1\)\./i)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /^Discard$/i }));
    expect(screen.queryByText(/You have unsaved changes/i)).not.toBeInTheDocument();
    expect(priceInput).toHaveValue(0);
  });
});
