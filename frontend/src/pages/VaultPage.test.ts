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

describe('VaultPage edit metadata', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 2, username: 'metauser', display: 'Meta User', role: 'member' };
  });

  function makeTrack(overrides?: Partial<Record<string, unknown>>) {
    return {
      id: 'trk-meta-1',
      title: 'Lagu Lama',
      artist: 'Artis Solo',
      album: 'Album Kolab',
      album_artist: 'Artis Solo',
      track_no: 2,
      codec: 'flac',
      duration: 180,
      size_bytes: 20 * 1024 * 1024,
      scope: 'personal',
      visibility: 'private',
      storage_id: null,
      has_lyrics: false,
      lyrics_synced: false,
      favorite: false,
      added_at: 1733875200,
      ...overrides,
    };
  }

  function setupMock(opts: {
    track?: Record<string, unknown>;
    onPatch?: (body: Record<string, unknown>) => Response;
    onQuotaCall?: () => void;
  }) {
    const initial = makeTrack(opts.track);
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/v1/me/vault/quota') {
        opts.onQuotaCall?.();
        return Promise.resolve(
          new Response(
            JSON.stringify({
              tier: 'pro',
              tier_name: 'PRO',
              quota_bytes: 1024 * 1024 * 1024,
              quota_unlimited: false,
              used_bytes: 20 * 1024 * 1024,
              remaining_bytes: 1004 * 1024 * 1024,
              byo_enabled: false,
              byo_active: false,
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.startsWith('/api/v1/me/vault/tracks') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ tracks: [initial], total: 1, limit: 200, offset: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === `/api/v1/me/vault/tracks/${initial.id}` && method === 'PATCH') {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        if (opts.onPatch) {
          return Promise.resolve(opts.onPatch(body));
        }
        return Promise.resolve(
          new Response(
            JSON.stringify({
              track: {
                ...initial,
                ...body,
              },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/me/byo-storage') {
        return Promise.resolve(
          new Response(JSON.stringify({ byo_active: false, storages: [] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/subsonic-token') {
        return Promise.resolve(
          new Response(JSON.stringify({ configured: false, username: 'metauser' }), {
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
      return Promise.resolve(
        new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }),
      );
    });
  }

  it('menyimpan edit metadata, mengirim album_artist, dan mengelompokkan ulang folder tanpa reload penuh', async () => {
    const user = userEvent.setup();
    let patchBody: Record<string, unknown> | null = null;
    let quotaCalls = 0;

    setupMock({
      onQuotaCall: () => {
        quotaCalls += 1;
      },
      onPatch: (body) => {
        patchBody = body;
        return new Response(
          JSON.stringify({
            track: makeTrack({
              title: 'Lagu Baru',
              artist: 'Artis Kolab A',
              album: 'Album Kolab',
              album_artist: 'Various Artists',
              track_no: 5,
            }),
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      },
    });

    render(VaultPage);
    expect(await screen.findByText('Artis Solo')).toBeInTheDocument();
    const initialQuotaCalls = quotaCalls;

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Judul');
    const artistInput = screen.getByLabelText('Artis');
    const albumArtistInput = screen.getByLabelText('Album Artist (opsional)');
    const trackNoInput = screen.getByLabelText('No. Track');

    await user.clear(titleInput);
    await user.type(titleInput, 'Lagu Baru');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis Kolab A');
    await user.clear(albumArtistInput);
    await user.type(albumArtistInput, 'Various Artists');
    await user.clear(trackNoInput);
    await user.type(trackNoInput, '5');

    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    await waitFor(() => {
      expect(patchBody).toEqual({
        title: 'Lagu Baru',
        artist: 'Artis Kolab A',
        album: 'Album Kolab',
        album_artist: 'Various Artists',
        track_no: 5,
      });
    });

    expect(await screen.findByText('Various Artists')).toBeInTheDocument();
    expect(screen.queryByText('Artis Solo')).not.toBeInTheDocument();
    expect(screen.getByText('Lagu Baru')).toBeInTheDocument();
    expect(quotaCalls).toBe(initialQuotaCalls);
  });

  it('menampilkan error server saat PATCH gagal dan tetap membuka modal', async () => {
    const user = userEvent.setup();
    setupMock({
      onPatch: () =>
        new Response(
          JSON.stringify({ error: 'invalid metadata', detail: 'title tidak boleh kosong' }),
          { status: 400, headers: { 'Content-Type': 'application/json' } },
        ),
    });

    render(VaultPage);
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    await user.click(await screen.findByRole('button', { name: 'Simpan metadata' }));

    expect(await screen.findByText('title tidak boleh kosong')).toBeInTheDocument();
    expect(screen.getByText('Edit Metadata Track')).toBeInTheDocument();
  });

  it('menjaga validasi dasar sebelum mengirim PATCH ke server', async () => {
    const user = userEvent.setup();
    let patchCalled = false;
    setupMock({
      onPatch: (body) => {
        patchCalled = true;
        return new Response(JSON.stringify({ track: makeTrack(body) }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      },
    });

    render(VaultPage);
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Judul');
    await user.clear(titleInput);
    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    expect(await screen.findByText('Judul lagu wajib diisi.')).toBeInTheDocument();
    expect(patchCalled).toBe(false);

    await user.type(titleInput, 'Judul Valid');
    const trackNoInput = screen.getByLabelText('No. Track');
    await user.clear(trackNoInput);
    await user.type(trackNoInput, '0');
    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    expect(await screen.findByText('Nomor track harus antara 1 dan 9999.')).toBeInTheDocument();
    expect(patchCalled).toBe(false);
  });

  it('mengirim album_artist kosong saat dihapus', async () => {
    const user = userEvent.setup();
    const bodies: Array<Record<string, unknown>> = [];
    setupMock({
      track: { artist: 'Artis A', album_artist: 'Various Artists' },
      onPatch: (body) => {
        bodies.push(body);
        return new Response(
          JSON.stringify({ track: makeTrack({ ...body }) }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      },
    });

    render(VaultPage);
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    const albumArtistInput = await screen.findByLabelText('Album Artist (opsional)');
    await user.clear(albumArtistInput);
    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    await waitFor(() => {
      expect(bodies.length).toBe(1);
    });
    expect(bodies[0]).toMatchObject({ artist: 'Artis A', album_artist: '' });
  });

  it('menghilangkan album_artist saat sama dengan artis lama dan hanya artis diubah', async () => {
    const user = userEvent.setup();
    const bodies: Array<Record<string, unknown>> = [];
    setupMock({
      track: { artist: 'Artis Lama', album_artist: 'Artis Lama' },
      onPatch: (body) => {
        bodies.push(body);
        return new Response(
          JSON.stringify({ track: makeTrack({ ...body }) }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      },
    });

    render(VaultPage);
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    const artistInput = await screen.findByLabelText('Artis');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis Baru');
    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    await waitFor(() => {
      expect(bodies.length).toBe(1);
    });
    expect(bodies[0]).toMatchObject({ artist: 'Artis Baru' });
    expect(bodies[0]).not.toHaveProperty('album_artist');
  });

  it('mempertahankan album_artist kompilasi saat hanya artis track yang diubah', async () => {
    const user = userEvent.setup();
    const bodies: Array<Record<string, unknown>> = [];
    setupMock({
      track: { artist: 'Artis A', album_artist: 'Various Artists' },
      onPatch: (body) => {
        bodies.push(body);
        return new Response(
          JSON.stringify({ track: makeTrack({ ...body }) }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      },
    });

    render(VaultPage);
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata Lagu Lama' }));
    const artistInput = await screen.findByLabelText('Artis');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis B');
    await user.click(screen.getByRole('button', { name: 'Simpan metadata' }));

    await waitFor(() => {
      expect(bodies.length).toBe(1);
    });
    expect(bodies[0]).toMatchObject({ artist: 'Artis B', album_artist: 'Various Artists' });
  });
});
