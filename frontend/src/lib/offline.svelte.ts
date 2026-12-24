// Pengelola Cache Offline PWA BANKSAL v2.
// Menyimpan byte audio lossless (FLAC/ALAC/MP3) di Cache API (`banksal-offline-audio-v1`)
// beserta metadata track di localStorage agar album & playlist dapat diputar tanpa internet.

import {
  api,
  apiAssetUrl,
  type ApiPlayerTrack,
  type ApiStreamResponse,
} from './api';

const LEGACY_AUDIO_CACHE_NAME = 'banksal-offline-audio-v1';
const LEGACY_META_STORAGE_KEY = 'banksal_offline_tracks_v1';

let activeOfflineUserId: number | null = null;

function audioCacheName(): string {
  return activeOfflineUserId ? `banksal-offline-audio-v2-${activeOfflineUserId}` : LEGACY_AUDIO_CACHE_NAME;
}

function metaStorageKey(): string {
  return activeOfflineUserId ? `banksal_offline_tracks_v2:${activeOfflineUserId}` : LEGACY_META_STORAGE_KEY;
}

// Mencatat origin bucket R2 (utama / BYO) yang memblokir fetch lintas origin
// pada sesi ini agar unduhan album/playlist berikutnya langsung memakai proxy
// API tanpa memicu GET ganda ke R2.
const corsBlockedOrigins = new Set<string>();

export function resetOfflineCorsCache() {
  corsBlockedOrigins.clear();
}

async function fetchAudioStreamResponse(
  track: ApiPlayerTrack,
  stream: ApiStreamResponse,
): Promise<Response> {
  if (!stream.direct) {
    return fetch(apiAssetUrl(stream.url), { credentials: 'include' });
  }

  const proxyUrl = apiAssetUrl(
    `/api/v1/library/tracks/${encodeURIComponent(track.id)}/media?proxy=1`,
  );
  let directOrigin = '';
  try {
    directOrigin = new URL(stream.url).origin;
  } catch {
    directOrigin = '';
  }

  if (directOrigin && corsBlockedOrigins.has(directOrigin)) {
    return fetch(proxyUrl, { credentials: 'include' });
  }

  try {
    return await fetch(stream.url, { mode: 'cors', credentials: 'omit' });
  } catch (directErr) {
    if (!(directErr instanceof TypeError)) throw directErr;
    const proxyResp = await fetch(proxyUrl, { credentials: 'include' });
    // Proxy API berhasil dijangkau: artinya bucket R2 yang memblokir CORS.
    if (directOrigin) {
      corsBlockedOrigins.add(directOrigin);
    }
    return proxyResp;
  }
}

export interface OfflineTrackRecord {
  track: ApiPlayerTrack;
  savedAt: number;
  sizeBytes: number;
  mimeType: string;
}

export interface OfflineState {
  supported: boolean;
  items: Record<string, OfflineTrackRecord>;
  downloading: Record<string, number>; // trackId -> 0..100
  storageUsedBytes: number;
  storageQuotaBytes: number;
}

function isCacheSupported(): boolean {
  return typeof window !== 'undefined' && 'caches' in window;
}

function cacheKeyUrl(trackId: string): string {
  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://banksal.local';
  return `${origin}/__banksal_offline/audio/${encodeURIComponent(trackId)}`;
}

function readMeta(key = metaStorageKey()): Record<string, OfflineTrackRecord> {
  if (typeof window === 'undefined') return {};
  try {
    const raw = window.localStorage.getItem(key);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, OfflineTrackRecord>;
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

function persistMeta(items: Record<string, OfflineTrackRecord>, key = metaStorageKey()) {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(key, JSON.stringify(items));
  } catch {
    // Abaikan bila quota localStorage penuh.
  }
}

export const offlineState: OfflineState = $state({
  supported: isCacheSupported(),
  items: readMeta(),
  downloading: {},
  storageUsedBytes: 0,
  storageQuotaBytes: 0,
});

/**
 * Mengisolasi metadata dan cache audio offline PWA per akun agar lagu Vault
 * pribadi akun sebelumnya tidak pernah terbaca setelah switch/logout akun.
 */
export function setOfflineAccount(userId: number | null) {
  const next = userId && userId > 0 ? userId : null;
  if (next === activeOfflineUserId) return;
  activeOfflineUserId = next;
  offlineState.items = readMeta(metaStorageKey());
  offlineState.downloading = {};
  resetOfflineCorsCache();
  void refreshOfflineEstimate();
}

export async function refreshOfflineEstimate() {
  if (typeof navigator === 'undefined' || !navigator.storage?.estimate) return;
  try {
    const est = await navigator.storage.estimate();
    offlineState.storageUsedBytes = est.usage ?? 0;
    offlineState.storageQuotaBytes = est.quota ?? 0;
  } catch {
    // Abaikan bila browser membatasi estimate.
  }
}

export function isTrackOffline(trackId: string): boolean {
  return Boolean(offlineState.items[trackId]);
}

export function offlineTrackList(): OfflineTrackRecord[] {
  return Object.values(offlineState.items).sort((a, b) => b.savedAt - a.savedAt);
}

export function totalOfflineBytes(): number {
  let sum = 0;
  for (const item of Object.values(offlineState.items)) {
    sum += item.sizeBytes || item.track.size_bytes || 0;
  }
  return sum;
}

export async function saveTrackOffline(track: ApiPlayerTrack): Promise<void> {
  if (track.download_allowed === false) {
    throw new Error('Lagu ini hanya bisa di-stream (unduhan tidak diizinkan).');
  }
  if (!isCacheSupported()) {
    throw new Error('Browser ini belum mendukung Cache API untuk simpan offline.');
  }
  if (offlineState.downloading[track.id] !== undefined) return;

  offlineState.downloading[track.id] = 5;
  try {
    const stream = await api.getTrackStream(track.id);
    const resp = await fetchAudioStreamResponse(track, stream);
    if (!resp.ok) {
      throw new Error(`Gagal mengunduh audio (HTTP ${resp.status})`);
    }

    let blob: Blob;
    const contentLen = Number(resp.headers.get('Content-Length')) || track.size_bytes || 0;
    if (resp.body && typeof resp.body.getReader === 'function' && contentLen > 0) {
      const reader = resp.body.getReader();
      const chunks: BlobPart[] = [];
      let received = 0;
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value) {
          chunks.push(value);
          received += value.byteLength;
          offlineState.downloading[track.id] = Math.min(98, Math.round((received * 100) / contentLen));
        }
      }
      blob = new Blob(chunks, { type: stream.mime_type || 'audio/flac' });
    } else {
      blob = await resp.blob();
    }

    const cache = await window.caches.open(audioCacheName());
    await cache.put(
      cacheKeyUrl(track.id),
      new Response(blob, {
        status: 200,
        headers: {
          'Content-Type': stream.mime_type || blob.type || 'audio/flac',
          'Content-Length': String(blob.size),
        },
      }),
    );

    offlineState.items[track.id] = {
      track: { ...track },
      savedAt: Date.now(),
      sizeBytes: blob.size || track.size_bytes,
      mimeType: stream.mime_type || blob.type || 'audio/flac',
    };
    persistMeta(offlineState.items);
    await refreshOfflineEstimate();
  } finally {
    delete offlineState.downloading[track.id];
  }
}

export async function saveTracksOffline(tracks: ApiPlayerTrack[]): Promise<{ saved: number; failed: number }> {
  let saved = 0;
  let failed = 0;
  for (const t of tracks) {
    if (isTrackOffline(t.id)) {
      saved++;
      continue;
    }
    try {
      await saveTrackOffline(t);
      saved++;
    } catch {
      failed++;
    }
  }
  return { saved, failed };
}

export async function removeTrackOffline(trackId: string): Promise<void> {
  if (isCacheSupported()) {
    try {
      const cache = await window.caches.open(audioCacheName());
      await cache.delete(cacheKeyUrl(trackId));
    } catch {
      // Abaikan error cache saat bersih-bersih.
    }
  }
  delete offlineState.items[trackId];
  persistMeta(offlineState.items);
  await refreshOfflineEstimate();
}

export async function clearAllOfflineTracks(): Promise<void> {
  if (isCacheSupported()) {
    try {
      await window.caches.delete(audioCacheName());
    } catch {
      // Abaikan error cache.
    }
  }
  offlineState.items = {};
  persistMeta(offlineState.items);
  await refreshOfflineEstimate();
}

export async function getOfflineAudioBlobUrl(trackId: string): Promise<string | null> {
  if (!isCacheSupported() || !offlineState.items[trackId]) return null;
  try {
    const cache = await window.caches.open(audioCacheName());
    const match = await cache.match(cacheKeyUrl(trackId));
    if (!match) return null;
    const blob = await match.blob();
    return URL.createObjectURL(blob);
  } catch {
    return null;
  }
}
