import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import LoginPage from './LoginPage.svelte';
import { clearSession } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

describe('LoginPage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.localStorage.clear();
    setLang('en');
    clearSession();
  });

  it('rejects empty form and shows countdown on 429', async () => {
    const user = userEvent.setup();
    render(LoginPage);

    await user.click(screen.getByRole('button', { name: /Sign In/i }));
    expect(screen.getByText(/Username and password are required/i)).toBeInTheDocument();

    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ error: 'too many attempts' }), {
        status: 429,
        headers: { 'Content-Type': 'application/json', 'Retry-After': '90' },
      }),
    );

    await user.type(screen.getByLabelText('Username'), 'owner');
    await user.type(screen.getByLabelText('Password'), 'wrong-pass');
    await user.click(screen.getByRole('button', { name: /Sign In/i }));

    expect(await screen.findByText(/1 min 30 sec/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Sign In/i })).toBeDisabled();
  });

  it('switches copy reactively between English and Indonesian', async () => {
    const user = userEvent.setup();
    render(LoginPage);

    expect(screen.getByRole('heading', { name: 'Sign In' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'ID' }));
    expect(await screen.findByRole('heading', { name: 'Masuk' })).toBeInTheDocument();
    expect(screen.getByLabelText('Kata sandi')).toBeInTheDocument();
  });
});
