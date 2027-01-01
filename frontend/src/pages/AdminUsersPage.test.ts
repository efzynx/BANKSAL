import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminUsersPage from './AdminUsersPage.svelte';
import { session } from '../lib/session.svelte';
import { setLang } from '../lib/i18n.svelte';

function jsonRes(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('AdminUsersPage BYO toggle preservation', () => {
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

  function setupUsers(users: Array<Record<string, unknown>>) {
    const patchCalls: Array<{ url: string; body: Record<string, unknown> }> = [];
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.includes('/api/v1/users') && method === 'GET') {
        return Promise.resolve(
          jsonRes({
            users,
            summary: { count: users.length, active: users.length, owners: 0, members: users.length },
            self_id: 1,
          }),
        );
      }
      if (url.includes('/api/v1/settings') && method === 'GET') {
        return Promise.resolve(
          jsonRes({
            tiers: [
              {
                slug: 'free',
                name: 'Free',
                badge_color: 'neutral',
                sort_order: 10,
                is_default: true,
                can_stream: true,
                can_download: false,
                exempt_stream_quota: false,
                byo_enabled: false,
                vault_quota_gb: 1,
                vault_unlimited: false,
                key_days: 7,
                daily_tracks: 20,
                daily_tracks_unlimited: false,
                daily_mb: 1024,
                daily_mb_unlimited: false,
                slots: 1,
                slots_unlimited: false,
                key_unlimited: false,
              },
              {
                slug: 'pro',
                name: 'Pro',
                badge_color: 'blue',
                sort_order: 20,
                is_default: false,
                can_stream: true,
                can_download: true,
                exempt_stream_quota: false,
                byo_enabled: true,
                vault_quota_gb: 10,
                vault_unlimited: false,
                key_days: 30,
                daily_tracks: 60,
                daily_tracks_unlimited: false,
                daily_mb: 5120,
                daily_mb_unlimited: false,
                slots: 2,
                slots_unlimited: false,
                key_unlimited: false,
              },
            ],
          }),
        );
      }
      if (url.includes('/quota') && method === 'PATCH') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        patchCalls.push({ url, body });
        return Promise.resolve(jsonRes({ user: users[0] }));
      }
      return Promise.resolve(jsonRes({}));
    });
    return patchCalls;
  }

  it('omits byo_storage_enabled on untouched tier save for a temporary manual BYO grant', async () => {
    const user = userEvent.setup();
    const patchCalls = setupUsers([
      {
        id: 100000010,
        username: 'trial',
        display: 'Trial User',
        role: 'member',
        role_text: 'Member',
        initial: 'T',
        tier: 'free',
        tier_name: 'Free',
        tier_color: 'neutral',
        storage_quota_bytes: 1073741824,
        storage_used_bytes: 0,
        byo_storage_enabled: true,
        byo_active: true,
        byo_purchased: false,
        byo_source: 'manual',
        byo_expires_at: 1900000000,
        disabled: false,
        created_at: 1700000000,
        created: '2026-01-01',
        last_login: '-',
        is_self: false,
        key_count: 0,
        active_keys: 0,
      },
    ]);

    render(AdminUsersPage);
    const tierBtn = (await screen.findAllByRole('button', { name: /Manage/i }))[0];
    await user.click(tierBtn);

    const byoSwitch = await screen.findByRole('switch', { name: 'BYO R2 access' });
    expect(byoSwitch).toBeChecked();

    await user.click(screen.getByRole('button', { name: /Save Tier/i }));
    expect(patchCalls).toHaveLength(1);
    expect(patchCalls[0].body).toEqual({ tier: 'free' });
    expect('byo_storage_enabled' in patchCalls[0].body).toBe(false);
  });

  it('keeps BYO switch unchecked when switching tiers for a user with revoked BYO', async () => {
    const user = userEvent.setup();
    const patchCalls = setupUsers([
      {
        id: 100000011,
        username: 'revoked',
        display: 'Revoked User',
        role: 'member',
        role_text: 'Member',
        initial: 'R',
        tier: 'pro',
        tier_name: 'Pro',
        tier_color: 'blue',
        storage_quota_bytes: 10737418240,
        storage_used_bytes: 0,
        byo_storage_enabled: false,
        byo_active: false,
        byo_purchased: false,
        byo_source: 'none',
        disabled: false,
        created_at: 1700000000,
        created: '2026-01-01',
        last_login: '-',
        is_self: false,
        key_count: 0,
        active_keys: 0,
      },
    ]);

    render(AdminUsersPage);
    const tierBtn = (await screen.findAllByRole('button', { name: /Manage/i }))[0];
    await user.click(tierBtn);

    const byoSwitch = await screen.findByRole('switch', { name: 'BYO R2 access' });
    expect(byoSwitch).not.toBeChecked();

    await user.click(screen.getByRole('button', { name: /Save Tier/i }));
    expect(patchCalls).toHaveLength(1);
    expect(patchCalls[0].body).toEqual({ tier: 'pro' });
  });
});
