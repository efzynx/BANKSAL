import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminSettingsPage from './AdminSettingsPage.svelte';
import { session } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

describe('AdminSettingsPage', () => {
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

  it('shows dirty state, rejects invalid quota per IP, preserves max key lifespan, and uses animated switch controls', async () => {
    const user = userEvent.setup();
    const settingsQueue: Response[] = [
      new Response(
        JSON.stringify({
          settings: {
            durasi_maksimal_key: 30,
            kuota_per_ip: 120,
            kuota_maks_per_key: 60,
            budget_harian: 20,
            stream_bersamaan: 3,
            buat_key_per_jam: 5,
            allow_registration: 1,
          },
          budget_used: 0,
          budget_total: 20 * 1024 * 1024 * 1024,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    ];
    const settingsCalls: Array<[string, RequestInit | undefined]> = [];
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith('/api/v1/announcements')) {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      settingsCalls.push([url, init]);
      return Promise.resolve(settingsQueue.shift() ?? new Response('{}', { status: 500 }));
    });

    render(AdminSettingsPage);
    const kuotaIpInput = await screen.findByLabelText('Daily quota per IP');
    expect(screen.queryByLabelText('Max key lifespan')).not.toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Allow public account registration' })).toBeChecked();

    await user.clear(kuotaIpInput);
    await user.type(kuotaIpInput, '10001');
    expect(screen.getByText(/You have unsaved changes \(1\)\./i)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Save Changes/i })).not.toBeInTheDocument();

    const saveBtn = screen.getByRole('button', { name: /^Save$/i });
    await user.click(saveBtn);
    expect(await screen.findByText(/between 1 and 10000/i)).toBeInTheDocument();
    expect(settingsCalls).toHaveLength(1);

    settingsQueue.push(
      new Response(
        JSON.stringify({
          settings: {
            durasi_maksimal_key: 30,
            kuota_per_ip: 150,
            kuota_maks_per_key: 60,
            budget_harian: 20,
            stream_bersamaan: 3,
            buat_key_per_jam: 5,
            allow_registration: 1,
          },
          budget_used: 0,
          budget_total: 20 * 1024 * 1024 * 1024,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await user.clear(kuotaIpInput);
    await user.type(kuotaIpInput, '150');
    await user.click(screen.getByRole('button', { name: /^Save$/i }));
    expect(await screen.findByText(/Settings saved/i)).toBeInTheDocument();
    expect(screen.queryByText(/You have unsaved changes/i)).not.toBeInTheDocument();
    expect(settingsCalls).toHaveLength(2);
    const putBody = JSON.parse(String(settingsCalls[1][1]?.body));
    expect(putBody.durasi_maksimal_key).toBe(30);
    expect(putBody.kuota_per_ip).toBe(150);
  });

  it('shows a retryable error state when initial load fails and confirms discarding before switching to Payments', async () => {
    const user = userEvent.setup();
    const settingsQueue: Response[] = [
      new Response(JSON.stringify({ detail: 'Server unavailable' }), {
        status: 503,
        headers: { 'Content-Type': 'application/json' },
      }),
    ];
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith('/api/v1/announcements')) {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(settingsQueue.shift() ?? new Response('{}', { status: 500 }));
    });

    render(AdminSettingsPage);
    expect(await screen.findByText(/Unable to load settings/i)).toBeInTheDocument();
    expect(screen.queryByLabelText('Daily quota per IP')).not.toBeInTheDocument();

    settingsQueue.push(
      new Response(
        JSON.stringify({
          settings: {
            durasi_maksimal_key: 30,
            kuota_per_ip: 120,
            kuota_maks_per_key: 60,
            budget_harian: 20,
            stream_bersamaan: 3,
            buat_key_per_jam: 5,
            allow_registration: 1,
          },
          budget_used: 0,
          budget_total: 20 * 1024 * 1024 * 1024,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await user.click(screen.getByRole('button', { name: /Retry/i }));
    const kuotaIpInput = await screen.findByLabelText('Daily quota per IP');
    await user.clear(kuotaIpInput);
    await user.type(kuotaIpInput, '140');
    expect(screen.getByText(/You have unsaved changes \(1\)\./i)).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /Payments/i }));
    expect(await screen.findByText(/Discard unsaved settings\?/i)).toBeInTheDocument();
  });
});
