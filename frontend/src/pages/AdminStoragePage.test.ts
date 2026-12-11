import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminStoragePage from './AdminStoragePage.svelte';
import { session } from '../lib/session.svelte';
import { resetStorageJobStore } from '../lib/storageJob.svelte';

describe('AdminStoragePage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    resetStorageJobStore();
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

    // Tombol aksi di tabel harus berupa ikon (tanpa label teks "Indeks" / "Unduh").
    const indexBtns = screen.getAllByRole('button', { name: 'Indeks a.flac' });
    expect(indexBtns[0].textContent?.trim()).toBe('');
    const downloadLinks = screen.getAllByRole('link', { name: 'Unduh a.flac' });
    expect(downloadLinks[0].textContent?.trim()).toBe('');

    await user.click(screen.getByRole('button', { name: /Indeks semua yang belum/i }));

    expect(await screen.findByText('Sebagian gagal')).toBeInTheDocument();
    expect(screen.getByText('bukan berkas FLAC')).toBeInTheDocument();

    // Unmount lalu mount ulang (simulasi pindah halaman lalu kembali): status job tetap ada!
    first.unmount();
    render(AdminStoragePage);
    expect(await screen.findByText('Sebagian gagal')).toBeInTheDocument();
    expect(screen.getByText(/2 dari 2 berkas diproses/i)).toBeInTheDocument();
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
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url === '/api/v1/storage/jobs/job-run/cancel' && method === 'POST') {
        canceled = true;
        return Promise.resolve(
          new Response(
            JSON.stringify({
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
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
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
              job: {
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

    render(AdminStoragePage);
    expect(await screen.findAllByText('01.flac')).toHaveLength(2);

    await user.click(screen.getByRole('button', { name: /Indeks semua yang belum/i }));

    expect(await screen.findByText('72%')).toBeInTheDocument();
    expect(screen.getByText('Memproses · 45%')).toBeInTheDocument();

    const cancelBtn = screen.getByRole('button', { name: /Batalkan/i });
    await user.click(cancelBtn);

    expect(canceled).toBe(true);
    expect((await screen.findAllByText('Dibatalkan')).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('50%')).toBeInTheDocument();
  });
});
