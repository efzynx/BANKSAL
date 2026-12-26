import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import NowPlayingPage from './NowPlayingPage.svelte';
import App from '../App.svelte';
import { session } from '../lib/session.svelte';
import { player, resetPlayer } from '../lib/player.svelte';
import { setDepthAura } from '../lib/theme.svelte';
import { navigate } from '../lib/router.svelte';
import type { ApiPlayerTrack } from '../lib/api';

const sampleTrack: ApiPlayerTrack = {
  id: 'trk-now-1',
  title: 'Eternal Sunshine',
  artist: 'Ariana Grande',
  album: 'Eternal Sunshine',
  duration_ms: 210000,
  duration: 210,
  codec: 'flac',
  container: 'flac',
  quality: 'HI_RES_LOSSLESS',
  sample_rate: 96000,
  bit_depth: 24,
  size_bytes: 42000000,
  scope: 'personal',
  has_lyrics: true,
  lyrics_synced: true,
  favorite: false,
  added_at: 1700000000,
};

describe('NowPlayingPage & App mini-player visibility', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
    window.localStorage.clear();
    setDepthAura(true);
    resetPlayer();
    session.authenticated = true;
    session.loading = false;
    session.csrf = 'csrf-test';
    session.user = {
      id: 2,
      username: 'alice',
      display: 'Alice',
      role: 'member',
      tier: 'pro',
      storage_quota_bytes: 5 * 1024 * 1024 * 1024,
      storage_used_bytes: 1024 * 1024 * 500,
      byo_storage_enabled: true,
      byo_active: true,
    };
  });

  it('menyembunyikan Lirik & Antrean secara default dan tidak menduplikasi kontrol di Main Player', async () => {
    player.current = { ...sampleTrack };
    player.queue = [{ ...sampleTrack }];
    player.queueIndex = 0;

    const user = userEvent.setup();
    render(NowPlayingPage);

    expect(screen.getByRole('heading', { name: 'Eternal Sunshine' })).toBeInTheDocument();

    // Lirik & Antrean tidak tampil sebelum diklik.
    expect(screen.queryByText('Lirik Sinkron')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Layar Penuh' })).not.toBeInTheDocument();
    expect(player.lyricsOpen).toBe(false);
    expect(player.queueOpen).toBe(false);

    // Masing-masing kontrol utilitas hanya muncul 1 kali.
    expect(screen.getAllByRole('button', { name: 'Favorit' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Simpan offline' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Tampilkan lirik' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Tampilkan antrean' })).toHaveLength(1);

    // Spesifikasi audio sebaris bersih & aria-valuetext slider aktif.
    expect(screen.getByText(/Eternal Sunshine · FLAC · 24-bit \/ 96 kHz/i)).toBeInTheDocument();
    expect(screen.getByRole('slider', { name: 'Posisi lagu' })).toHaveAttribute('aria-valuetext');
    expect(screen.getByRole('slider', { name: 'Volume' })).toHaveAttribute('aria-valuetext');

    // Tab inline desktop ANTREAN | LIRIK bekerja.
    const tabQueue = screen.getByRole('tab', { name: /ANTREAN/i });
    const tabLyrics = screen.getByRole('tab', { name: /LIRIK/i });
    expect(tabQueue).toHaveAttribute('aria-selected', 'true');
    expect(tabLyrics).toHaveAttribute('aria-selected', 'false');
    await user.click(tabLyrics);
    expect(tabLyrics).toHaveAttribute('aria-selected', 'true');
    expect(tabQueue).toHaveAttribute('aria-selected', 'false');

    // Pilihan Piringan/Sampul tidak lagi ada di menu ⋮ (otomatis Piringan desktop / Sampul mobile),
    // digantikan pengaturan Latar kedalaman.
    expect(screen.queryByRole('button', { name: 'Piringan' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Sampul' })).not.toBeInTheDocument();
    const auraBtn = screen.getByRole('button', { name: /Latar kedalaman/i });
    expect(auraBtn).toHaveAttribute('aria-pressed', 'true');
    expect(document.querySelector('.now-aura')).toBeInTheDocument();
    await user.click(auraBtn);
    expect(auraBtn).toHaveAttribute('aria-pressed', 'false');
    expect(document.querySelector('.now-aura')).not.toBeInTheDocument();
    await user.click(auraBtn);
    expect(auraBtn).toHaveAttribute('aria-pressed', 'true');

    // Klik Lirik -> buka/tutup drawer lirik.
    const lyricsBtn = screen.getByRole('button', { name: 'Tampilkan lirik' });
    await user.click(lyricsBtn);
    expect(player.lyricsOpen).toBe(true);
    await user.click(lyricsBtn);
    expect(player.lyricsOpen).toBe(false);

    // Klik Antrean -> buka/tutup drawer antrean.
    const queueBtn = screen.getByRole('button', { name: 'Tampilkan antrean' });
    await user.click(queueBtn);
    expect(player.queueOpen).toBe(true);
    await user.click(queueBtn);
    expect(player.queueOpen).toBe(false);
  });

  it('tidak menampilkan mini player mengambang saat berada di halaman /now', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/session')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              authenticated: true,
              csrf: 'csrf-test',
              user: session.user,
              server: { version: '2.0.0', library_mode: 'hybrid', storage: 'r2' },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('/api/v1/library/albums')) {
        return Promise.resolve(
          new Response(JSON.stringify({ albums: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('/api/v1/library/tracks')) {
        return Promise.resolve(
          new Response(JSON.stringify({ tracks: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response('{}', { status: 200 }));
    });

    navigate('/app/now');
    player.current = { ...sampleTrack };
    player.queue = [{ ...sampleTrack }];
    player.queueIndex = 0;

    render(App);

    expect(await screen.findByRole('region', { name: 'Deck Now Playing' })).toBeInTheDocument();
    expect(screen.queryByRole('complementary', { name: 'Pemutar aktif' })).not.toBeInTheDocument();
    // /now standalone tidak menampilkan sidebar/navbar utama.
    expect(screen.queryByRole('complementary', { name: 'Navigasi utama' })).not.toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Navigasi bawah' })).not.toBeInTheDocument();
  });

  it('menghapus menu Player dari sidebar/dock dan membuka Main Player sebagai overlay dari mini player', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/session')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              authenticated: true,
              csrf: 'csrf-test',
              user: session.user,
              server: { version: '2.0.0', library_mode: 'hybrid', storage: 'r2' },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('/api/v1/library/albums')) {
        return Promise.resolve(
          new Response(JSON.stringify({ albums: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('/api/v1/library/tracks')) {
        return Promise.resolve(
          new Response(JSON.stringify({ tracks: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response('{}', { status: 200 }));
    });

    navigate('/app/player');
    player.current = { ...sampleTrack };
    player.queue = [{ ...sampleTrack }];
    player.queueIndex = 0;

    const user = userEvent.setup();
    render(App);

    // Menu navigasi tidak lagi memiliki link /now.
    expect(await screen.findByRole('complementary', { name: 'Navigasi utama' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Now Playing Deck' })).not.toBeInTheDocument();
    const dockLinks = Array.from(
      screen.getByRole('navigation', { name: 'Navigasi bawah' }).querySelectorAll('a'),
    ).map((a) => a.getAttribute('href'));
    expect(dockLinks).not.toContain('/app/now');

    // Klik mini player -> membuka Main Player overlay (<dialog> layar penuh).
    expect(player.nowOpen).toBe(false);
    await user.click(screen.getByRole('button', { name: /Buka pemutar utama: Eternal Sunshine/i }));
    expect(player.nowOpen).toBe(true);

    const closeBtn = await screen.findByRole('button', { name: 'Tutup pemutar' });
    expect(closeBtn).toBeInTheDocument();
    await user.click(closeBtn);
    expect(player.nowOpen).toBe(false);
  });

  it('mengubah tombol tengah Click-Wheel antara kontrol putar dan aksi utilitas', async () => {
    player.current = { ...sampleTrack };
    player.queue = [{ ...sampleTrack }];
    player.queueIndex = 0;

    const user = userEvent.setup();
    const { container } = render(NowPlayingPage);

    const surface = container.querySelector('.dap-controls-surface');
    expect(surface).toHaveAttribute('data-wheel-mode', 'transport');

    const openQuickMenuBtn = screen.getByRole('button', { name: 'Buka menu aksi cepat' });
    expect(openQuickMenuBtn).toHaveAttribute('aria-pressed', 'false');
    await user.click(openQuickMenuBtn);

    expect(surface).toHaveAttribute('data-wheel-mode', 'utility');
    const backToTransportBtn = screen.getByRole('button', { name: 'Kembali ke kontrol putar' });
    expect(backToTransportBtn).toHaveAttribute('aria-pressed', 'true');

    expect(screen.getAllByRole('button', { name: 'Favorit' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Simpan offline' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: /^Mode ulang:/i })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Tampilkan lirik' })).toHaveLength(1);
    expect(screen.getAllByRole('button', { name: 'Tampilkan antrean' })).toHaveLength(1);

    await user.click(backToTransportBtn);
    expect(surface).toHaveAttribute('data-wheel-mode', 'transport');
    expect(screen.getByRole('button', { name: 'Buka menu aksi cepat' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
  });

  it('membuka layar Antrean dan Lirik gaya pendamping penuh dari kontrol pemutar utama', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/session')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              authenticated: true,
              csrf: 'csrf-test',
              user: session.user,
              server: { version: '2.0.0', library_mode: 'hybrid', storage: 'r2' },
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('/api/v1/library/albums')) {
        return Promise.resolve(
          new Response(JSON.stringify({ albums: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      if (url.includes('/api/v1/library/tracks')) {
        return Promise.resolve(
          new Response(JSON.stringify({ tracks: [], total: 0, scope: 'all' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(new Response('{}', { status: 200 }));
    });

    navigate('/app/player');
    player.current = { ...sampleTrack };
    player.queue = [
      { ...sampleTrack },
      { ...sampleTrack, id: 'trk-now-2', title: 'We Can’t Be Friends' },
    ];
    player.queueIndex = 0;

    const user = userEvent.setup();
    render(App);

    await user.click(
      await screen.findByRole('button', { name: /Buka pemutar utama: Eternal Sunshine/i }),
    );
    expect(player.nowOpen).toBe(true);

    // Buka Antrean dari Main Player -> tampilkan layout pendamping antrean bernomor.
    const queueBtn = await screen.findByRole('button', { name: 'Tampilkan antrean' });
    await user.click(queueBtn);

    const closeQueueBtn = await screen.findByRole('button', { name: 'Tutup antrean putar' });
    const queueSheet = closeQueueBtn.closest('dialog')!;
    expect(within(queueSheet).getByRole('button', { name: 'Tambah ke favorit' })).toBeInTheDocument();
    expect(within(queueSheet).getByRole('button', { name: 'Unduh lagu offline' })).toBeInTheDocument();
    expect(within(queueSheet).getByText('1')).toBeInTheDocument();
    expect(within(queueSheet).getByText('2')).toBeInTheDocument();
    expect(within(queueSheet).getByText('We Can’t Be Friends')).toBeInTheDocument();

    // Pindah langsung ke Lirik dari tombol switch di mini-bar bawah companion sheet.
    await user.click(within(queueSheet).getByRole('button', { name: 'Buka lirik lagu' }));
    expect(screen.queryByRole('button', { name: 'Tutup antrean putar' })).not.toBeInTheDocument();

    const closeLyricsBtn = await screen.findByRole('button', { name: 'Tutup lirik lagu' });
    const lyricsSheet = closeLyricsBtn.closest('dialog')!;
    expect(within(lyricsSheet).getByRole('button', { name: 'Buka antrean putar' })).toBeInTheDocument();

    // Klik mini-bar track untuk kembali ke Main Player deck.
    await user.click(within(lyricsSheet).getByTitle('Kembali ke tampilan putar utama'));
    expect(screen.queryByRole('button', { name: 'Tutup lirik lagu' })).not.toBeInTheDocument();
    expect(player.nowOpen).toBe(true);
  });
});
