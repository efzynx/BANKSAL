import { api, ApiError, type ApiUploadCompleteResponse } from './api';
import { showToast } from './toast.svelte';
import { tr } from './i18n.svelte';

// Store global untuk antrean unggah audio (drag & drop / file picker) agar
// proses unggah ber-chunk + indeks otomatis tetap berjalan walau berpindah tab.

export interface StorageUploadItem {
  id: string;
  file: File;
  name: string;
  size: number;
  status: 'queued' | 'uploading' | 'indexing' | 'ok' | 'failed' | 'canceled';
  percent: number;
  bytesDone: number;
  key?: string;
  outcome?: string;
  title?: string;
  artist?: string;
  album?: string;
  coverHash?: string;
  error?: string;
}

const AUDIO_EXT = ['.flac', '.m4a', '.alac'];
const DEFAULT_CHUNK_SIZE = 16 * 1024 * 1024;

export const storageUpload = $state<{
  items: StorageUploadItem[];
  running: boolean;
  canceling: boolean;
  prefix: string;
  autoOrganize: boolean;
}>({
  items: [],
  running: false,
  canceling: false,
  prefix: '',
  autoOrganize: true,
});

let nextItemSeq = 1;
let activeAbort: AbortController | null = null;
let activeUploadId: string | null = null;
let cancelRequested = false;
const finishListeners = new Set<() => void>();

export function isSupportedAudioFile(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return AUDIO_EXT.some((ext) => lower.endsWith(ext));
}

export function onStorageUploadFinished(fn: () => void): () => void {
  finishListeners.add(fn);
  return () => finishListeners.delete(fn);
}

function notifyFinished() {
  for (const fn of finishListeners) {
    try {
      fn();
    } catch {
      // Abaikan error listener.
    }
  }
}

export function storageUploadProgress(): {
  total: number;
  done: number;
  ok: number;
  failed: number;
  canceled: number;
  percent: number;
} {
  const items = storageUpload.items;
  const total = items.length;
  let done = 0;
  let ok = 0;
  let failed = 0;
  let canceled = 0;
  let progressSum = 0;

  for (const it of items) {
    switch (it.status) {
      case 'ok':
        done++;
        ok++;
        progressSum += 1;
        break;
      case 'failed':
        done++;
        failed++;
        progressSum += 1;
        break;
      case 'canceled':
        canceled++;
        break;
      case 'indexing':
        progressSum += 0.95;
        break;
      case 'uploading':
        progressSum += Math.min(0.92, (it.percent / 100) * 0.92);
        break;
    }
  }

  const percent = total > 0 ? Math.min(100, Math.round((progressSum / total) * 100)) : 0;
  return { total, done, ok, failed, canceled, percent };
}

export function enqueueStorageUploads(
  files: File[],
  opts: { prefix: string; autoOrganize: boolean },
) {
  const accepted: File[] = [];
  let skipped = 0;
  for (const f of files) {
    if (isSupportedAudioFile(f.name) && f.size > 0) {
      accepted.push(f);
    } else {
      skipped++;
    }
  }
  if (skipped > 0) {
    showToast(
      tr(
        `${skipped} files skipped (only .flac, .m4a, or .alac are supported).`,
        `${skipped} berkas dilewati (hanya .flac, .m4a, atau .alac yang didukung).`,
      ),
      'warning',
    );
  }
  if (accepted.length === 0) return;

  // Bila antrean sebelumnya sudah selesai, mulai daftar baru yang bersih.
  if (!storageUpload.running) {
    storageUpload.items = [];
    storageUpload.prefix = opts.prefix;
    storageUpload.autoOrganize = opts.autoOrganize;
  }

  for (const file of accepted) {
    storageUpload.items.push({
      id: `up-${nextItemSeq++}`,
      file,
      name: file.name,
      size: file.size,
      status: 'queued',
      percent: 0,
      bytesDone: 0,
    });
  }

  if (!storageUpload.running) {
    void runUploadQueue();
  }
}

async function uploadOne(item: StorageUploadItem): Promise<ApiUploadCompleteResponse> {
  item.status = 'uploading';
  item.percent = 0;
  item.bytesDone = 0;
  item.error = undefined;

  const init = await api.initStorageUpload({
    filename: item.name,
    size_bytes: item.size,
    prefix: storageUpload.prefix,
    auto_organize: storageUpload.autoOrganize,
  });

  const uploadId = init.upload_id;
  activeUploadId = uploadId;
  const chunkSize = init.chunk_size > 0 ? init.chunk_size : DEFAULT_CHUNK_SIZE;

  try {
    let offset = 0;
    while (offset < item.size) {
      if (cancelRequested) {
        throw new DOMException('Aborted', 'AbortError');
      }
      const end = Math.min(item.size, offset + chunkSize);
      const slice = item.file.slice(offset, end);
      const ctrl = new AbortController();
      activeAbort = ctrl;

      await api.uploadStorageChunk(uploadId, offset, slice, {
        signal: ctrl.signal,
        onProgress: (loaded) => {
          const totalLoaded = Math.min(item.size, offset + loaded);
          item.bytesDone = totalLoaded;
          item.percent = Math.min(99, Math.round((totalLoaded / item.size) * 100));
        },
      });
      activeAbort = null;
      offset = end;
      item.bytesDone = offset;
      item.percent = Math.min(99, Math.round((offset / item.size) * 100));
    }

    if (cancelRequested) {
      throw new DOMException('Aborted', 'AbortError');
    }

    item.status = 'indexing';
    item.percent = 99;
    const completed = await api.completeStorageUpload(uploadId);
    activeUploadId = null;
    return completed;
  } catch (err) {
    activeAbort = null;
    if (activeUploadId === uploadId) {
      activeUploadId = null;
      void api.cancelStorageUpload(uploadId).catch(() => {});
    }
    throw err;
  }
}

async function runUploadQueue() {
  if (storageUpload.running) return;
  storageUpload.running = true;
  storageUpload.canceling = false;
  cancelRequested = false;

  try {
    for (const item of storageUpload.items) {
      if (item.status !== 'queued') continue;
      if (cancelRequested) {
        item.status = 'canceled';
        continue;
      }
      try {
        const res = await uploadOne(item);
        item.status = 'ok';
        item.percent = 100;
        item.bytesDone = item.size;
        item.key = res.key;
        item.outcome = res.outcome;
        item.title = res.track.title;
        item.artist = res.track.artist;
        item.album = res.track.album;
        item.coverHash = res.track.cover_hash;
      } catch (err) {
        if (cancelRequested || (err instanceof DOMException && err.name === 'AbortError')) {
          item.status = 'canceled';
        } else {
          item.status = 'failed';
          item.error =
            err instanceof ApiError
              ? err.detail || err.message
              : tr('Failed to upload file.', 'Gagal mengunggah berkas.');
        }
      }
    }
  } finally {
    activeAbort = null;
    activeUploadId = null;
    storageUpload.running = false;
    storageUpload.canceling = false;
    const summary = storageUploadProgress();
    if (cancelRequested) {
      showToast(
        summary.ok > 0
          ? tr(
              `Upload cancelled (${summary.ok} files already saved & indexed).`,
              `Unggahan dibatalkan (${summary.ok} berkas sudah tersimpan & terindeks).`,
            )
          : tr('Upload cancelled.', 'Unggahan dibatalkan.'),
        'info',
      );
    } else if (summary.failed === 0 && summary.ok > 0) {
      showToast(
        tr(
          `${summary.ok} files uploaded and indexed.`,
          `${summary.ok} berkas berhasil diunggah dan diindeks.`,
        ),
        'success',
      );
    } else if (summary.ok > 0 && summary.failed > 0) {
      showToast(
        tr(
          `${summary.ok} files succeeded, ${summary.failed} failed to upload.`,
          `${summary.ok} berkas berhasil, ${summary.failed} gagal diunggah.`,
        ),
        'warning',
      );
    } else if (summary.failed > 0) {
      showToast(
        tr(`Failed to upload ${summary.failed} files.`, `Gagal mengunggah ${summary.failed} berkas.`),
        'error',
      );
    }
    cancelRequested = false;
    notifyFinished();
  }
}

export function cancelStorageUploadQueue() {
  if (!storageUpload.running || storageUpload.canceling) return;
  storageUpload.canceling = true;
  cancelRequested = true;
  if (activeAbort) {
    activeAbort.abort();
  }
  if (activeUploadId) {
    const id = activeUploadId;
    activeUploadId = null;
    void api.cancelStorageUpload(id).catch(() => {});
  }
}

export function dismissStorageUpload() {
  if (storageUpload.running) return;
  storageUpload.items = [];
}

export function resetStorageUploadStore() {
  cancelRequested = true;
  if (activeAbort) activeAbort.abort();
  activeAbort = null;
  activeUploadId = null;
  storageUpload.items = [];
  storageUpload.running = false;
  storageUpload.canceling = false;
}
