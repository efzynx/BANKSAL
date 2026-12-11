import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
  clearAllOfflineTracks,
  isTrackOffline,
  offlineState,
  resetOfflineCorsCache,
  saveTrackOffline,
  saveTracksOffline,
} from './offline.svelte';
import type { ApiPlayerTrack } from './api';

function makeTrack(id: string, title: string): ApiPlayerTrack {
  return {
    id,
    title,
    artist: 'Billie Eilish',
    album: 'Happier Than Ever',
    duration_ms: 244000,
    duration: 244,
    codec: 'flac',
    container: 'flac',
    quality: 'LOSSLESS',
    sample_rate: 44100,
    bit_depth: 16,
    size_bytes: 16,
    scope: 'global',
    has_lyrics: false,
    lyrics_synced: false,
    favorite: false,
    added_at: 1700000000,
  };
}

describe('offline PWA audio saver (CORS R2 fallback)', () => {
  const fetchMock = vi.fn();
  const cacheStore = new Map<string, Response>();

  beforeEach(async () => {
    fetchMock.mockReset();
    cacheStore.clear();
    resetOfflineCorsCache();

    vi.stubGlobal('fetch', fetchMock);
    vi.stubGlobal('caches', {
      open: vi.fn(async () => ({
        put: vi.fn(async (key: string, resp: Response) => {
          cacheStore.set(key, resp);
        }),
        match: vi.fn(async (key: string) => cacheStore.get(key)),
        delete: vi.fn(async (key: string) => cacheStore.delete(key)),
      })),
      delete: vi.fn(async () => {
        cacheStore.clear();
        return true;
      }),
    });

    await clearAllOfflineTracks();
  });

  it('otomatis fallback ke /media?proxy=1 saat R2 memblokir CORS dan melewatkan R2 pada batch berikutnya', async () => {
    const t1 = makeTrack('trk-1', 'Getting Older');
    const t2 = makeTrack('trk-2', 'Halley Comet');

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/stream')) {
        const id = url.includes('trk-2') ? 'trk-2' : 'trk-1';
        return Promise.resolve(
          new Response(
            JSON.stringify({
              track_id: id,
              url: `https://bucket-test.r2.cloudflarestorage.com/Music/${id}.flac?X-Amz-Signature=abc`,
              direct: true,
              expires_in: 900,
              codec: 'flac',
              container: 'flac',
              quality: 'LOSSLESS',
              mime_type: 'audio/flac',
              size_bytes: 16,
              scope: 'global',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('r2.cloudflarestorage.com')) {
        return Promise.reject(new TypeError('NetworkError when attempting to fetch resource.'));
      }
      if (url.includes('/media?proxy=1')) {
        const bytes = new Uint8Array([102, 76, 97, 67, 1, 2, 3, 4]);
        return Promise.resolve(
          new Response(bytes, {
            status: 200,
            headers: {
              'Content-Type': 'audio/flac',
              'Content-Length': String(bytes.byteLength),
            },
          }),
        );
      }
      return Promise.resolve(new Response('{}', { status: 404 }));
    });

    await saveTrackOffline(t1);
    expect(isTrackOffline('trk-1')).toBe(true);
    expect(offlineState.downloading['trk-1']).toBeUndefined();

    // Batch berikutnya pada host R2 yang sama harus langsung pakai proxy (tidak hit R2 lagi).
    fetchMock.mockClear();
    const batch = await saveTracksOffline([t1, t2]);
    expect(batch).toEqual({ saved: 2, failed: 0 });
    expect(isTrackOffline('trk-2')).toBe(true);

    const calledUrls = fetchMock.mock.calls.map((c) => String(c[0]));
    expect(calledUrls.some((u) => u.includes('r2.cloudflarestorage.com'))).toBe(false);
    expect(calledUrls.some((u) => u.includes('/api/v1/library/tracks/trk-2/media?proxy=1'))).toBe(true);
  });

  it('memakai URL presigned R2 langsung tanpa proxy saat CORS R2 diizinkan', async () => {
    const t1 = makeTrack('trk-cors-ok', 'Direct R2');

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/stream')) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              track_id: 'trk-cors-ok',
              url: 'https://cors-enabled.r2.cloudflarestorage.com/Music/ok.flac',
              direct: true,
              expires_in: 900,
              codec: 'flac',
              container: 'flac',
              quality: 'LOSSLESS',
              mime_type: 'audio/flac',
              size_bytes: 8,
              scope: 'global',
            }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
          ),
        );
      }
      if (url.includes('cors-enabled.r2.cloudflarestorage.com')) {
        const bytes = new Uint8Array([102, 76, 97, 67]);
        return Promise.resolve(
          new Response(bytes, {
            status: 200,
            headers: {
              'Content-Type': 'audio/flac',
              'Content-Length': String(bytes.byteLength),
            },
          }),
        );
      }
      return Promise.resolve(new Response('{}', { status: 404 }));
    });

    await saveTrackOffline(t1);
    expect(isTrackOffline('trk-cors-ok')).toBe(true);

    const calledUrls = fetchMock.mock.calls.map((c) => String(c[0]));
    expect(calledUrls.some((u) => u.includes('?proxy=1'))).toBe(false);
  });
});
