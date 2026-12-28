// Audio Engine & State Pemutar Lossless BANKSAL v2.
// Mengelola satu instans HTMLAudioElement persisten lintas halaman SPA,
// antrean putar, Shuffle/Repeat, sinkronisasi lirik LRC, MediaSession API,
// pencatatan riwayat putar, dan fallback otomatis ke Cache Offline PWA.

import {
  api,
  apiAssetUrl,
  type ApiLyricLine,
  type ApiPlayerTrack,
  type ApiStreamResponse,
} from './api';
import { getOfflineAudioBlobUrl, isTrackOffline } from './offline.svelte';
import { showToast } from './toast.svelte';
import { tr } from './i18n.svelte';

export type RepeatMode = 'off' | 'all' | 'one';

export interface PlayerState {
  current: ApiPlayerTrack | null;
  queue: ApiPlayerTrack[];
  queueIndex: number;
  playing: boolean;
  buffering: boolean;
  currentTime: number;
  duration: number;
  volume: number;
  muted: boolean;
  shuffle: boolean;
  repeat: RepeatMode;
  fromOfflineCache: boolean;
  nowOpen: boolean;
  lyricsOpen: boolean;
  queueOpen: boolean;
  lyricsLoading: boolean;
  lyricsSynced: boolean;
  lyricsText: string;
  lyricsLines: ApiLyricLine[];
  error: string;
}

const VOLUME_STORAGE_KEY = 'banksal_player_volume';

function loadSavedVolume(): number {
  if (typeof window === 'undefined') return 0.9;
  try {
    const v = Number(window.localStorage.getItem(VOLUME_STORAGE_KEY));
    if (Number.isFinite(v) && v >= 0 && v <= 1) return v;
  } catch {
    // Abaikan bila localStorage tidak tersedia.
  }
  return 0.9;
}

export const player: PlayerState = $state({
  current: null,
  queue: [],
  queueIndex: -1,
  playing: false,
  buffering: false,
  currentTime: 0,
  duration: 0,
  volume: loadSavedVolume(),
  muted: false,
  shuffle: false,
  repeat: 'off',
  fromOfflineCache: false,
  nowOpen: false,
  lyricsOpen: false,
  queueOpen: false,
  lyricsLoading: false,
  lyricsSynced: false,
  lyricsText: '',
  lyricsLines: [],
  error: '',
});

type RefreshResult = 'refreshed' | 'stale' | 'failed';

let audioEl: HTMLAudioElement | null = null;
let currentBlobUrl: string | null = null;
let loadSeq = 0;
let scrobbledTrackId = '';
let wantPlay = false;
let streamExpiresAtMs = 0;
let pendingRefresh: Promise<RefreshResult> | null = null;
let pendingRefreshSeq = -1;
let streamRetryTrackId = '';
let streamRetryUsed = false;

const STREAM_REFRESH_MARGIN_MS = 15_000;
function audioLoadError(): string {
  return tr(
    'Failed to load audio stream. Check your connection or try playing again.',
    'Gagal memuat aliran audio. Periksa koneksi atau coba putar ulang.',
  );
}

function isExpiringStream(stream: ApiStreamResponse): boolean {
  if (stream.direct) return true;
  const raw = (stream.url || '').trim();
  if (!/^https?:\/\//i.test(raw)) return false;
  try {
    return !new URL(raw).pathname.endsWith('/media');
  } catch {
    return false;
  }
}

function setStreamExpiry(stream: ApiStreamResponse) {
  streamExpiresAtMs =
    isExpiringStream(stream) && typeof stream.expires_in === 'number' && stream.expires_in > 0
      ? Date.now() + stream.expires_in * 1000
      : 0;
}

function refreshStreamAndResume(savedTime: number): Promise<RefreshResult> {
  const cur = player.current;
  const el = audioEl;
  if (!cur || !el || player.fromOfflineCache) {
    return Promise.resolve('failed');
  }
  const seq = loadSeq;
  if (pendingRefresh && pendingRefreshSeq === seq) {
    return pendingRefresh;
  }

  const trackId = cur.id;
  pendingRefreshSeq = seq;
  player.buffering = true;
  player.error = '';

  const task = (async (): Promise<RefreshResult> => {
    try {
      const stream = await api.getTrackStream(trackId);
      if (seq !== loadSeq || player.current?.id !== trackId) return 'stale';
      setStreamExpiry(stream);
      const srcUrl = stream.direct ? stream.url : apiAssetUrl(stream.url);
      const applySeek = () => {
        if (seq === loadSeq && player.current?.id === trackId && savedTime > 0) {
          try {
            el.currentTime = savedTime;
          } catch {
            // Ignore seek errors if duration metadata is not yet available.
          }
        }
      };
      el.addEventListener('loadedmetadata', applySeek, { once: true });
      el.src = srcUrl;
      if (el.readyState >= 1) {
        el.removeEventListener('loadedmetadata', applySeek);
        applySeek();
      }
      if (wantPlay && seq === loadSeq && player.current?.id === trackId) {
        await el.play();
      } else if (seq === loadSeq && player.current?.id === trackId) {
        player.buffering = false;
      }
      if (seq !== loadSeq || player.current?.id !== trackId) return 'stale';
      return 'refreshed';
    } catch {
      if (seq !== loadSeq || player.current?.id !== trackId) return 'stale';
      player.playing = false;
      player.buffering = false;
      return 'failed';
    } finally {
      if (pendingRefreshSeq === seq) {
        pendingRefresh = null;
        pendingRefreshSeq = -1;
      }
    }
  })();

  pendingRefresh = task;
  return task;
}

function revokeBlob() {
  if (currentBlobUrl) {
    URL.revokeObjectURL(currentBlobUrl);
    currentBlobUrl = null;
  }
}

function ensureAudio(): HTMLAudioElement | null {
  if (typeof window === 'undefined' || typeof Audio === 'undefined') return null;
  if (audioEl) return audioEl;

  const el = new Audio();
  el.preload = 'metadata';
  el.volume = player.volume;
  el.muted = player.muted;

  el.addEventListener('play', () => {
    player.playing = true;
    player.buffering = false;
    updateMediaSessionPlayback();
  });
  el.addEventListener('pause', () => {
    player.playing = false;
    updateMediaSessionPlayback();
  });
  el.addEventListener('waiting', () => {
    player.buffering = true;
  });
  el.addEventListener('canplay', () => {
    player.buffering = false;
  });
  el.addEventListener('loadedmetadata', () => {
    if (Number.isFinite(el.duration) && el.duration > 0) {
      player.duration = el.duration;
      updateMediaSessionPosition();
    }
  });
  el.addEventListener('timeupdate', () => {
    player.currentTime = el.currentTime || 0;
    if (Number.isFinite(el.duration) && el.duration > 0) {
      player.duration = el.duration;
    }
    maybeRecordPlay();
  });
  el.addEventListener('ended', () => {
    void handleTrackEnded();
  });
  el.addEventListener('error', () => {
    const seq = loadSeq;
    const cur = player.current;
    if (pendingRefresh && pendingRefreshSeq === seq) {
      return;
    }
    if (
      cur &&
      !player.fromOfflineCache &&
      el.src &&
      !(streamRetryTrackId === cur.id && streamRetryUsed)
    ) {
      const trackId = cur.id;
      streamRetryTrackId = trackId;
      streamRetryUsed = true;
      const savedTime = el.currentTime || player.currentTime || 0;
      void refreshStreamAndResume(savedTime).then((result) => {
        if (result === 'failed' && seq === loadSeq && player.current?.id === trackId) {
          player.error = audioLoadError();
        }
      });
      return;
    }
    player.playing = false;
    player.buffering = false;
    player.error = audioLoadError();
  });

  bindMediaSessionHandlers();
  audioEl = el;
  return el;
}

function maybeRecordPlay() {
  const cur = player.current;
  if (!cur || scrobbledTrackId === cur.id) return;
  const threshold = Math.min(30, Math.max(5, (player.duration || cur.duration || 60) * 0.5));
  if (player.currentTime >= threshold) {
    scrobbledTrackId = cur.id;
    void api.recordHistory(cur.id, Math.round(player.currentTime * 1000), 'web').catch(() => {});
  }
}

function bindMediaSessionHandlers() {
  if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
  const ms = navigator.mediaSession;
  try {
    ms.setActionHandler('play', () => { void resumePlay(); });
    ms.setActionHandler('pause', () => pausePlay());
    ms.setActionHandler('previoustrack', () => { void prevTrack(); });
    ms.setActionHandler('nexttrack', () => { void nextTrack(); });
    ms.setActionHandler('seekto', (details) => {
      if (typeof details.seekTime === 'number') {
        seekTo(details.seekTime);
      }
    });
  } catch {
    // Beberapa browser tidak mendukung semua action handler.
  }
}

function updateMediaSessionMetadata(track: ApiPlayerTrack | null) {
  if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
  if (!track || typeof MediaMetadata === 'undefined') return;
  const artwork: MediaImage[] = [];
  if (track.cover_url) {
    artwork.push({ src: apiAssetUrl(track.cover_url), sizes: '512x512', type: 'image/jpeg' });
  }
  try {
    navigator.mediaSession.metadata = new MediaMetadata({
      title: track.title,
      artist: track.artist,
      album: track.album || 'BANKSAL Lossless',
      artwork,
    });
  } catch {
    // Abaikan bila MediaMetadata terbatas.
  }
}

function updateMediaSessionPlayback() {
  if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
  try {
    navigator.mediaSession.playbackState = player.playing ? 'playing' : 'paused';
  } catch {
    // Abaikan.
  }
}

function updateMediaSessionPosition() {
  if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
  try {
    if (typeof navigator.mediaSession.setPositionState === 'function' && player.duration > 0) {
      navigator.mediaSession.setPositionState({
        duration: player.duration,
        playbackRate: 1,
        position: Math.min(player.currentTime, player.duration),
      });
    }
  } catch {
    // Abaikan bila posisi invalid.
  }
}

async function fetchLyricsForTrack(trackId: string, seq: number) {
  player.lyricsLoading = true;
  player.lyricsSynced = false;
  player.lyricsText = '';
  player.lyricsLines = [];
  try {
    const res = await api.getTrackLyrics(trackId);
    if (seq !== loadSeq) return;
    player.lyricsSynced = Boolean(res.synced);
    player.lyricsText = res.text || '';
    player.lyricsLines = res.lines || [];
  } catch {
    if (seq !== loadSeq) return;
    player.lyricsText = '';
    player.lyricsLines = [];
  } finally {
    if (seq === loadSeq) {
      player.lyricsLoading = false;
    }
  }
}

async function loadAndPlay(track: ApiPlayerTrack) {
  const seq = ++loadSeq;
  scrobbledTrackId = '';
  wantPlay = true;
  streamExpiresAtMs = 0;
  pendingRefresh = null;
  pendingRefreshSeq = -1;
  streamRetryTrackId = track.id;
  streamRetryUsed = false;
  player.current = track;
  player.currentTime = 0;
  player.duration = track.duration || (track.duration_ms ? track.duration_ms / 1000 : 0);
  player.buffering = true;
  player.error = '';
  player.fromOfflineCache = false;
  updateMediaSessionMetadata(track);

  void fetchLyricsForTrack(track.id, seq);

  const el = ensureAudio();
  if (!el) {
    player.buffering = false;
    return;
  }

  try {
    el.pause();
    revokeBlob();

    let srcUrl = '';
    if (isTrackOffline(track.id)) {
      const blobUrl = await getOfflineAudioBlobUrl(track.id);
      if (seq !== loadSeq) {
        if (blobUrl) URL.revokeObjectURL(blobUrl);
        return;
      }
      if (blobUrl) {
        currentBlobUrl = blobUrl;
        srcUrl = blobUrl;
        player.fromOfflineCache = true;
      }
    }

    if (!srcUrl) {
      const stream = await api.getTrackStream(track.id);
      if (seq !== loadSeq) return;
      setStreamExpiry(stream);
      srcUrl = stream.direct ? stream.url : apiAssetUrl(stream.url);
    }

    el.src = srcUrl;
    el.currentTime = 0;
    if (!wantPlay || seq !== loadSeq) {
      player.buffering = false;
      return;
    }
    await el.play();
  } catch (err) {
    if (seq !== loadSeq) return;
    player.playing = false;
    player.buffering = false;
    player.error =
      err instanceof Error ? err.message : tr('Failed to play this track.', 'Gagal memutar track ini.');
  }
}

async function handleTrackEnded() {
  if (player.repeat === 'one' && player.current) {
    seekTo(0);
    await resumePlay();
    return;
  }
  await nextTrack(true);
}

export async function playTrack(track: ApiPlayerTrack, queueList?: ApiPlayerTrack[]) {
  if (queueList && queueList.length > 0) {
    player.queue = [...queueList];
    const idx = player.queue.findIndex((t) => t.id === track.id);
    if (idx >= 0) {
      player.queueIndex = idx;
    } else {
      player.queue.unshift(track);
      player.queueIndex = 0;
    }
  } else {
    const existingIdx = player.queue.findIndex((t) => t.id === track.id);
    if (existingIdx >= 0) {
      player.queueIndex = existingIdx;
    } else {
      player.queue = [track];
      player.queueIndex = 0;
    }
  }
  await loadAndPlay(track);
}

export function enqueueNext(track: ApiPlayerTrack) {
  if (player.queue.length === 0) {
    player.queue = [track];
    player.queueIndex = -1;
  } else {
    const insertAt = Math.min(player.queue.length, Math.max(0, player.queueIndex + 1));
    player.queue.splice(insertAt, 0, track);
  }
  showToast(`"${track.title}" akan diputar berikutnya.`, 'info');
}

export function enqueueEnd(track: ApiPlayerTrack) {
  player.queue.push(track);
  showToast(`"${track.title}" ditambahkan ke antrean.`, 'info');
}

export function removeFromQueue(index: number) {
  if (index < 0 || index >= player.queue.length) return;
  player.queue.splice(index, 1);
  if (index < player.queueIndex) {
    player.queueIndex -= 1;
  } else if (index === player.queueIndex) {
    if (player.queue.length === 0) {
      resetPlayer();
    } else {
      player.queueIndex = Math.min(index, player.queue.length - 1);
      void loadAndPlay(player.queue[player.queueIndex]);
    }
  }
}

export function updatePlayerTrackMetadata(track: ApiPlayerTrack) {
  let updatedCurrent: ApiPlayerTrack | null = null;
  if (player.current?.id === track.id) {
    updatedCurrent = { ...player.current, ...track };
    player.current = updatedCurrent;
  }
  for (let i = 0; i < player.queue.length; i += 1) {
    if (player.queue[i].id === track.id) {
      player.queue[i] = { ...player.queue[i], ...track };
    }
  }
  if (updatedCurrent) {
    updateMediaSessionMetadata(updatedCurrent);
  }
}

export function clearQueue() {
  if (player.current) {
    player.queue = [player.current];
    player.queueIndex = 0;
  } else {
    player.queue = [];
    player.queueIndex = -1;
  }
}

export async function resumePlay() {
  const el = ensureAudio();
  if (!el) return;
  const cur = player.current;
  if (!el.src && cur) {
    await loadAndPlay(cur);
    return;
  }
  const seq = loadSeq;
  const trackId = cur?.id ?? '';
  wantPlay = true;

  if (pendingRefresh && pendingRefreshSeq === seq) {
    const result = await pendingRefresh;
    if (result === 'refreshed' && seq === loadSeq && player.current?.id === trackId) {
      streamRetryTrackId = trackId;
      streamRetryUsed = false;
    } else if (result === 'failed' && seq === loadSeq && player.current?.id === trackId) {
      player.error = audioLoadError();
    }
    return;
  }

  if (
    cur &&
    !player.fromOfflineCache &&
    streamExpiresAtMs > 0 &&
    Date.now() >= streamExpiresAtMs - STREAM_REFRESH_MARGIN_MS
  ) {
    const savedTime = el.currentTime || player.currentTime || 0;
    const result = await refreshStreamAndResume(savedTime);
    if (result === 'stale' || seq !== loadSeq || player.current?.id !== trackId) {
      return;
    }
    if (result === 'refreshed') {
      streamRetryTrackId = trackId;
      streamRetryUsed = false;
      return;
    }
    player.error = audioLoadError();
    return;
  }
  try {
    if (seq !== loadSeq || !wantPlay) return;
    await el.play();
  } catch {
    if (seq === loadSeq) {
      player.playing = false;
    }
  }
}

export function pausePlay() {
  wantPlay = false;
  audioEl?.pause();
  player.playing = false;
}

export async function togglePlay() {
  if (player.playing) {
    pausePlay();
  } else if (player.current) {
    await resumePlay();
  } else if (player.queue.length > 0) {
    player.queueIndex = 0;
    await loadAndPlay(player.queue[0]);
  }
}

export async function nextTrack(fromAutoEnd = false) {
  if (player.queue.length === 0) return;

  if (player.shuffle && player.queue.length > 1) {
    let nextIdx = player.queueIndex;
    for (let i = 0; i < 6 && nextIdx === player.queueIndex; i++) {
      nextIdx = Math.floor(Math.random() * player.queue.length);
    }
    player.queueIndex = nextIdx;
    await loadAndPlay(player.queue[nextIdx]);
    return;
  }

  const nextIdx = player.queueIndex + 1;
  if (nextIdx < player.queue.length) {
    player.queueIndex = nextIdx;
    await loadAndPlay(player.queue[nextIdx]);
  } else if (player.repeat === 'all' || !fromAutoEnd) {
    player.queueIndex = 0;
    await loadAndPlay(player.queue[0]);
  } else {
    player.playing = false;
  }
}

export async function prevTrack() {
  if (player.currentTime > 3) {
    seekTo(0);
    return;
  }
  if (player.queue.length === 0) return;
  const prevIdx = player.queueIndex - 1;
  if (prevIdx >= 0) {
    player.queueIndex = prevIdx;
    await loadAndPlay(player.queue[prevIdx]);
  } else if (player.repeat === 'all') {
    player.queueIndex = player.queue.length - 1;
    await loadAndPlay(player.queue[player.queueIndex]);
  } else {
    seekTo(0);
  }
}

export function seekTo(seconds: number) {
  const clamped = Math.max(0, Math.min(seconds, player.duration || seconds));
  player.currentTime = clamped;
  if (audioEl) {
    audioEl.currentTime = clamped;
  }
  updateMediaSessionPosition();
}

export function setVolume(val: number) {
  const clamped = Math.max(0, Math.min(1, val));
  player.volume = clamped;
  player.muted = clamped === 0;
  if (audioEl) {
    audioEl.volume = clamped;
    audioEl.muted = player.muted;
  }
  try {
    window.localStorage.setItem(VOLUME_STORAGE_KEY, String(clamped));
  } catch {
    // Abaikan.
  }
}

export function toggleMute() {
  player.muted = !player.muted;
  if (audioEl) {
    audioEl.muted = player.muted;
  }
}

export function toggleShuffle() {
  player.shuffle = !player.shuffle;
}

export function cycleRepeat() {
  player.repeat = player.repeat === 'off' ? 'all' : player.repeat === 'all' ? 'one' : 'off';
}

export async function toggleTrackFavorite(track: ApiPlayerTrack): Promise<boolean> {
  const nextVal = !track.favorite;
  track.favorite = nextVal;
  if (player.current?.id === track.id) {
    player.current.favorite = nextVal;
  }
  for (const q of player.queue) {
    if (q.id === track.id) q.favorite = nextVal;
  }
  try {
    if (nextVal) {
      await api.addFavorite(track.id);
    } else {
      await api.removeFavorite(track.id);
    }
    return nextVal;
  } catch {
    // Rollback bila gagal.
    track.favorite = !nextVal;
    if (player.current?.id === track.id) player.current.favorite = !nextVal;
    for (const q of player.queue) {
      if (q.id === track.id) q.favorite = !nextVal;
    }
    showToast(tr('Failed to update favorite.', 'Gagal memperbarui favorit.'), 'error');
    return !nextVal;
  }
}

export function activeLyricLineIndex(): number {
  if (!player.lyricsSynced || player.lyricsLines.length === 0) return -1;
  const nowMS = player.currentTime * 1000;
  let idx = -1;
  for (let i = 0; i < player.lyricsLines.length; i++) {
    if (player.lyricsLines[i].time_ms <= nowMS + 120) {
      idx = i;
    } else {
      break;
    }
  }
  return idx;
}

export function openNowPlaying() {
  if (!player.current) return;
  player.lyricsOpen = false;
  player.queueOpen = false;
  player.nowOpen = true;
}

export function closeNowPlaying() {
  player.nowOpen = false;
}

export function resetPlayer() {
  loadSeq++;
  wantPlay = false;
  streamExpiresAtMs = 0;
  pendingRefresh = null;
  pendingRefreshSeq = -1;
  streamRetryTrackId = '';
  streamRetryUsed = false;
  if (audioEl) {
    audioEl.pause();
    audioEl.removeAttribute('src');
  }
  revokeBlob();
  player.current = null;
  player.queue = [];
  player.queueIndex = -1;
  player.playing = false;
  player.buffering = false;
  player.currentTime = 0;
  player.duration = 0;
  player.fromOfflineCache = false;
  player.nowOpen = false;
  player.lyricsOpen = false;
  player.queueOpen = false;
  player.lyricsLines = [];
  player.lyricsText = '';
  player.error = '';
}
