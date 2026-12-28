import { describe, it, expect, vi, beforeEach } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import VaultPage from './VaultPage.svelte';
import { player } from '../lib/player.svelte';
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
    const select = (await screen.findByLabelText('Upload destination')) as HTMLSelectElement;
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
    await screen.findByLabelText('Upload destination');

    await user.click(screen.getByRole('button', { name: 'BYO R2' }));
    expect(
      await screen.findByRole('heading', { name: /Upload & Files in BYO R2/i }),
    ).toBeInTheDocument();
    expect(await screen.findByText('Lagu BYO')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /How to get R2 credentials/i }));
    expect(await screen.findByText('How to Get Cloudflare R2 Credentials')).toBeInTheDocument();
    expect(screen.getAllByText(/Manage R2 API Tokens/i).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('link', { name: /Open Cloudflare Dashboard/i })).toHaveAttribute(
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
    const select = (await screen.findByLabelText('Upload destination')) as HTMLSelectElement;
    expect(select.value).toBe('');
    expect(screen.getByText(/No BYO R2 bucket is/i)).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Select all' }));
    expect(screen.getByText('2 selected')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Server Vault \(1\)/i }));
    expect(screen.queryByText('2 selected')).not.toBeInTheDocument();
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

  async function expandTrackFolder(user: ReturnType<typeof userEvent.setup>, artist: string, album: string) {
    const artistBtn = await screen.findByRole('button', { name: new RegExp(artist) });
    if (artistBtn.getAttribute('aria-expanded') === 'false') {
      await user.click(artistBtn);
    }
    const albumBtn = await screen.findByRole('button', { name: new RegExp(album) });
    if (albumBtn.getAttribute('aria-expanded') === 'false') {
      await user.click(albumBtn);
    }
  }

  it('collapses folders by default and auto-expands matching tracks on search', async () => {
    const user = userEvent.setup();
    setupMock({ track: { title: 'Lagu Lama', artist: 'Artis Solo', album: 'Album Kolab' } });
    render(VaultPage);

    const artistBtn = await screen.findByRole('button', { name: /Artis Solo/i });
    expect(artistBtn).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Lagu Lama')).not.toBeInTheDocument();

    const searchInput = screen.getByLabelText('Search Vault tracks');
    await user.type(searchInput, 'Lagu Lama');
    expect(await screen.findByText('Lagu Lama')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Clear Vault search' }));
    expect(screen.queryByText('Lagu Lama')).not.toBeInTheDocument();
  });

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
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    const initialQuotaCalls = quotaCalls;

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Title');
    const artistInput = screen.getByLabelText('Artist');
    const albumArtistInput = screen.getByLabelText('Album Artist (optional)');
    const trackNoInput = screen.getByLabelText('Track No.');

    await user.clear(titleInput);
    await user.type(titleInput, 'Lagu Baru');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis Kolab A');
    await user.clear(albumArtistInput);
    await user.type(albumArtistInput, 'Various Artists');
    await user.clear(trackNoInput);
    await user.type(trackNoInput, '5');

    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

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
    await expandTrackFolder(user, 'Various Artists', 'Album Kolab');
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
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    await user.click(await screen.findByRole('button', { name: 'Save metadata' }));

    expect(await screen.findByText('title tidak boleh kosong')).toBeInTheDocument();
    expect(screen.getByText('Edit Track Metadata')).toBeInTheDocument();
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
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Title');
    await user.clear(titleInput);
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

    expect(await screen.findByText('Track title is required.')).toBeInTheDocument();
    expect(patchCalled).toBe(false);

    await user.type(titleInput, 'Judul Valid');
    const trackNoInput = screen.getByLabelText('Track No.');
    await user.clear(trackNoInput);
    await user.type(trackNoInput, '0');
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

    expect(await screen.findByText('Track number must be between 1 and 9999.')).toBeInTheDocument();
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
    await expandTrackFolder(user, 'Various Artists', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const albumArtistInput = await screen.findByLabelText('Album Artist (optional)');
    await user.clear(albumArtistInput);
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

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
    await expandTrackFolder(user, 'Artis Lama', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const artistInput = await screen.findByLabelText('Artist');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis Baru');
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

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
    await expandTrackFolder(user, 'Various Artists', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const artistInput = await screen.findByLabelText('Artist');
    await user.clear(artistInput);
    await user.type(artistInput, 'Artis B');
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

    await waitFor(() => {
      expect(bodies.length).toBe(1);
    });
    expect(bodies[0]).toMatchObject({ artist: 'Artis B', album_artist: 'Various Artists' });
  });

  it('mengirim track_no null saat nomor track yang ada dikosongkan', async () => {
    const user = userEvent.setup();
    const bodies: Array<Record<string, unknown>> = [];
    setupMock({
      track: { track_no: 7 },
      onPatch: (body) => {
        bodies.push(body);
        return new Response(
          JSON.stringify({ track: makeTrack({ ...body, track_no: undefined }) }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      },
    });

    render(VaultPage);
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const trackNoInput = await screen.findByLabelText('Track No.');
    await user.clear(trackNoInput);
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

    await waitFor(() => {
      expect(bodies.length).toBe(1);
    });
    expect(bodies[0]).toHaveProperty('track_no', null);
  });

  it('mencegah penutupan dialog saat PATCH berjalan agar error tetap terlihat', async () => {
    const user = userEvent.setup();
    let rejectPatch!: (res: Response) => void;
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/v1/me/vault/tracks/trk-meta-1' && method === 'PATCH') {
        return new Promise<Response>((resolve) => {
          rejectPatch = resolve;
        });
      }
      if (url === '/api/v1/me/vault/quota') {
        return Promise.resolve(new Response(JSON.stringify({ tier: 'pro', tier_name: 'PRO', quota_bytes: 1024 * 1024 * 1024, quota_unlimited: false, used_bytes: 0, remaining_bytes: 1024 * 1024 * 1024, byo_enabled: false, byo_active: false }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url.startsWith('/api/v1/me/vault/tracks')) {
        return Promise.resolve(new Response(JSON.stringify({ tracks: [makeTrack()], total: 1, limit: 200, offset: 0 }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/byo-storage') {
        return Promise.resolve(new Response(JSON.stringify({ byo_active: false, storages: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/subsonic-token') {
        return Promise.resolve(new Response(JSON.stringify({ configured: false, username: 'metauser' }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/tokens') {
        return Promise.resolve(new Response(JSON.stringify({ tokens: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    });

    const { container } = render(VaultPage);
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    await user.click(await screen.findByRole('button', { name: 'Save metadata' }));

    const dialog = container.querySelector('dialog[open]') as HTMLDialogElement;
    expect(dialog).not.toBeNull();
    expect(screen.getByRole('button', { name: 'Close dialog' })).toBeDisabled();
    const cancelEv = new Event('cancel', { cancelable: true });
    fireEvent(dialog, cancelEv);
    expect(cancelEv.defaultPrevented).toBe(true);

    rejectPatch(
      new Response(JSON.stringify({ error: 'server_error', detail: 'Simpan gagal di server' }), {
        status: 500,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    expect(await screen.findByText('Simpan gagal di server')).toBeInTheDocument();
    expect(dialog.hasAttribute('open')).toBe(true);
    expect(screen.getByRole('button', { name: 'Close dialog' })).not.toBeDisabled();
  });

  it('tidak menimpa hasil edit dengan respons refresh lama yang datang terlambat', async () => {
    const user = userEvent.setup();
    let listCall = 0;
    let resolveDelayedList!: (res: Response) => void;
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/v1/me/vault/quota') {
        return Promise.resolve(new Response(JSON.stringify({ tier: 'pro', tier_name: 'PRO', quota_bytes: 1024 * 1024 * 1024, quota_unlimited: false, used_bytes: 0, remaining_bytes: 1024 * 1024 * 1024, byo_enabled: false, byo_active: false }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url.startsWith('/api/v1/me/vault/tracks') && method === 'GET') {
        listCall += 1;
        if (listCall === 2) {
          return new Promise<Response>((resolve) => {
            resolveDelayedList = resolve;
          });
        }
        return Promise.resolve(new Response(JSON.stringify({ tracks: [makeTrack()], total: 1, limit: 200, offset: 0 }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/vault/tracks/trk-meta-1' && method === 'PATCH') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              track: makeTrack({ title: 'Judul Terbaru', album_artist: 'Album Baru' }),
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/me/vault/visibility' && method === 'PATCH') {
        return Promise.resolve(
          new Response(JSON.stringify({ updated: 1, visibility: 'public_stream' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/me/byo-storage') {
        return Promise.resolve(new Response(JSON.stringify({ byo_active: false, storages: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/subsonic-token') {
        return Promise.resolve(new Response(JSON.stringify({ configured: false, username: 'metauser' }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      if (url === '/api/v1/me/tokens') {
        return Promise.resolve(new Response(JSON.stringify({ tokens: [] }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
      }
      return Promise.resolve(new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    });

    render(VaultPage);
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByLabelText('Select Lagu Lama'));
    await user.selectOptions(screen.getByLabelText('Visibility'), 'public_stream');
    await user.click(screen.getByRole('button', { name: 'Apply' }));
    await waitFor(() => {
      expect(listCall).toBe(2);
    });

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Title');
    const albumArtistInput = screen.getByLabelText('Album Artist (optional)');
    await user.clear(titleInput);
    await user.type(titleInput, 'Judul Terbaru');
    await user.clear(albumArtistInput);
    await user.type(albumArtistInput, 'Album Baru');
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));
    await expandTrackFolder(user, 'Album Baru', 'Album Kolab');
    expect(await screen.findByText('Judul Terbaru')).toBeInTheDocument();

    resolveDelayedList(
      new Response(JSON.stringify({ tracks: [makeTrack()], total: 1, limit: 200, offset: 0 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await waitFor(() => {
      expect(screen.getByText('Judul Terbaru')).toBeInTheDocument();
      expect(screen.getByText('Album Baru')).toBeInTheDocument();
    });
    expect(screen.queryByText('Lagu Lama')).not.toBeInTheDocument();
  });

  it('memperbarui metadata track di player aktif dan antrean setelah PATCH berhasil', async () => {
    const user = userEvent.setup();
    const initial = makeTrack({ id: 'trk-meta-1', title: 'Lagu Lama', artist: 'Artis Solo' });
    player.current = initial as never;
    player.queue = [initial as never];
    player.queueIndex = 0;

    setupMock({
      onPatch: (body) =>
        new Response(JSON.stringify({ track: { ...initial, ...body } }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
    });

    render(VaultPage);
    await expandTrackFolder(user, 'Artis Solo', 'Album Kolab');
    await screen.findByText('Lagu Lama');

    await user.click(screen.getByRole('button', { name: 'Edit metadata for Lagu Lama' }));
    const titleInput = await screen.findByLabelText('Title');
    await user.clear(titleInput);
    await user.type(titleInput, 'Judul Playing Baru');
    await user.click(screen.getByRole('button', { name: 'Save metadata' }));

    await waitFor(() => {
      expect(player.current?.title).toBe('Judul Playing Baru');
    });
    expect(player.queue[0].title).toBe('Judul Playing Baru');
    player.current = null;
    player.queue = [];
    player.queueIndex = -1;
  });
});
