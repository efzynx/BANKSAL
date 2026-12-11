import { describe, it, expect, vi, beforeEach } from 'vitest';
import { api, ApiError, configureApi } from './api';

describe('api client', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    configureApi({ getCsrf: () => 'tok-csrf-123' });
  });

  it('mengirim credentials include dan tanpa CSRF pada GET', async () => {
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ authenticated: false, server: { version: 'dev', library_mode: 'local', storage: 'r2' } }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    const res = await api.getSession();
    expect(res.authenticated).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(init.credentials).toBe('include');
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBeUndefined();
  });

  it('mengirim X-CSRF-Token pada mutasi POST/PUT/PATCH/DELETE', async () => {
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ key: { id: 1 }, plain: 'bks_live_abc' }), {
        status: 201,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await api.createKey({ name: 'Laptop' });
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(init.credentials).toBe('include');
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBe('tok-csrf-123');
  });

  it('membaca Retry-After pada 429', async () => {
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ error: 'too many attempts' }), {
        status: 429,
        headers: { 'Content-Type': 'application/json', 'Retry-After': '45' },
      }),
    );

    await expect(api.login('owner', 'salah')).rejects.toSatisfy((err: unknown) => {
      return err instanceof ApiError && err.status === 429 && err.retryAfter === 45;
    });
  });

  it('memanggil hook onUnauthorized pada 401 endpoint terproteksi', async () => {
    const onUnauthorized = vi.fn();
    configureApi({ getCsrf: () => 'tok', onUnauthorized });
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ error: 'unauthorized' }), { status: 401 }),
    );

    await expect(api.listKeys()).rejects.toBeInstanceOf(ApiError);
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });
});
