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

function deferred<T>() {
  let resolve!: (val: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

let audioInstances: FakeAudio[] = [];

function makeTrack(id: string) {
  return {
    id,
    title: `Sample ${id}`,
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
}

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

    await mod.playTrack(makeTrack('trk-1') as never);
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

    await mod.playTrack(makeTrack('trk-1') as never);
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

  it('handles resetPlayer during a pending refresh without crashing', async () => {
    const mod = await import('./player.svelte');
    const pending = deferred<Record<string, unknown>>();
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=1',
        direct: false,
        expires_in: 60,
      })
      .mockReturnValueOnce(pending.promise);

    await mod.playTrack(makeTrack('trk-1') as never);
    mod.pausePlay();
    vi.advanceTimersByTime(50_000);

    const resumePromise = mod.resumePlay();
    mod.resetPlayer();
    pending.resolve({
      track_id: 'trk-1',
      url: 'https://stream.example.com/stream?exp=2',
      direct: false,
      expires_in: 900,
    });

    await expect(resumePromise).resolves.toBeUndefined();
    expect(mod.player.current).toBeNull();
    expect(audioInstances[0].src).toBe('');
  });

  it('ignores a stale refresh after switching tracks', async () => {
    const mod = await import('./player.svelte');
    const pending = deferred<Record<string, unknown>>();
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?t=1',
        direct: false,
        expires_in: 60,
      })
      .mockReturnValueOnce(pending.promise)
      .mockResolvedValueOnce({
        track_id: 'trk-2',
        url: 'https://stream.example.com/stream?t=2',
        direct: false,
        expires_in: 900,
      });

    await mod.playTrack(makeTrack('trk-1') as never);
    mod.pausePlay();
    vi.advanceTimersByTime(50_000);

    const resumePromise = mod.resumePlay();
    await mod.playTrack(makeTrack('trk-2') as never);
    pending.resolve({
      track_id: 'trk-1',
      url: 'https://stream.example.com/stream?t=stale',
      direct: false,
      expires_in: 900,
    });
    await resumePromise;

    expect(mod.player.current?.id).toBe('trk-2');
    expect(audioInstances[0].src).toBe('https://stream.example.com/stream?t=2');
  });

  it('keeps audio paused when pausePlay runs during refresh or error recovery', async () => {
    const mod = await import('./player.svelte');
    const pendingProactive = deferred<Record<string, unknown>>();
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=1',
        direct: false,
        expires_in: 60,
      })
      .mockReturnValueOnce(pendingProactive.promise);

    await mod.playTrack(makeTrack('trk-1') as never);
    const el = audioInstances[0];
    el.play.mockClear();
    mod.pausePlay();
    vi.advanceTimersByTime(50_000);

    const resumePromise = mod.resumePlay();
    mod.pausePlay();
    pendingProactive.resolve({
      track_id: 'trk-1',
      url: 'https://stream.example.com/stream?exp=2',
      direct: false,
      expires_in: 900,
    });
    await resumePromise;
    expect(el.play).not.toHaveBeenCalled();

    const pendingErr = deferred<Record<string, unknown>>();
    getTrackStreamMock.mockReturnValueOnce(pendingErr.promise);
    el.dispatchEvent(new Event('error'));
    mod.pausePlay();
    pendingErr.resolve({
      track_id: 'trk-1',
      url: 'https://stream.example.com/stream?exp=3',
      direct: false,
      expires_in: 900,
    });
    await vi.runAllTimersAsync();
    expect(el.play).not.toHaveBeenCalled();
  });

  it('shares a pending refresh across concurrent resumePlay calls', async () => {
    const mod = await import('./player.svelte');
    const pending = deferred<Record<string, unknown>>();
    getTrackStreamMock
      .mockResolvedValueOnce({
        track_id: 'trk-1',
        url: 'https://stream.example.com/stream?exp=1',
        direct: false,
        expires_in: 60,
      })
      .mockReturnValueOnce(pending.promise);

    await mod.playTrack(makeTrack('trk-1') as never);
    const el = audioInstances[0];
    el.play.mockClear();
    mod.pausePlay();
    vi.advanceTimersByTime(50_000);

    const first = mod.resumePlay();
    const second = mod.resumePlay();
    expect(el.play).not.toHaveBeenCalled();

    pending.resolve({
      track_id: 'trk-1',
      url: 'https://stream.example.com/stream?exp=2',
      direct: false,
      expires_in: 900,
    });
    await Promise.all([first, second]);

    expect(getTrackStreamMock).toHaveBeenCalledTimes(2);
    expect(el.src).toBe('https://stream.example.com/stream?exp=2');
    expect(el.play).toHaveBeenCalledTimes(1);
  });

  it('does not proactively reload permanent /media fallback URLs past expires_in', async () => {
    const mod = await import('./player.svelte');
    getTrackStreamMock.mockResolvedValueOnce({
      track_id: 'trk-1',
      url: '/api/v1/library/tracks/trk-1/media',
      direct: false,
      expires_in: 60,
    });

    await mod.playTrack(makeTrack('trk-1') as never);
    const el = audioInstances[0];
    el.play.mockClear();
    mod.pausePlay();

    vi.advanceTimersByTime(120_000);
    await mod.resumePlay();

    expect(getTrackStreamMock).toHaveBeenCalledTimes(1);
    expect(el.play).toHaveBeenCalledTimes(1);
  });
});
