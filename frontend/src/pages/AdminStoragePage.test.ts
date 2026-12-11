import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import AdminStoragePage from './AdminStoragePage.svelte';
import { session } from '../lib/session.svelte';

describe('AdminStoragePage', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    session.authenticated = true;
    session.csrf = 'csrf-ok';
    session.user = { id: 1, username: 'owner', display: 'Owner', role: 'owner' };
  });

  it('memulai job indeks asinkron dan menampilkan status akhir partial per berkas', async () => {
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

    // 1) Initial GET /api/v1/storage
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify(listPayload), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    render(AdminStoragePage);
    expect(await screen.findAllByText('a.flac')).toHaveLength(2); // tabel + kartu mobile

    // 2) POST /api/v1/storage/index -> 202 dengan job selesai partial langsung (untuk uji tanpa jeda 1s)
    fetchMock.mockResolvedValueOnce(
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
    // 3) Reload GET /api/v1/storage setelah selesai
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ ...listPayload, count_sudah: 1, count_belum: 1 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await user.click(screen.getByRole('button', { name: /Indeks semua yang belum/i }));

    expect(await screen.findByText('Sebagian gagal')).toBeInTheDocument();
    expect(screen.getByText('bukan berkas FLAC')).toBeInTheDocument();
    expect(screen.getByText(/2 dari 2 berkas diproses/i)).toBeInTheDocument();
  });
});
