import { api, ApiError, type ApiIndexJob } from './api';
import { showToast } from './toast.svelte';
import { tr } from './i18n.svelte';

// Store global untuk job indeks storage agar proses polling tetap berjalan
// mulus saat pengguna berpindah halaman SPA maupun setelah reload browser.

const STORAGE_KEY = 'banksal_storage_job_id';
const POLL_INTERVAL_MS = 500;

export const storageJob = $state<{
  active: ApiIndexJob | null;
  starting: boolean;
  canceling: boolean;
  error: string;
}>({
  active: null,
  starting: false,
  canceling: false,
  error: '',
});

let pollTimer: ReturnType<typeof setTimeout> | undefined;
let jobGen = 0;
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

function schedulePoll(jobId: string, gen: number, delayMs = POLL_INTERVAL_MS) {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(() => {
    if (gen !== jobGen) return;
    void pollStorageJob(jobId);
  }, delayMs);
}

export async function pollStorageJob(jobId: string, opts?: { silent?: boolean }) {
  clearTimeout(pollTimer);
  const gen = jobGen;
  try {
    const snap = await api.getStorageJob(jobId);
    if (gen !== jobGen) return;
    storageJob.active = snap;
    storageJob.error = '';

    if (snap.status === 'running') {
      saveJobId(snap.id);
      schedulePoll(snap.id, gen, POLL_INTERVAL_MS);
      return;
    }

    saveJobId(null);
    if (!opts?.silent) {
      const isOrg = snap.kind === 'organize';
      if (snap.status === 'done') {
        showToast(
          isOrg
            ? tr(
                `${snap.ok} files organized into Artist / Album folders.`,
                `${snap.ok} berkas selesai dirapikan ke folder Artis / Album.`,
              )
            : tr(`${snap.ok} objects indexed.`, `${snap.ok} objek selesai diindeks.`),
          'success',
        );
      } else if (snap.status === 'partial') {
        showToast(
          isOrg
            ? tr(`${snap.ok} files organized, ${snap.failed} failed.`, `${snap.ok} berkas dirapikan, ${snap.failed} gagal.`)
            : tr(`${snap.ok} objects indexed, ${snap.failed} failed.`, `${snap.ok} objek diindeks, ${snap.failed} gagal.`),
          'warning',
        );
      } else if (snap.status === 'canceled') {
        showToast(
          isOrg
            ? tr(
                `Auto-sync cancelled (${snap.ok} files already moved).`,
                `Auto-sync dibatalkan (${snap.ok} berkas sudah dipindahkan).`,
              )
            : tr(
                `Indexing cancelled (${snap.ok} objects already saved).`,
                `Indeks dibatalkan (${snap.ok} objek sudah tersimpan).`,
              ),
          'info',
        );
      } else {
        showToast(
          isOrg
            ? tr(`Auto-sync failed (${snap.failed} files).`, `Auto-sync gagal (${snap.failed} berkas).`)
            : tr(`Indexing failed (${snap.failed} objects).`, `Indeks gagal (${snap.failed} objek).`),
          'error',
        );
      }
    }
    notifyFinished();
  } catch (err) {
    if (gen !== jobGen) return;
    if (err instanceof ApiError && err.status === 404) {
      saveJobId(null);
      if (storageJob.active?.id === jobId) {
        storageJob.active = null;
      }
      return;
    }
    storageJob.error =
      err instanceof ApiError
        ? err.detail || err.message
        : tr('Failed to read job progress.', 'Gagal membaca progres job.');
  }
}

export async function startStorageJob(input: {
  keys?: string[];
  mode?: 'belum';
  prefix?: string;
}) {
  if (storageJob.starting || storageJob.active?.status === 'running') return;
  const gen = jobGen;
  storageJob.starting = true;
  storageJob.error = '';
  try {
    const res = await api.startStorageIndex(input);
    if (gen !== jobGen) return;
    storageJob.active = res.job;
    if (res.job.status === 'running') {
      saveJobId(res.job_id);
      schedulePoll(res.job_id, gen, POLL_INTERVAL_MS);
    } else {
      saveJobId(null);
      notifyFinished();
    }
  } catch (err) {
    if (gen !== jobGen) return;
    if (err instanceof ApiError && err.status === 409 && err.jobId) {
      showToast(
        tr(
          'Resuming monitoring of the running indexing job.',
          'Melanjutkan pemantauan job indeks yang masih berjalan.',
        ),
        'info',
      );
      saveJobId(err.jobId);
      void pollStorageJob(err.jobId);
    } else {
      storageJob.error =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to start indexing.', 'Gagal memulai indeks.');
    }
  } finally {
    if (gen === jobGen) {
      storageJob.starting = false;
    }
  }
}

export async function startStorageOrganizeJob(prefix?: string): Promise<boolean> {
  if (storageJob.starting || storageJob.active?.status === 'running') return false;
  const gen = jobGen;
  storageJob.starting = true;
  storageJob.error = '';
  try {
    const res = await api.startStorageOrganize(prefix);
    if (gen !== jobGen) return false;
    if (res.already_organized || !res.job) {
      showToast(
        res.message ||
          tr(
            'All indexed tracks are already organized into Artist / Album folders.',
            'Semua lagu terindeks sudah rapi di folder Artis / Album.',
          ),
        'info',
      );
      return false;
    }
    storageJob.active = res.job;
    if (res.job.status === 'running') {
      saveJobId(res.job_id);
      schedulePoll(res.job_id, gen, POLL_INTERVAL_MS);
    } else {
      saveJobId(null);
      notifyFinished();
    }
    return true;
  } catch (err) {
    if (gen !== jobGen) return false;
    if (err instanceof ApiError && err.status === 409 && err.jobId) {
      showToast(
        tr(
          'Resuming monitoring of the running storage job.',
          'Melanjutkan pemantauan job penyimpanan yang masih berjalan.',
        ),
        'info',
      );
      saveJobId(err.jobId);
      void pollStorageJob(err.jobId);
    } else {
      storageJob.error =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to start folder auto-sync.', 'Gagal memulai auto-sync folder.');
    }
    return false;
  } finally {
    if (gen === jobGen) {
      storageJob.starting = false;
    }
  }
}

export async function cancelStorageJob() {
  const current = storageJob.active;
  if (!current || current.status !== 'running' || storageJob.canceling) return;
  const gen = jobGen;
  storageJob.canceling = true;
  storageJob.error = '';
  clearTimeout(pollTimer);
  try {
    const snap = await api.cancelStorageJob(current.id);
    if (gen !== jobGen) return;
    storageJob.active = snap;
    saveJobId(null);
    const isOrg = snap.kind === 'organize';
    showToast(
      snap.ok > 0
        ? isOrg
          ? tr(
              `Auto-sync cancelled (${snap.ok} already moved files remain organized).`,
              `Auto-sync dibatalkan (${snap.ok} berkas yang sudah pindah tetap rapi).`,
            )
          : tr(
              `Indexing cancelled (${snap.ok} completed files remain saved).`,
              `Indeks dibatalkan (${snap.ok} berkas yang selesai tetap tersimpan).`,
            )
        : isOrg
          ? tr('Auto-sync cancelled.', 'Auto-sync dibatalkan.')
          : tr('Indexing cancelled.', 'Indeks dibatalkan.'),
      'info',
    );
    notifyFinished();
  } catch (err) {
    if (gen !== jobGen) return;
    storageJob.error =
      err instanceof ApiError
        ? err.detail || err.message
        : tr('Failed to cancel indexing job.', 'Gagal membatalkan job indeks.');
    if (storageJob.active?.status === 'running') {
      schedulePoll(storageJob.active.id, gen, POLL_INTERVAL_MS);
    }
  } finally {
    if (gen === jobGen) {
      storageJob.canceling = false;
    }
  }
}

export async function resumeStorageJob() {
  if (storageJob.active?.status === 'running') return;
  const gen = jobGen;
  const savedId = readJobId();
  if (savedId) {
    await pollStorageJob(savedId, { silent: true });
    if (gen !== jobGen || storageJob.active) return;
  }
  try {
    const res = await api.getCurrentStorageJob();
    if (gen !== jobGen) return;
    if (res.job && res.job.status === 'running') {
      storageJob.active = res.job;
      saveJobId(res.job.id);
      schedulePoll(res.job.id, gen, POLL_INTERVAL_MS);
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
  jobGen += 1;
  clearTimeout(pollTimer);
  pollTimer = undefined;
  storageJob.active = null;
  storageJob.starting = false;
  storageJob.canceling = false;
  storageJob.error = '';
  saveJobId(null);
}
