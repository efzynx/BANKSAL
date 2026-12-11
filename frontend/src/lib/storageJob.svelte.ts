import { api, ApiError, type ApiIndexJob } from './api';
import { showToast } from './toast.svelte';

// Store global untuk job indeks storage agar proses polling tetap berjalan
// mulus saat pengguna berpindah halaman SPA maupun setelah reload browser.

const STORAGE_KEY = 'banksal_storage_job_id';

export const storageJob = $state<{
  active: ApiIndexJob | null;
  starting: boolean;
  error: string;
}>({
  active: null,
  starting: false,
  error: '',
});

let pollTimer: ReturnType<typeof setTimeout> | undefined;
const finishListeners = new Set<() => void>();

function saveJobId(id: string | null) {
  if (typeof sessionStorage === 'undefined') return;
  try {
    if (id) sessionStorage.setItem(STORAGE_KEY, id);
    else sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    // Abaikan bila sessionStorage dibatasi.
  }
}

function readJobId(): string | null {
  if (typeof sessionStorage === 'undefined') return null;
  try {
    return sessionStorage.getItem(STORAGE_KEY);
  } catch {
    return null;
  }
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

export function onStorageJobFinished(fn: () => void): () => void {
  finishListeners.add(fn);
  return () => finishListeners.delete(fn);
}

function schedulePoll(jobId: string, delayMs = 1000) {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(() => {
    void pollStorageJob(jobId);
  }, delayMs);
}

export async function pollStorageJob(jobId: string, opts?: { silent?: boolean }) {
  clearTimeout(pollTimer);
  try {
    const snap = await api.getStorageJob(jobId);
    storageJob.active = snap;
    storageJob.error = '';

    if (snap.status === 'running') {
      saveJobId(snap.id);
      schedulePoll(snap.id, 1000);
      return;
    }

    saveJobId(null);
    if (!opts?.silent) {
      if (snap.status === 'done') {
        showToast(`${snap.ok} objek selesai diindeks.`, 'success');
      } else if (snap.status === 'partial') {
        showToast(`${snap.ok} objek diindeks, ${snap.failed} gagal.`, 'warning');
      } else {
        showToast(`Indeks gagal (${snap.failed} objek).`, 'error');
      }
    }
    notifyFinished();
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      saveJobId(null);
      if (storageJob.active?.id === jobId) {
        storageJob.active = null;
      }
      return;
    }
    storageJob.error =
      err instanceof ApiError ? err.detail || err.message : 'Gagal membaca progres job.';
  }
}

export async function startStorageJob(input: {
  keys?: string[];
  mode?: 'belum';
  prefix?: string;
}) {
  if (storageJob.starting || storageJob.active?.status === 'running') return;
  storageJob.starting = true;
  storageJob.error = '';
  try {
    const res = await api.startStorageIndex(input);
    storageJob.active = res.job;
    if (res.job.status === 'running') {
      saveJobId(res.job_id);
      schedulePoll(res.job_id, 1000);
    } else {
      saveJobId(null);
      notifyFinished();
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 409 && err.jobId) {
      showToast('Melanjutkan pemantauan job indeks yang masih berjalan.', 'info');
      saveJobId(err.jobId);
      void pollStorageJob(err.jobId);
    } else {
      storageJob.error =
        err instanceof ApiError ? err.detail || err.message : 'Gagal memulai indeks.';
    }
  } finally {
    storageJob.starting = false;
  }
}

export async function resumeStorageJob() {
  if (storageJob.active?.status === 'running') return;
  const savedId = readJobId();
  if (savedId) {
    await pollStorageJob(savedId, { silent: true });
    if (storageJob.active) return;
  }
  try {
    const res = await api.getCurrentStorageJob();
    if (res.job && res.job.status === 'running') {
      storageJob.active = res.job;
      saveJobId(res.job.id);
      schedulePoll(res.job.id, 1000);
    }
  } catch {
    // Abaikan bila belum siap atau bukan owner.
  }
}

export function dismissStorageJob() {
  if (storageJob.active?.status === 'running') return;
  storageJob.active = null;
  storageJob.error = '';
  saveJobId(null);
}

export function resetStorageJobStore() {
  clearTimeout(pollTimer);
  pollTimer = undefined;
  storageJob.active = null;
  storageJob.starting = false;
  storageJob.error = '';
  saveJobId(null);
}
