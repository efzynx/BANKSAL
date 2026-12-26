import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import VaultPage from './VaultPage.svelte';
import { session } from '../lib/session.svelte';

describe('VaultPage BYO R2 upload and guide', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 2, username: 'byouser', display: 'BYO User', role: 'member' };
  });

  function mockVaultEndpoints(opts?: {
    onInitUpload?: (body: Record<string, unknown>) => void;
    quotaBytes?: number;
  }) {
    const quotaBytes = opts?.quotaBytes ?? 0;
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();

      if (url === '/api/v1/me/vault/quota') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              tier: 'byo',
              tier_name: 'BYO STORAGE',
              quota_bytes: quotaBytes,
              quota_unlimited: false,
              used_bytes: 0,
              remaining_bytes: quotaBytes,
              byo_enabled: true,
              byo_active: true,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.startsWith('/api/v1/me/vault/tracks') && method === 'GET') {
        const tracks = [
          {
            id: 'trk-byo-1',
            title: 'Lagu BYO',
            artist: 'Artis BYO',
            album: 'Album BYO',
            codec: 'flac',
            duration: 180,
            size_bytes: 25 * 1024 * 1024,
            scope: 'personal',
            visibility: 'private',
            storage_id: 'byo-1',
            has_lyrics: false,
            lyrics_synced: false,
            favorite: false,
            added_at: 1733875200,
          },
        ];
        return Promise.resolve(
          new Response(JSON.stringify({ tracks, total: tracks.length, limit: 200, offset: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/byo-storage' && method === 'GET') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              byo_active: true,
              storages: [
                {
                  id: 'byo-1',
                  label: 'Banksal Pribadi',
                  provider: 'r2',
                  endpoint: 'https://example.r2.cloudflarestorage.com',
                  bucket: 'music-flac',
                  region: 'auto',
                  prefix: '',
                  status: 'verified',
                  created_at: 1733875200,
                  updated_at: 1733875200,
                },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/me/subsonic-token') {
        return Promise.resolve(
          new Response(JSON.stringify({ configured: false, username: 'byouser' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/tokens') {
        return Promise.resolve(
          new Response(JSON.stringify({ tokens: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/vault/uploads' && method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        opts?.onInitUpload?.(body);
        return Promise.resolve(
          new Response(JSON.stringify({ upload_id: 'up-byo-1', chunk_size: 16 * 1024 * 1024, max_size: 536870912, auto_organize: true }), {
            status: 201,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/me/vault/uploads/up-byo-1?offset=0') && method === 'PUT') {
        return Promise.resolve(
          new Response(JSON.stringify({ upload_id: 'up-byo-1', received: 4, total_size: 4 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/vault/uploads/up-byo-1/complete' && method === 'POST') {
        return Promise.resolve(
          new Response(JSON.stringify({ key: 'a.flac', outcome: 'baru', used_bytes: 0 }), {
            status: 201,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    });
  }

  it('otomatis memilih bucket BYO R2 saat kuota server 0 B dan mengirim storage_id saat upload', async () => {
    const user = userEvent.setup();
    let capturedBody: Record<string, unknown> | null = null;
    mockVaultEndpoints({
      quotaBytes: 0,
      onInitUpload: (b) => {
        capturedBody = b;
      },
    });

    const { container } = render(VaultPage);
    const select = (await screen.findByLabelText('Tujuan unggah')) as HTMLSelectElement;
    expect(select.value).toBe('byo-1');

    const input = container.querySelector('input[type="file"]') as HTMLInputElement;
    const file = new File([new Uint8Array([1, 2, 3, 4])], 'track.flac', { type: 'audio/flac' });
    await user.upload(input, file);

    await waitFor(() => {
      expect(capturedBody).not.toBeNull();
    });
    expect(capturedBody).toMatchObject({
      filename: 'track.flac',
      size_bytes: 4,
      storage_id: 'byo-1',
    });
  });

  it('menampilkan section upload BYO R2 dan modal panduan kredensial R2', async () => {
    const user = userEvent.setup();
    mockVaultEndpoints({ quotaBytes: 0 });

    render(VaultPage);
    await screen.findByLabelText('Tujuan unggah');

    await user.click(screen.getByRole('button', { name: 'BYO R2' }));
    expect(
      await screen.findByRole('heading', { name: /Upload & File di BYO R2/i }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Lagu BYO')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Cara dapat kredensial R2/i }));
    expect(await screen.findByText('Cara Mendapatkan Kredensial Cloudflare R2')).toBeInTheDocument();
    expect(screen.getAllByText(/Manage R2 API Tokens/i).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('link', { name: /Buka Cloudflare Dashboard/i })).toHaveAttribute(
      'href',
      'https://dash.cloudflare.com/',
    );
  });

  it('tidak memilih otomatis bucket error dan membersihkan pilihan saat filter sumber berubah', async () => {
    const user = userEvent.setup();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url === '/api/v1/me/vault/quota') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              tier: 'byo',
              tier_name: 'BYO STORAGE',
              quota_bytes: 0,
              quota_unlimited: false,
              used_bytes: 0,
              remaining_bytes: 0,
              byo_enabled: true,
              byo_active: true,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.startsWith('/api/v1/me/vault/tracks')) {
        const tracks = [
          {
            id: 'trk-srv',
            title: 'Lagu Server',
            artist: 'Artis S',
            album: 'Album S',
            codec: 'flac',
            duration: 120,
            size_bytes: 10 * 1024 * 1024,
            scope: 'personal',
            visibility: 'private',
            storage_id: null,
            has_lyrics: false,
            lyrics_synced: false,
            favorite: false,
            added_at: 1733875200,
          },
          {
            id: 'trk-byo',
            title: 'Lagu BYO',
            artist: 'Artis B',
            album: 'Album B',
            codec: 'flac',
            duration: 120,
            size_bytes: 10 * 1024 * 1024,
            scope: 'personal',
            visibility: 'private',
            storage_id: 'byo-err',
            has_lyrics: false,
            lyrics_synced: false,
            favorite: false,
            added_at: 1733875200,
          },
        ];
        return Promise.resolve(
          new Response(JSON.stringify({ tracks, total: 2, limit: 200, offset: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/byo-storage') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              byo_active: true,
              storages: [
                {
                  id: 'byo-err',
                  label: 'Bucket Gagal',
                  provider: 'r2',
                  endpoint: 'https://example.r2.cloudflarestorage.com',
                  bucket: 'broken-bucket',
                  region: 'auto',
                  prefix: '',
                  status: 'error',
                  created_at: 1733875200,
                  updated_at: 1733875200,
                },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/me/subsonic-token') {
        return Promise.resolve(
          new Response(JSON.stringify({ configured: false, username: 'byouser' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/me/tokens') {
        return Promise.resolve(
          new Response(JSON.stringify({ tokens: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    });

    render(VaultPage);
    const select = (await screen.findByLabelText('Tujuan unggah')) as HTMLSelectElement;
    expect(select.value).toBe('');
    expect(screen.getByText(/Belum ada bucket BYO R2 berstatus/i)).toBeInTheDocument();

    await user.click(screen.getByLabelText('Pilih semua'));
    expect(screen.getByText('2 dipilih')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Vault Server \(1\)/i }));
    expect(screen.queryByText('2 dipilih')).not.toBeInTheDocument();
  });
});
