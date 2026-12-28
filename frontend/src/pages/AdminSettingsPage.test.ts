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

  it('shows dirty state, rejects duration > 30, saves valid value, and uses animated switch controls', async () => {
    const user = userEvent.setup();
    fetchMock.mockResolvedValueOnce(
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

    render(AdminSettingsPage);
    const durasiInput = await screen.findByLabelText('Max key lifespan');
    expect(screen.getByRole('switch', { name: 'Allow public account registration' })).toBeChecked();

    await user.clear(durasiInput);
    await user.type(durasiInput, '31');
    expect(screen.getByText(/You have unsaved changes/i)).toBeInTheDocument();

    const saveBtns = screen.getAllByRole('button', { name: /Save Changes/i });
    await user.click(saveBtns[0]);
    expect(await screen.findByText(/between 1 and 30 days/i)).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);

    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          settings: {
            durasi_maksimal_key: 14,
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

    await user.clear(durasiInput);
    await user.type(durasiInput, '14');
    await user.click(saveBtns[0]);
    expect(await screen.findByText(/Settings saved/i)).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
