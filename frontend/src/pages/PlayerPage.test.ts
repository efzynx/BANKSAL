import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import PlayerPage from './PlayerPage.svelte';
import { session } from '../lib/session.svelte';
import { resetPlayer } from '../lib/player.svelte';

describe('PlayerPage (BANKSAL v2 Hybrid Library)', () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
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

  it('memuat album & track Hybrid dan mengganti filter scope ke Vault Pribadi', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/library/albums')) {
        const personalOnly = url.includes('scope=personal');
        return Promise.resolve(
          new Response(
            JSON.stringify({
              albums: personalOnly
                ? [
                    {
                      album: 'Eternal Sunshine',
                      artist: 'Ariana Grande',
                      year: 2024,
                      track_count: 1,
                      duration_ms: 165000,
                      scope: 'personal',
                      added_at: 1700000000,
                    },
                  ]
                : [
                    {
                      album: 'Nicole',
                      artist: 'NIKI',
                      year: 2022,
                      track_count: 1,
                      duration_ms: 219000,
                      scope: 'global',
                      added_at: 1700000000,
                    },
                  ],
              total: 1,
              scope: personalOnly ? 'personal' : 'all',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('/api/v1/library/tracks')) {
        const personalOnly = url.includes('scope=personal');
        return Promise.resolve(
          new Response(
            JSON.stringify({
              tracks: [
                {
                  id: personalOnly ? 'trk-vault' : 'trk-global',
                  title: personalOnly ? 'Bye' : 'High School in Jakarta',
                  artist: personalOnly ? 'Ariana Grande' : 'NIKI',
                  album: personalOnly ? 'Eternal Sunshine' : 'Nicole',
                  duration_ms: 180000,
                  duration: 180,
                  codec: 'flac',
                  container: 'flac',
                  quality: 'LOSSLESS',
                  sample_rate: 96000,
                  bit_depth: 24,
                  size_bytes: 35000000,
                  scope: personalOnly ? 'personal' : 'global',
                  has_lyrics: true,
                  lyrics_synced: true,
                  favorite: false,
                  added_at: 1700000000,
                },
              ],
              total: 1,
              scope: personalOnly ? 'personal' : 'all',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      return Promise.resolve(new Response('{}', { status: 200 }));
    });

    const user = userEvent.setup();
    render(PlayerPage);

    expect(await screen.findByText('High School in Jakarta')).toBeInTheDocument();
    expect(screen.getByText('24/96')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Vault Pribadi/i }));
    expect(await screen.findByText('Bye')).toBeInTheDocument();
    expect(screen.getByText('Eternal Sunshine')).toBeInTheDocument();
  });

  it('membuka detail album dengan tata letak simetris dan daftar track bernomor', async () => {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/api/v1/library/tracks') && url.includes('album=Nicole')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              tracks: [
                {
                  id: 'trk-alb-1',
                  title: 'Before',
                  artist: 'NIKI',
                  album: 'Nicole',
                  track_no: 1,
                  duration_ms: 230000,
                  duration: 230,
                  codec: 'flac',
                  container: 'flac',
                  quality: 'HI_RES_LOSSLESS',
                  sample_rate: 96000,
                  bit_depth: 24,
                  size_bytes: 40000000,
                  scope: 'global',
                  has_lyrics: false,
                  lyrics_synced: false,
                  favorite: false,
                  added_at: 1700000000,
                },
                {
                  id: 'trk-alb-2',
                  title: 'High School in Jakarta',
                  artist: 'NIKI',
                  album: 'Nicole',
                  track_no: 2,
                  duration_ms: 219000,
                  duration: 219,
                  codec: 'flac',
                  container: 'flac',
                  quality: 'HI_RES_LOSSLESS',
                  sample_rate: 96000,
                  bit_depth: 24,
                  size_bytes: 38000000,
                  scope: 'global',
                  has_lyrics: false,
                  lyrics_synced: false,
                  favorite: false,
                  added_at: 1700000000,
                },
              ],
              total: 2,
              scope: 'all',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('/api/v1/library/albums')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              albums: [
                {
                  album: 'Nicole',
                  artist: 'NIKI',
                  year: 2022,
                  track_count: 2,
                  duration_ms: 449000,
                  scope: 'global',
                  added_at: 1700000000,
                },
              ],
              total: 1,
              scope: 'all',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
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

    const user = userEvent.setup();
    render(PlayerPage);

    const albumCard = await screen.findByText('Nicole');
    await user.click(albumCard);

    expect(await screen.findByRole('button', { name: 'Kembali ke Album' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Putar album' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Simpan album offline' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Putar track 1: Before' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Putar track 2: High School in Jakarta' })).toBeInTheDocument();
  });
});
