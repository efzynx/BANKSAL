import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const getTrackStreamMock = vi.fn();

vi.mock('./api', () => ({
  api: {
    getTrackStream: (...args: unknown[]) => getTrackStreamMock(...args),
    getTrackLyrics: vi.fn().mockResolvedValue({ synced: false, lyrics: '', lines: [] }),
    recordHistory: vi.fn().mockResolvedValue({}),
    addFavorite: vi.fn().mockResolvedValue({}),
    removeFavorite: vi.fn().mockResolvedValue({}),
  },
  apiAssetUrl: (path: string) =>
    path.startsWith('http://') || path.startsWith('https://')
      ? path
      : `https://api.example.com${path.startsWith('/') ? path : `/${path}`}`,
}));

vi.mock('./offline.svelte', () => ({
  isTrackOffline: vi.fn(() => false),
  getOfflineAudioBlobUrl: vi.fn().mockResolvedValue(null),
}));

vi.mock('./toast.svelte', () => ({
  showToast: vi.fn(),
}));

class FakeAudio extends EventTarget {
  src = '';
  preload = '';
  volume = 1;
  muted = false;
  currentTime = 0;
  duration = 300;
  readyState = 1;
  play = vi.fn().mockResolvedValue(undefined);
  pause = vi.fn();
  removeAttribute(name: string) {
    if (name === 'src') this.src = '';
  }
}

let audioInstances: FakeAudio[] = [];

describe('player stream URL refresh', () => {
  beforeEach(() => {
    vi.resetModules();
    vi.useFakeTimers();
    audioInstances = [];
    getTrackStreamMock.mockReset();
    vi.stubGlobal(
      'Audio',
      class extends FakeAudio {
        constructor() {
          super();
          audioInstances.push(this);
        }
      },
    );
  });

  afterEach(async () => {
    const mod = await import('./player.svelte');
    mod.resetPlayer();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const sampleTrack = {
    id: 'trk-1',
    title: 'Sample',
    artist: 'Artist',
    album: 'Album',
    duration: 300,
    duration_ms: 300_000,
    codec: 'flac',
    container: 'flac',
    quality: 'LOSSLESS',
    sample_rate: 44100,
    bit_depth: 16,
    channels: 2,
    bitrate: 900,
    size_bytes: 20_000_000,
    scope: 'global',
    favorite: false,
  };

  it('refreshes an expiring stream URL proactively on resumePlay and preserves position', async () => {
    const mod = await import('./player.svelte');
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=1',
        direct: false,
        expires_in: 60,
      })
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=2',
        direct: false,
        expires_in: 900,
      });

    await mod.playTrack(sampleTrack as never);
    const el = audioInstances[0];
    el.currentTime = 123;
    mod.pausePlay();

    vi.advanceTimersByTime(50_000);
    await mod.resumePlay();

    expect(getTrackStreamMock).toHaveBeenCalledTimes(2);
    expect(el.src).toBe('https://stream.example.com/stream?exp=2');
    expect(el.currentTime).toBe(123);
  });

  it('retries once on audio error and stops retrying after a second failure', async () => {
    const mod = await import('./player.svelte');
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=1',
        direct: false,
        expires_in: 900,
      })
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=2',
        direct: false,
        expires_in: 900,
      });

    await mod.playTrack(sampleTrack as never);
    const el = audioInstances[0];
    el.currentTime = 87;

    el.dispatchEvent(new Event('error'));
    await vi.runAllTimersAsync();
    await Promise.resolve();

    expect(getTrackStreamMock).toHaveBeenCalledTimes(2);
    expect(el.src).toBe('https://stream.example.com/stream?exp=2');
    expect(el.currentTime).toBe(87);

    el.dispatchEvent(new Event('error'));
    await vi.runAllTimersAsync();

    expect(getTrackStreamMock).toHaveBeenCalledTimes(2);
    expect(mod.player.error).toContain('Gagal memuat aliran audio');
  });
});
