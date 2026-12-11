import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import LoginPage from './LoginPage.svelte';
import { clearSession } from '../lib/session.svelte';

describe('LoginPage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    clearSession();
  });

  it('menolak form kosong dan menampilkan hitung mundur pada 429', async () => {
    const user = userEvent.setup();
    render(LoginPage);

    await user.click(screen.getByRole('button', { name: /Masuk/i }));
    expect(screen.getByText(/Username dan kata sandi wajib diisi/i)).toBeInTheDocument();

    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ error: 'too many attempts' }), {
        status: 429,
        headers: { 'Content-Type': 'application/json', 'Retry-After': '90' },
      }),
    );

    await user.type(screen.getByLabelText('Username'), 'owner');
    await user.type(screen.getByLabelText('Kata sandi'), 'salah-sandi');
    await user.click(screen.getByRole('button', { name: /Masuk/i }));

    expect(await screen.findByText(/1 menit 30 detik/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Masuk/i })).toBeDisabled();
  });
});
