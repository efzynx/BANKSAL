import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminStoragePage from './AdminStoragePage.svelte';
import { session } from '../lib/session.svelte';
import { resetStorageJobStore, storageJob } from '../lib/storageJob.svelte';
import { resetStorageUploadStore } from '../lib/storageUpload.svelte';

describe('AdminStoragePage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    resetStorageJobStore();
    resetStorageUploadStore();
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 1, username: 'owner', display: 'Owner', role: 'owner' };
  });

  it('memakai tombol ikon di tabel, memulai job indeks asinkron, dan mempertahankan progres lintas mount', async () => {
    const user = userEvent.setup();
    const listPayload = {
      available: true,
      bucket: 'bank-musik',
      prefix: '',
      status: '',
      next: '',
      truncated: false,
      count_sudah: 0,
      count_belum: 2,
      segments: [],
      folders: [],
      objects: [
        {
          key: 'a.flac',
          name: 'a.flac',
          size: '10.0 MB',
          size_bytes: 10485760,
          modified: '10 Des 2026 10:00',
          download_url: 'https://r2.test/a.flac',
          track_id: '',
        },
        {
          key: 'rusak.flac',
          name: 'rusak.flac',
          size: '12 B',
          size_bytes: 12,
          modified: '10 Des 2026 10:00',
          download_url: '',
          track_id: '',
        },
      ],
    };

    // Mock rute berdasarkan URL + method agar stabil lintas mount.
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/index') && method === 'POST') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              job_id: 'job-123',
              job: {
                id: 'job-123',
                status: 'partial',
                total: 2,
                done: 2,
                ok: 1,
                failed: 1,
                created_at: 1733875200,
                finished_at: 1733875205,
                items: [
                  { key: 'a.flac', status: 'ok', outcome: 'baru', track_id: 't1' },
                  { key: 'rusak.flac', status: 'failed', error: 'bukan berkas FLAC' },
                ],
              },
            }),
            { status: 202, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify(listPayload), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    });

    const first = render(AdminStoragePage);
    expect(await screen.findAllByText('a.flac')).toHaveLength(2);

    // Tombol aksi di tabel harus berupa ikon (tanpa label teks "Index" / "Download").
    const indexBtns = screen.getAllByRole('button', { name: 'Index a.flac' });
    expect(indexBtns[0].textContent?.trim()).toBe('');
    const downloadLinks = screen.getAllByRole('link', { name: 'Download a.flac' });
    expect(downloadLinks[0].textContent?.trim()).toBe('');

    await user.click(screen.getByRole('button', { name: /Index all unindexed/i }));

    expect(await screen.findByText('Partially failed')).toBeInTheDocument();
    expect(screen.getByText('bukan berkas FLAC')).toBeInTheDocument();

    // Unmount lalu mount ulang (simulasi pindah halaman lalu kembali): status job tetap ada!
    first.unmount();
    render(AdminStoragePage);
    expect(await screen.findByText('Partially failed')).toBeInTheDocument();
    expect(screen.getByText(/2 of 2 files processed/i)).toBeInTheDocument();
    expect(screen.getByText('100%')).toBeInTheDocument();
  });

  it('menampilkan persentase realtime saat berjalan dan mendukung tombol Batalkan', async () => {
    const user = userEvent.setup();
    const listPayload = {
      available: true,
      bucket: 'bank-musik',
      prefix: '',
      status: '',
      next: '',
      truncated: false,
      count_sudah: 0,
      count_belum: 2,
      segments: [],
      folders: [],
      objects: [
        {
          key: '01.flac',
          name: '01.flac',
          size: '10.0 MB',
          size_bytes: 10485760,
          modified: '11 Des 2026, 10:00',
          download_url: '',
          track_id: '',
        },
        {
          key: '02.flac',
          name: '02.flac',
          size: '20.0 MB',
          size_bytes: 20971520,
          modified: '11 Des 2026, 10:00',
          download_url: '',
          track_id: '',
        },
      ],
    };

    let canceled = false;
    const runningJob = {
      id: 'job-run',
      status: 'running',
      percent: 72,
      total: 2,
      done: 1,
      ok: 1,
      failed: 0,
      created_at: 1733875200,
      items: [
        { key: '01.flac', status: 'ok', percent: 100, outcome: 'baru' },
        {
          key: '02.flac',
          status: 'running',
          percent: 45,
          bytes_done: 9437184,
          bytes_total: 20971520,
        },
      ],
    };
    const canceledJob = {
      id: 'job-run',
      status: 'canceled',
      percent: 50,
      total: 2,
      done: 1,
      ok: 1,
      failed: 0,
      canceled: 1,
      created_at: 1733875200,
      finished_at: 1733875203,
      items: [
        { key: '01.flac', status: 'ok', percent: 100, outcome: 'baru' },
        { key: '02.flac', status: 'canceled', percent: 45 },
      ],
    };

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/v1/storage/jobs/job-run/cancel' && method === 'POST') {
        canceled = true;
        return Promise.resolve(
          new Response(JSON.stringify(canceledJob), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/storage/jobs/job-run' && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify(canceled ? canceledJob : runningJob), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/index') && method === 'POST') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              job_id: 'job-run',
              job: runningJob,
            }),
            { status: 202, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify(listPayload), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findAllByText('01.flac')).toHaveLength(2);

    await user.click(screen.getByRole('button', { name: /Index all unindexed/i }));

    expect(await screen.findByText('72%')).toBeInTheDocument();
    expect(screen.getByText('Processing · 45%')).toBeInTheDocument();

    const cancelBtn = screen.getByRole('button', { name: /Cancel/i });
    await user.click(cancelBtn);

    expect(canceled).toBe(true);
    expect((await screen.findAllByText('Cancelled')).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('50%')).toBeInTheDocument();
  });

  it('tidak memuat ulang daftar atau mereset filter & centang saat progres job polling diperbarui', async () => {
    const user = userEvent.setup();
    let listCalls = 0;

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      listCalls++;
      const status = url.includes('status=sudah') ? 'sudah' : '';
      return Promise.resolve(
        new Response(
          JSON.stringify({
            available: true,
            bucket: 'bank-musik',
            prefix: '',
            status,
            next: '',
            truncated: false,
            count_sudah: 1,
            count_belum: 1,
            segments: [],
            folders: [],
            objects: [
              {
                key: 'sudah.flac',
                name: 'sudah.flac',
                size: '15.0 MB',
                size_bytes: 15728640,
                modified: '11 Des 2026, 12:00',
                download_url: '',
                track_id: 'trk-1',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findAllByText('sudah.flac')).toHaveLength(2);
    expect(listCalls).toBe(1);

    // Terapkan filter "Indexed" lalu centang berkas.
    await user.click(screen.getByRole('button', { name: /^Indexed \(/i }));
    expect(listCalls).toBe(2);

    const checkboxes = screen.getAllByRole('checkbox', { name: 'Select sudah.flac' });
    await user.click(checkboxes[0]);
    expect(screen.getByRole('button', { name: /Index selected \(1\)/i })).toBeEnabled();

    // Simulasikan beberapa kali pembaruan polling progres job:
    // daftar storage TIDAK boleh di-fetch ulang dan centang+filter harus tetap utuh.
    storageJob.active = {
      id: 'job-poll',
      status: 'running',
      percent: 25,
      total: 4,
      done: 1,
      ok: 1,
      failed: 0,
      created_at: 1733875200,
      items: [{ key: 'sudah.flac', status: 'running', percent: 25 }],
    };
    await Promise.resolve();
    storageJob.active = {
      ...storageJob.active,
      percent: 55,
      items: [{ key: 'sudah.flac', status: 'running', percent: 55 }],
    };
    await Promise.resolve();

    expect(listCalls).toBe(2);
    expect(screen.getByRole('button', { name: /Index selected \(1\)/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Indexed \(/i })).toHaveClass('btn--primary');
  });

  it('mengunggah audio lewat web (chunked + auto-organize) dan menampilkan deteksi Artis & Album', async () => {
    const user = userEvent.setup();
    let uploaded = false;

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/storage/uploads' && method === 'POST') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              upload_id: 'up-1',
              chunk_size: 16777216,
              max_size: 536870912,
              auto_organize: true,
            }),
            { status: 201, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.startsWith('/api/v1/storage/uploads/up-1?offset=0') && method === 'PUT') {
        return Promise.resolve(
          new Response(JSON.stringify({ upload_id: 'up-1', received: 12, total_size: 12 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url === '/api/v1/storage/uploads/up-1/complete' && method === 'POST') {
        uploaded = true;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              key: 'Ariana Grande/eternal sunshine/bye.flac',
              outcome: 'baru',
              track: {
                id: 'trk-bye',
                title: 'bye',
                artist: 'Ariana Grande',
                album: 'eternal sunshine',
                cover_hash: 'a'.repeat(64),
                codec: 'flac',
                sample_rate: 48000,
                bit_depth: 24,
              },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            available: true,
            bucket: 'bank-musik',
            prefix: '',
            status: '',
            next: '',
            truncated: false,
            count_sudah: uploaded ? 1 : 0,
            count_belum: 1,
            segments: [],
            folders: [],
            objects: [
              ...(uploaded
                ? [
                    {
                      key: 'Ariana Grande/eternal sunshine/bye.flac',
                      name: 'bye.flac',
                      size: '21.8 MB',
                      size_bytes: 22858956,
                      modified: '11 Des 2026, 13:30',
                      download_url: '',
                      track_id: 'trk-bye',
                      title: 'bye',
                      artist: 'Ariana Grande',
                      album: 'eternal sunshine',
                      meta_source: 'tag',
                      cover_hash: 'a'.repeat(64),
                      codec: 'flac',
                      sample_rate: 48000,
                      bit_depth: 24,
                    },
                  ]
                : []),
              {
                key: 'Tulus - Monokrom.flac',
                name: 'Tulus - Monokrom.flac',
                size: '18.0 MB',
                size_bytes: 18874368,
                modified: '11 Des 2026, 13:00',
                download_url: '',
                track_id: '',
                title: 'Monokrom',
                artist: 'Tulus',
                album: '',
                meta_source: 'inferred',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });

    render(AdminStoragePage);
    // Berkas belum terindeks tetap menampilkan deteksi Artis otomatis.
    expect(await screen.findAllByText('Monokrom')).toHaveLength(2);
    expect(screen.getByText('Tulus')).toBeInTheDocument();

    const fileInput = screen.getByLabelText('Select audio files to upload') as HTMLInputElement;
    const flac = new File([new Uint8Array(12)], 'bye.flac', { type: 'audio/flac' });
    await user.upload(fileInput, flac);

    expect(await screen.findByText('Upload & auto-index queue')).toBeInTheDocument();
    expect((await screen.findAllByText('Ariana Grande')).length).toBeGreaterThanOrEqual(1);
    expect(uploaded).toBe(true);
    expect(screen.getByText('eternal sunshine')).toBeInTheDocument();

    // Filter cepat berdasarkan artis.
    const search = screen.getByLabelText('Filter title, artist, or album');
    await user.type(search, 'ariana');
    expect(screen.queryByText('Monokrom')).not.toBeInTheDocument();
    expect(screen.getAllByText('bye').length).toBeGreaterThanOrEqual(1);
  });

  it('mendukung hapus berkas satuan dan massal dengan konfirmasi <dialog>', async () => {
    const user = userEvent.setup();
    let objects = [
      {
        key: 'Ariana Grande/bye.flac',
        name: 'bye.flac',
        size: '21.8 MB',
        size_bytes: 22858956,
        modified: '11 Des 2026, 13:30',
        download_url: '',
        track_id: 'trk-1',
        title: 'bye',
        artist: 'Ariana Grande',
        album: 'eternal sunshine',
        meta_source: 'tag',
      },
      {
        key: 'Ariana Grande/warm.flac',
        name: 'warm.flac',
        size: '19.0 MB',
        size_bytes: 19922944,
        modified: '11 Des 2026, 13:31',
        download_url: '',
        track_id: 'trk-2',
        title: 'warm',
        artist: 'Ariana Grande',
        album: 'eternal sunshine',
        meta_source: 'tag',
      },
    ];
    const deletedBatches: string[][] = [];

    fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return new Response(JSON.stringify({ job: null }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }
      if (url === '/api/v1/storage/delete' && method === 'POST') {
        const parsed = JSON.parse(String(init?.body ?? '{}')) as { keys: string[] };
        deletedBatches.push(parsed.keys);
        const drop = new Set(parsed.keys);
        objects = objects.filter((o) => !drop.has(o.key));
        return new Response(
          JSON.stringify({
            deleted: parsed.keys,
            failed: [],
            deleted_count: parsed.keys.length,
            failed_count: 0,
            pruned_covers: 0,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          available: true,
          bucket: 'bank-musik',
          prefix: '',
          status: '',
          next: '',
          truncated: false,
          count_sudah: objects.length,
          count_belum: 0,
          segments: [],
          folders: [],
          objects,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });

    render(AdminStoragePage);
    expect(await screen.findAllByText('bye')).toHaveLength(2);

    // Hapus satuan lewat tombol ikon delete pada baris pertama.
    const delBtns = screen.getAllByRole('button', { name: 'Delete bye.flac' });
    await user.click(delBtns[0]);
    expect(await screen.findByText('Permanently delete file?')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /Delete permanently/i }));

    expect(deletedBatches).toEqual([['Ariana Grande/bye.flac']]);
    expect(screen.queryByText('bye')).not.toBeInTheDocument();

    // Hapus berkas tersisa lewat tombol massal "Delete selected (1)".
    const warmCheck = screen.getAllByRole('checkbox', { name: 'Select warm.flac' });
    await user.click(warmCheck[0]);
    await user.click(screen.getByRole('button', { name: /Delete selected \(1\)/i }));
    await user.click(screen.getByRole('button', { name: /Delete permanently/i }));

    expect(deletedBatches).toEqual([['Ariana Grande/bye.flac'], ['Ariana Grande/warm.flac']]);
    expect(await screen.findByText('No objects')).toBeInTheDocument();
  });

  it('menampilkan pratinjau Auto-sync folder lalu menjalankan job pemindahan R2', async () => {
    const user = userEvent.setup();
    let organizeStarted = false;

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/organize') && method === 'GET') {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              total_tracks: 2,
              already_organized: 0,
              pending_count: 2,
              pending: [
                {
                  track_id: 'trk-1',
                  title: 'bye',
                  artist: 'Ariana Grande',
                  album: 'eternal sunshine',
                  from: 'Ariana Grande - bye.flac',
                  to: 'Ariana Grande/eternal sunshine/Ariana Grande - bye.flac',
                },
                {
                  track_id: 'trk-2',
                  title: 'warm',
                  artist: 'Ariana Grande',
                  album: 'eternal sunshine',
                  from: 'Ariana Grande - warm.flac',
                  to: 'Ariana Grande/eternal sunshine/Ariana Grande - warm.flac',
                },
              ],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url === '/api/v1/storage/organize' && method === 'POST') {
        organizeStarted = true;
        return Promise.resolve(
          new Response(
            JSON.stringify({
              job_id: 'org-1',
              job: {
                id: 'org-1',
                kind: 'organize',
                status: 'done',
                percent: 100,
                total: 2,
                done: 2,
                ok: 2,
                failed: 0,
                created_at: 1733875200,
                finished_at: 1733875202,
                items: [
                  {
                    key: 'Ariana Grande - bye.flac',
                    target_key: 'Ariana Grande/eternal sunshine/Ariana Grande - bye.flac',
                    status: 'ok',
                    percent: 100,
                    outcome: 'dipindahkan',
                  },
                  {
                    key: 'Ariana Grande - warm.flac',
                    target_key: 'Ariana Grande/eternal sunshine/Ariana Grande - warm.flac',
                    status: 'ok',
                    percent: 100,
                    outcome: 'dipindahkan',
                  },
                ],
              },
            }),
            { status: 202, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            available: true,
            bucket: 'bank-musik',
            prefix: '',
            status: '',
            next: '',
            truncated: false,
            count_sudah: 2,
            count_belum: 0,
            segments: [],
            folders: [],
            objects: [
              {
                key: 'Ariana Grande - bye.flac',
                name: 'Ariana Grande - bye.flac',
                size: '21.8 MB',
                size_bytes: 22858956,
                modified: '11 Des 2026, 13:30',
                download_url: '',
                track_id: 'trk-1',
                title: 'bye',
                artist: 'Ariana Grande',
                album: 'eternal sunshine',
                meta_source: 'tag',
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findAllByText('bye')).toHaveLength(2);

    await user.click(screen.getByRole('button', { name: /Auto-sync folders/i }));
    expect(await screen.findByText('Auto-sync Artist / Album folders')).toBeInTheDocument();
    expect(
      screen.getByText(/Ariana Grande\/eternal sunshine\/Ariana Grande - bye\.flac/i),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Start auto-sync \(2\)/i }));
    expect(organizeStarted).toBe(true);
    expect(await screen.findByText('Folder auto-sync progress')).toBeInTheDocument();
    expect(screen.getByText('100%')).toBeInTheDocument();
  });

  it('menampilkan kartu pemakaian R2 server dengan rincian Global, Vault Pribadi, dan BYO R2', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            available: true,
            bucket: 'bank-music-flac',
            prefix: '',
            status: '',
            next: '',
            truncated: false,
            count_sudah: 2,
            count_belum: 0,
            segments: [],
            folders: [],
            objects: [],
            r2_storage: {
              configured: true,
              bucket: 'bank-music-flac',
              server_bytes: 150 * 1024 * 1024,
              server_tracks: 3,
              global_bytes: 100 * 1024 * 1024,
              global_tracks: 2,
              vault_bytes: 50 * 1024 * 1024,
              vault_tracks: 1,
              byo_bytes: 200 * 1024 * 1024,
              byo_tracks: 4,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findByText('Server R2 Storage')).toBeInTheDocument();
    expect(screen.getByText('150 MB')).toBeInTheDocument();
    expect(screen.getByText('3 indexed tracks')).toBeInTheDocument();
    expect(screen.getByText('Global')).toBeInTheDocument();
    expect(screen.getByText('100 MB')).toBeInTheDocument();
    expect(screen.getByText('67%')).toBeInTheDocument();
    expect(screen.getByText('Personal Vault')).toBeInTheDocument();
    expect(screen.getByText('50,0 MB')).toBeInTheDocument();
    expect(screen.getByText('33%')).toBeInTheDocument();
    expect(screen.getByText('BYO R2')).toBeInTheDocument();
    expect(screen.getByText('200 MB')).toBeInTheDocument();
    expect(screen.getByText('4 tracks · user buckets')).toBeInTheDocument();
  });

  it('tetap menampilkan kartu pemakaian dan BYO R2 saat R2 server belum aktif (mode disk)', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.startsWith('/api/v1/announcements') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ announcements: [], unread_count: 0 }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.startsWith('/api/v1/storage/jobs') && method === 'GET') {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            available: false,
            reason: 'Penjelajah hanya tersedia saat R2 terkonfigurasi.',
            bucket: '',
            prefix: '',
            status: '',
            next: '',
            truncated: false,
            count_sudah: 0,
            count_belum: 0,
            segments: [],
            folders: [],
            objects: [],
            r2_storage: {
              configured: false,
              server_bytes: 20 * 1024 * 1024,
              server_tracks: 1,
              global_bytes: 20 * 1024 * 1024,
              global_tracks: 1,
              vault_bytes: 0,
              vault_tracks: 0,
              byo_bytes: 80 * 1024 * 1024,
              byo_tracks: 2,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findByText('Server Storage Usage')).toBeInTheDocument();
    expect(screen.getByText('Local disk mode · Primary R2 not configured')).toBeInTheDocument();
    expect(screen.queryByText('Server R2 Storage')).not.toBeInTheDocument();
    expect(screen.getByText('BYO R2')).toBeInTheDocument();
    expect(screen.getByText('80,0 MB')).toBeInTheDocument();
    expect(screen.getByText('2 tracks · user buckets')).toBeInTheDocument();
  });

  it('filters mobile folder cards immediately, ignores stale cleared searches, and paginates active search', async () => {
    const user = userEvent.setup();
    let resolveDelayed: ((res: Response) => void) | null = null;
    const requestedUrls: string[] = [];

    const initialPayload = {
      available: true,
      bucket: 'bank-musik',
      prefix: '',
      status: '',
      next: '',
      truncated: false,
      count_sudah: 0,
      count_belum: 1,
      segments: [],
      folders: [
        { name: 'Beatles', path: 'Beatles/' },
        { name: 'Tulus', path: 'Tulus/' },
      ],
      objects: [
        {
          key: 'root.flac',
          name: 'root.flac',
          size: '5.0 MB',
          size_bytes: 5242880,
          modified: '28 Dec 2026',
          download_url: '',
          track_id: '',
        },
      ],
    };

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      requestedUrls.push(url);
      if (url.startsWith('/api/v1/storage/jobs')) {
        return Promise.resolve(
          new Response(JSON.stringify({ job: null }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('q=stale')) {
        return new Promise<Response>((resolve, reject) => {
          resolveDelayed = resolve;
          init?.signal?.addEventListener('abort', () => {
            reject(new DOMException('aborted', 'AbortError'));
          });
        });
      }
      if (url.includes('q=beatles') && !url.includes('after=')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              ...initialPayload,
              next: 'v1:200:',
              truncated: true,
              folders: [{ name: 'Beatles', path: 'Beatles/' }],
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify(initialPayload), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    });

    render(AdminStoragePage);
    expect(await screen.findAllByText('root.flac')).toHaveLength(2);

    const searchInput = screen.getByRole('searchbox', { name: /Filter title, artist, or album/i });
    await user.type(searchInput, 'beatles');

    // Mobile cards filter immediately before the debounced network request runs.
    const mobileList = document.querySelector('ul.keys-cards');
    expect(mobileList).toBeInTheDocument();
    expect(mobileList?.textContent).toContain('Beatles');
    expect(mobileList?.textContent).not.toContain('Tulus');

    // Wait for debounced search to complete and verify Next page keeps both q and after.
    const nextBtn = await screen.findByRole('button', { name: 'Next page' });
    await user.click(nextBtn);
    expect(requestedUrls.some((u) => u.includes('q=beatles') && u.includes('after=v1%3A200%3A'))).toBe(true);

    // Clearing while a search request is in flight must abort/ignore the stale response.
    await user.clear(searchInput);
    await new Promise((r) => setTimeout(r, 420));
    await user.type(searchInput, 'stale');
    await new Promise((r) => setTimeout(r, 420));
    expect(resolveDelayed).not.toBeNull();
    await user.clear(searchInput);
    resolveDelayed!(
      new Response(
        JSON.stringify({
          ...initialPayload,
          folders: [],
          objects: [
            {
              key: 'wrong-stale.flac',
              name: 'wrong-stale.flac',
              size: '1.0 MB',
              size_bytes: 1048576,
              modified: '28 Dec 2026',
              download_url: '',
              track_id: '',
            },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText('wrong-stale.flac')).not.toBeInTheDocument();
    expect(screen.getAllByText('root.flac').length).toBeGreaterThanOrEqual(1);
  });
});
