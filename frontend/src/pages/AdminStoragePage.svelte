<script lang="ts">
  import { onMount } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import R2UsageCard from '../components/R2UsageCard.svelte';
  import { showToast } from '../lib/toast.svelte';
  import {
    api,
    apiAssetUrl,
    ApiError,
    type ApiIndexJob,
    type ApiIndexJobItem,
    type ApiOrganizePreviewResponse,
    type ApiStorageObject,
    type ApiStorageResponse,
  } from '../lib/api';
  import {
    storageJob,
    startStorageJob,
    startStorageOrganizeJob,
    cancelStorageJob,
    resumeStorageJob,
    dismissStorageJob,
    onStorageJobFinished,
  } from '../lib/storageJob.svelte';
  import {
    storageUpload,
    storageUploadProgress,
    enqueueStorageUploads,
    cancelStorageUploadQueue,
    dismissStorageUpload,
    onStorageUploadFinished,
    type StorageUploadItem,
  } from '../lib/storageUpload.svelte';
  import { pct } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';

  let loading = $state(true);
  let errorMsg = $state('');
  let prefix = $state('');
  let statusFilter = $state<'' | 'belum' | 'sudah'>('');
  let afterToken = $state('');
  let data = $state<ApiStorageResponse | null>(null);
  let loadSeq = 0;
  let activeLoadAbort: AbortController | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  let lastQueriedSearch = '';
  let pendingSearchQuery: string | null = null;

  let selected = $state<string[]>([]);
  let searchQuery = $state('');
  let autoOrganize = $state(true);
  let dragOver = $state(false);
  let fileInputEl = $state<HTMLInputElement | null>(null);
  let deleteTargets = $state<ApiStorageObject[] | null>(null);
  let deleting = $state(false);
  let organizePreview = $state<ApiOrganizePreviewResponse | null>(null);
  let loadingOrganize = $state(false);

  let filteredFolders = $derived.by(() => {
    const list = data?.folders ?? [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return list;
    const pfx = data?.prefix ?? '';
    return list.filter((f) => {
      const relPath = pfx && f.path.startsWith(pfx) ? f.path.slice(pfx.length) : f.path;
      return f.name.toLowerCase().includes(q) || relPath.toLowerCase().includes(q);
    });
  });

  let filteredObjects = $derived.by(() => {
    const list = data?.objects ?? [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return list;
    const pfx = data?.prefix ?? '';
    return list.filter((o) => {
      const relKey = pfx && o.key.startsWith(pfx) ? o.key.slice(pfx.length) : o.key;
      if (relKey.toLowerCase().includes(q) || o.name.toLowerCase().includes(q)) return true;
      if (o.meta_source === 'inferred') return false;
      return (
        (o.title ?? '').toLowerCase().includes(q) ||
        (o.artist ?? '').toLowerCase().includes(q) ||
        (o.album ?? '').toLowerCase().includes(q)
      );
    });
  });

  let allObjectKeys = $derived(filteredObjects.map((o) => o.key));
  let allChecked = $derived(
    allObjectKeys.length > 0 && allObjectKeys.every((k) => selected.includes(k)),
  );
  let activeJob = $derived(storageJob.active);
  let jobRunning = $derived(storageJob.active?.status === 'running');
  let startingJob = $derived(storageJob.starting);
  let cancelingJob = $derived(storageJob.canceling);
  let jobPct = $derived(
    activeJob
      ? typeof activeJob.percent === 'number'
        ? activeJob.percent
        : pct(activeJob.done, activeJob.total)
      : 0,
  );

  let uploadItems = $derived(storageUpload.items);
  let uploadRunning = $derived(storageUpload.running);
  let uploadCanceling = $derived(storageUpload.canceling);
  let uploadProg = $derived(storageUploadProgress());

  function formatMB(bytes: number): string {
    return `${(bytes / (1024 * 1024)).toFixed(1).replace('.', ',')} MB`;
  }

  function qualityLabel(o: ApiStorageObject): string {
    if (!o.codec) return '';
    const bits = o.bit_depth && o.bit_depth > 0 ? `${o.bit_depth}-bit` : '';
    const rate = o.sample_rate && o.sample_rate > 0 ? `${(o.sample_rate / 1000).toFixed(o.sample_rate % 1000 === 0 ? 0 : 1)}kHz` : '';
    const spec = [bits, rate].filter(Boolean).join('/');
    return spec ? `${o.codec.toUpperCase()} · ${spec}` : o.codec.toUpperCase();
  }

  function coverSrc(hash?: string): string {
    if (!hash) return '';
    return apiAssetUrl(`/api/v1/covers/${hash}`);
  }

  async function load(
    nextPrefix = prefix,
    nextStatus = statusFilter,
    nextAfter = afterToken,
    opts?: { preserveSelection?: boolean; q?: string },
  ) {
    activeLoadAbort?.abort();
    const controller = new AbortController();
    activeLoadAbort = controller;
    const mySeq = ++loadSeq;
    const qVal = (opts?.q ?? searchQuery).trim();
    pendingSearchQuery = qVal;
    loading = true;
    errorMsg = '';
    try {
      const res = await api.listStorage(
        {
          prefix: nextPrefix || undefined,
          status: nextStatus || undefined,
          after: nextAfter || undefined,
          q: qVal || undefined,
        },
        { signal: controller.signal },
      );
      if (mySeq !== loadSeq || controller.signal.aborted) return;
      if (opts?.q !== undefined && qVal !== searchQuery.trim()) return;
      data = res;
      prefix = res.prefix;
      statusFilter = res.status;
      afterToken = nextAfter;
      lastQueriedSearch = qVal;
      if (opts?.preserveSelection) {
        const visible = new Set(res.objects.map((o) => o.key));
        selected = selected.filter((k) => visible.has(k));
      } else {
        selected = [];
      }
    } catch (err) {
      if (mySeq !== loadSeq || controller.signal.aborted) return;
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to load storage contents.', 'Gagal memuat isi storage.');
    } finally {
      if (mySeq === loadSeq) {
        activeLoadAbort = null;
        pendingSearchQuery = null;
        loading = false;
      }
    }
  }

  function scheduleSearch(val: string) {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
    const trimmed = val.trim();
    if (pendingSearchQuery === trimmed) return;
    if (trimmed === lastQueriedSearch) {
      if (pendingSearchQuery !== null) {
        activeLoadAbort?.abort();
        activeLoadAbort = null;
        pendingSearchQuery = null;
        loadSeq++;
        loading = false;
      }
      return;
    }
    searchTimer = setTimeout(() => {
      searchTimer = null;
      void load(prefix, statusFilter, '', { q: trimmed });
    }, 350);
  }

  // Gunakan onMount (bukan $effect) agar pembaruan polling storageJob.active
  // tiap 500 ms tidak memicu load('', '', '') ulang dan mereset filter/centang.
  onMount(() => {
    void load('', '', '');
    void resumeStorageJob();
    const unsubJob = onStorageJobFinished(() => {
      void load(prefix, statusFilter, afterToken, { preserveSelection: true });
    });
    const unsubUpload = onStorageUploadFinished(() => {
      void load(prefix, statusFilter, afterToken, { preserveSelection: true });
    });
    return () => {
      if (searchTimer) clearTimeout(searchTimer);
      activeLoadAbort?.abort();
      unsubJob();
      unsubUpload();
    };
  });

  function toggleAll(checked: boolean) {
    selected = checked ? [...allObjectKeys] : [];
  }

  function toggleOne(key: string, checked: boolean) {
    if (checked) {
      if (!selected.includes(key)) selected = [...selected, key];
    } else {
      selected = selected.filter((k) => k !== key);
    }
  }

  function openDeleteSingle(obj: ApiStorageObject) {
    deleteTargets = [obj];
  }

  function openDeleteSelected() {
    if (selected.length === 0) return;
    const byKey = new Map((data?.objects ?? []).map((o) => [o.key, o]));
    const targets = selected
      .map((k) => byKey.get(k))
      .filter((o): o is ApiStorageObject => Boolean(o));
    if (targets.length > 0) {
      deleteTargets = targets;
    }
  }

  function deleteDialogDetails(targets: ApiStorageObject[]): Array<{ label: string; value: string }> {
    if (targets.length === 1) {
      const o = targets[0];
      const rows: Array<{ label: string; value: string }> = [
        { label: tr('File', 'Berkas'), value: o.title || o.name },
      ];
      if (o.artist || o.album) {
        rows.push({
          label: tr('Artist & Album', 'Artis & Album'),
          value: [o.artist, o.album].filter(Boolean).join(' · '),
        });
      }
      rows.push({ label: tr('Size', 'Ukuran'), value: o.size });
      return rows;
    }
    const preview = targets
      .slice(0, 3)
      .map((o) => o.title || o.name)
      .join(', ');
    const more = targets.length > 3 ? tr(` (+${targets.length - 3} more)`, ` (+${targets.length - 3} lainnya)`) : '';
    return [
      { label: tr('File count', 'Jumlah berkas'), value: tr(`${targets.length} files`, `${targets.length} berkas`) },
      { label: tr('Files', 'Daftar'), value: `${preview}${more}` },
    ];
  }

  async function confirmDelete() {
    if (!deleteTargets || deleteTargets.length === 0 || deleting) return;
    deleting = true;
    errorMsg = '';
    try {
      const res = await api.deleteStorageObjects({
        keys: deleteTargets.map((o) => o.key),
        delete_file: true,
      });
      const removed = new Set(res.deleted);
      selected = selected.filter((k) => !removed.has(k));
      deleteTargets = null;

      if (res.failed_count === 0) {
        showToast(
          res.deleted_count === 1
            ? tr('File deleted from R2 and catalog.', 'Berkas dihapus dari R2 dan katalog.')
            : tr(`${res.deleted_count} files deleted from R2 and catalog.`, `${res.deleted_count} berkas dihapus dari R2 dan katalog.`),
          'success',
        );
      } else if (res.deleted_count > 0) {
        showToast(tr(`${res.deleted_count} files deleted, ${res.failed_count} failed.`, `${res.deleted_count} berkas dihapus, ${res.failed_count} gagal.`), 'warning');
      } else {
        errorMsg = res.failed[0]?.error || tr('Failed to delete files from R2.', 'Gagal menghapus berkas dari R2.');
      }
      await load(prefix, statusFilter, afterToken, { preserveSelection: true });
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to delete files.', 'Gagal menghapus berkas.');
      deleteTargets = null;
    } finally {
      deleting = false;
    }
  }

  async function openOrganizePreview() {
    if (loadingOrganize || jobRunning || startingJob) return;
    loadingOrganize = true;
    errorMsg = '';
    try {
      organizePreview = await api.previewStorageOrganize(prefix);
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to check folder layout.', 'Gagal memeriksa susunan folder.');
    } finally {
      loadingOrganize = false;
    }
  }

  async function runOrganizeFromDialog() {
    const started = await startStorageOrganizeJob(prefix);
    if (started || !storageJob.error) {
      organizePreview = null;
    }
  }

  function handleFilesSelected(list: FileList | File[] | null) {
    if (!list || list.length === 0) return;
    enqueueStorageUploads(Array.from(list), { prefix, autoOrganize });
  }

  function handleFileInputChange(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    handleFilesSelected(input.files);
    input.value = '';
  }

  function handleDragOver(e: DragEvent) {
    e.preventDefault();
    if (!dragOver) dragOver = true;
  }

  function handleDragLeave(e: DragEvent) {
    const current = e.currentTarget as HTMLElement;
    const related = e.relatedTarget as Node | null;
    if (related && current.contains(related)) return;
    dragOver = false;
  }

  function handleDrop(e: DragEvent) {
    e.preventDefault();
    dragOver = false;
    handleFilesSelected(e.dataTransfer?.files ?? null);
  }

  function itemBadge(item: ApiIndexJobItem): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    switch (item.status) {
      case 'ok':
        return { label: tr('Done', 'Berhasil'), tone: 'success' };
      case 'failed':
        return { label: tr('Failed', 'Gagal'), tone: 'error' };
      case 'canceled':
        return { label: tr('Cancelled', 'Dibatalkan'), tone: 'neutral' };
      case 'running':
        return {
          label: item.percent && item.percent > 0
            ? tr(`Processing · ${item.percent}%`, `Memproses · ${item.percent}%`)
            : tr('Processing', 'Memproses'),
          tone: 'warning',
        };
      default:
        return { label: tr('Queued', 'Antre'), tone: 'neutral' };
    }
  }

  function uploadItemBadge(item: StorageUploadItem): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    switch (item.status) {
      case 'ok':
        return { label: tr('Indexed', 'Terindeks'), tone: 'success' };
      case 'failed':
        return { label: tr('Failed', 'Gagal'), tone: 'error' };
      case 'canceled':
        return { label: tr('Cancelled', 'Dibatalkan'), tone: 'neutral' };
      case 'indexing':
        return { label: tr('Saving & indexing', 'Menyimpan & indeks'), tone: 'warning' };
      case 'uploading':
        return { label: tr(`Uploading · ${item.percent}%`, `Mengunggah · ${item.percent}%`), tone: 'warning' };
      default:
        return { label: tr('Queued', 'Antre'), tone: 'neutral' };
    }
  }

  function jobBadge(status: ApiIndexJob['status']): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    switch (status) {
      case 'done':
        return { label: tr('Done', 'Selesai'), tone: 'success' };
      case 'partial':
        return { label: tr('Partially failed', 'Sebagian gagal'), tone: 'warning' };
      case 'canceled':
        return { label: tr('Cancelled', 'Dibatalkan'), tone: 'neutral' };
      case 'failed':
        return { label: tr('Failed', 'Gagal'), tone: 'error' };
      default:
        return { label: tr('Running', 'Berjalan'), tone: 'warning' };
    }
  }

  function uploadOverallBadge(): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    if (uploadRunning) return { label: tr('Uploading', 'Mengunggah'), tone: 'warning' };
    if (uploadProg.canceled > 0) return { label: tr('Cancelled', 'Dibatalkan'), tone: 'neutral' };
    if (uploadProg.failed > 0 && uploadProg.ok > 0) return { label: tr('Partially failed', 'Sebagian gagal'), tone: 'warning' };
    if (uploadProg.failed > 0) return { label: tr('Failed', 'Gagal'), tone: 'error' };
    return { label: tr('Done', 'Selesai'), tone: 'success' };
  }
</script>

<AppShell nav="admin" active="storage">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('Storage', 'Penyimpanan')}</h1>
      {#if data?.available}
        <p class="t-label-sm muted" style="font-family:var(--font-mono);">{data.bucket}</p>
      {/if}
    </div>
    {#if data?.available}
      <div class="row gap-8" style="align-items:center;flex-wrap:wrap">
        <button
          type="button"
          class="btn btn--secondary btn--sm"
          disabled={jobRunning || startingJob || loadingOrganize}
          onclick={() => void openOrganizePreview()}
        >
          <Icon name="folder_open" size={15} />
          <span>{loadingOrganize ? tr('Checking...', 'Memeriksa...') : tr('Auto-sync folders', 'Auto-sync folder')}</span>
        </button>
      </div>
    {/if}
  </div>

  <Subnav kind="admin" active="storage" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}
  {#if storageJob.error}
    <Alert kind="error" text={storageJob.error} />
  {/if}

  {#if data?.r2_storage}
    <R2UsageCard usage={data.r2_storage} compact />
  {/if}

  {#if data?.available}
    <section class="card card--roomy upload-card" aria-labelledby="upload-drop-title">
      <div
        class="upload-drop"
        class:upload-drop--drag={dragOver}
        role="region"
        aria-label={tr('Audio file drag and drop zone', 'Area tarik dan lepas berkas audio')}
        ondragover={handleDragOver}
        ondragleave={handleDragLeave}
        ondrop={handleDrop}
      >
        <input
          bind:this={fileInputEl}
          type="file"
          class="sr-only"
          multiple
          accept=".flac,.m4a,.alac,audio/flac,audio/mp4"
          aria-label={tr('Select audio files to upload', 'Pilih berkas audio untuk diunggah')}
          onchange={handleFileInputChange}
        />
        <span class="icon-tile">
          <Icon name="upload" size={20} />
        </span>
        <div class="upload-drop__text">
          <h2 class="t-title-md" id="upload-drop-title">
            {dragOver ? tr('Drop files to upload', 'Lepaskan file untuk unggah') : tr('Drag & drop audio files', 'Tarik & lepas file audio')}
          </h2>
          <p class="t-body-md muted">
            {tr('Supports', 'Format')} <strong>.flac</strong>, <strong>.m4a</strong>, <strong>.alac</strong> {tr('(max 512 MB). Tags and covers are indexed automatically.', '(maks 512 MB). Tag & cover otomatis terindeks.')}
          </p>
        </div>
        <button
          type="button"
          class="btn btn--primary btn--sm"
          onclick={() => fileInputEl?.click()}
        >
          <Icon name="upload" size={15} />
          <span>{tr('Choose Files', 'Pilih berkas')}</span>
        </button>
      </div>

      <div class="upload-opts">
        <label class="upload-opt">
          <input
            type="checkbox"
            class="storage-check"
            bind:checked={autoOrganize}
          />
          <span class="t-body-md">{tr('Organize into', 'Susun folder')} <strong>{tr('Artist / Album', 'Artis / Album')}</strong> {tr('folders automatically', 'otomatis')}</span>
        </label>
        <span class="t-label-sm muted">
          {prefix || tr('Bucket root', 'Akar bucket')}{autoOrganize ? tr(' / <Artist> / <Album>', ' / <Artis> / <Album>') : ''}
        </span>
      </div>
    </section>
  {/if}

  {#if uploadItems.length > 0}
    {@const ub = uploadOverallBadge()}
    <section class="card card--roomy job-panel" aria-labelledby="upload-progress-title" aria-live="polite">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="upload-progress-title">{tr('Upload & auto-index queue', 'Antrean unggah & indeks otomatis')}</h2>
          <p class="t-body-md muted">
            {tr(`${uploadProg.done} of ${uploadProg.total} files (${uploadProg.ok} ok, ${uploadProg.failed} failed`, `${uploadProg.done} dari ${uploadProg.total} berkas (${uploadProg.ok} ok, ${uploadProg.failed} gagal`)}{#if uploadProg.canceled > 0}{tr(`, ${uploadProg.canceled} cancelled`, `, ${uploadProg.canceled} batal`)}{/if})
          </p>
        </div>
        <div class="job-panel__stats">
          <Badge label={ub.label} tone={ub.tone} />
          {#if uploadRunning}
            <button
              type="button"
              class="btn btn--destructive btn--sm"
              disabled={uploadCanceling}
              onclick={cancelStorageUploadQueue}
            >
              <Icon name="close" size={14} />
              <span>{uploadCanceling ? tr('Cancelling...', 'Membatalkan...') : tr('Cancel', 'Batalkan')}</span>
            </button>
          {:else}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={dismissStorageUpload}
            >
              {tr('Close', 'Tutup')}
            </button>
          {/if}
        </div>
      </div>

      <div class="job-progress-row">
        <div
          class="track track--thick"
          role="progressbar"
          aria-label={tr('File upload progress', 'Progres unggah berkas')}
          aria-valuenow={uploadProg.percent}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span
            class="track__fill"
            class:track__fill--success={!uploadRunning && uploadProg.failed === 0 && uploadProg.canceled === 0}
            class:track__fill--warning={uploadRunning || (uploadProg.ok > 0 && uploadProg.failed > 0)}
            class:track__fill--accent={!uploadRunning && uploadProg.ok === 0 && uploadProg.failed > 0}
            class:track__fill--tertiary={!uploadRunning && uploadProg.canceled > 0}
            style="width:{uploadProg.percent}%"
          ></span>
        </div>
        <span class="job-progress-pct">{uploadProg.percent}%</span>
      </div>

      <ul class="job-items">
        {#each uploadItems as item (item.id)}
          {@const b = uploadItemBadge(item)}
          <li class="job-item">
            <div class="job-item__lead">
              {#if item.coverHash}
                <img
                  class="storage-cover storage-cover--sm"
                  src={coverSrc(item.coverHash)}
                  alt=""
                  loading="lazy"
                />
              {/if}
              <div class="job-item__info">
                <span class="job-item__key">{item.title || item.name}</span>
                {#if item.error}
                  <span class="job-item__err">{item.error}</span>
                {:else if item.status === 'uploading'}
                  <span class="t-label-sm muted">
                    {tr(`Uploading ${formatMB(item.bytesDone)} / ${formatMB(item.size)} (${item.percent}%)`, `Mengunggah ${formatMB(item.bytesDone)} / ${formatMB(item.size)} (${item.percent}%)`)}
                  </span>
                {:else if item.status === 'indexing'}
                  <span class="t-label-sm muted">{tr('Sending to R2, reading tags & extracting cover...', 'Mengirim ke R2, membaca tag & ekstrak cover...')}</span>
                {:else if item.status === 'ok'}
                  <span class="t-label-sm muted">
                    {[item.artist, item.album].filter(Boolean).join(' · ') || item.key}
                    {#if item.key} · {item.key}{/if}
                  </span>
                {:else}
                  <span class="t-label-sm muted">{formatMB(item.size)}</span>
                {/if}
              </div>
            </div>
            <Badge label={b.label} tone={b.tone} small />
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if activeJob}
    {@const jb = jobBadge(activeJob.status)}
    {@const isOrganizeJob = activeJob.kind === 'organize'}
    <section class="card card--roomy job-panel" aria-labelledby="job-progress-title" aria-live="polite">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="job-progress-title">
            {isOrganizeJob ? tr('Folder auto-sync progress', 'Progres auto-sync folder') : tr('Catalog indexing progress', 'Progres indeks katalog')}
          </h2>
          <p class="t-body-md muted">
            {isOrganizeJob
              ? tr(`${activeJob.done} of ${activeJob.total} files moved (${activeJob.ok} ok, ${activeJob.failed} failed`, `${activeJob.done} dari ${activeJob.total} berkas dipindahkan (${activeJob.ok} ok, ${activeJob.failed} gagal`)
              : tr(`${activeJob.done} of ${activeJob.total} files processed (${activeJob.ok} ok, ${activeJob.failed} failed`, `${activeJob.done} dari ${activeJob.total} berkas diproses (${activeJob.ok} ok, ${activeJob.failed} gagal`)}{#if activeJob.canceled && activeJob.canceled > 0}{tr(`, ${activeJob.canceled} cancelled`, `, ${activeJob.canceled} batal`)}{/if})
          </p>
        </div>
        <div class="job-panel__stats">
          <Badge label={jb.label} tone={jb.tone} />
          {#if jobRunning}
            <button
              type="button"
              class="btn btn--destructive btn--sm"
              disabled={cancelingJob}
              onclick={() => void cancelStorageJob()}
            >
              <Icon name="close" size={14} />
              <span>{cancelingJob ? tr('Cancelling...', 'Membatalkan...') : tr('Cancel', 'Batalkan')}</span>
            </button>
          {:else}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={dismissStorageJob}
            >
              {tr('Close', 'Tutup')}
            </button>
          {/if}
        </div>
      </div>

      <div class="job-progress-row">
        <div
          class="track track--thick"
          role="progressbar"
          aria-label={tr('File indexing progress', 'Progres indeks berkas')}
          aria-valuenow={jobPct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span
            class="track__fill"
            class:track__fill--success={activeJob.status === 'done'}
            class:track__fill--warning={activeJob.status === 'partial' || activeJob.status === 'running'}
            class:track__fill--accent={activeJob.status === 'failed'}
            class:track__fill--tertiary={activeJob.status === 'canceled'}
            style="width:{jobPct}%"
          ></span>
        </div>
        <span class="job-progress-pct">{jobPct}%</span>
      </div>

      <ul class="job-items">
        {#each activeJob.items as item (item.key)}
          {@const b = itemBadge(item)}
          <li class="job-item">
            <div class="job-item__info">
              <span class="job-item__key">{item.key}</span>
              {#if item.target_key}
                <span class="t-label-sm muted">→ {item.target_key}</span>
              {/if}
              {#if item.error}
                <span class="job-item__err">{item.error}</span>
              {:else if item.status === 'running' && item.bytes_total && item.bytes_total > 0}
                <span class="t-label-sm muted">
                  {tr(`Downloading ${formatMB(item.bytes_done ?? 0)} / ${formatMB(item.bytes_total)} (${item.percent ?? 0}%)`, `Mengunduh ${formatMB(item.bytes_done ?? 0)} / ${formatMB(item.bytes_total)} (${item.percent ?? 0}%)`)}
                </span>
              {:else if item.outcome}
                <span class="t-label-sm muted">{tr('Status:', 'Status:')} {item.outcome}</span>
              {/if}
            </div>
            <Badge label={b.label} tone={b.tone} small />
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if loading && !data}
    <div class="loading-shell">{tr('Loading bucket contents...', 'Memuat isi bucket...')}</div>
  {:else if data && !data.available}
    <section class="card card--roomy">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg">{tr('Explorer unavailable', 'Penjelajah tidak aktif')}</h2>
          <p class="t-body-md muted">{data.reason}</p>
        </div>
      </div>
    </section>
  {:else if data}
    <nav class="crumb-nav" aria-label={tr('Folder path', 'Lokasi folder')}>
      <button
        type="button"
        class="t-label-sm accent-ink crumb-nav__link"
        onclick={() => void load('', statusFilter, '')}
      >
        <Icon name="cloud" size={14} />
        <span>{data.bucket}</span>
      </button>
      {#each data.segments as seg}
        <span class="t-label-sm muted">/</span>
        <button
          type="button"
          class="t-label-sm accent-ink"
          onclick={() => void load(seg.path, statusFilter, '')}
        >
          {seg.name}
        </button>
      {/each}
    </nav>

    <div class="storage-toolbar">
      <nav class="row gap-8" aria-label={tr('Catalog status filter', 'Filter status katalog')} style="flex-wrap:wrap">
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === ''}
          class:btn--secondary={statusFilter !== ''}
          onclick={() => void load(prefix, '', '')}
        >
          {tr('All', 'Semua')}
        </button>
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === 'belum'}
          class:btn--secondary={statusFilter !== 'belum'}
          onclick={() => void load(prefix, 'belum', '')}
        >
          {tr('Unindexed', 'Belum terindeks')} ({data.count_belum})
        </button>
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === 'sudah'}
          class:btn--secondary={statusFilter !== 'sudah'}
          onclick={() => void load(prefix, 'sudah', '')}
        >
          {tr('Indexed', 'Sudah terindeks')} ({data.count_sudah})
        </button>
      </nav>

      <div class="storage-search">
        <Icon name="search" size={15} />
        <input
          type="search"
          class="storage-search__input"
          placeholder={tr('Search title, artist, or album...', 'Cari judul, artis, atau album...')}
          aria-label={tr('Filter title, artist, or album', 'Filter judul, artis, atau album')}
          bind:value={searchQuery}
          oninput={(e) => scheduleSearch((e.currentTarget as HTMLInputElement).value)}
        />
      </div>
    </div>

    {#if data.truncated}
      <p class="t-label-sm muted">
        {tr('This page shows only part of the objects under this prefix. Use "Index all unindexed" to process up to 500 objects at once.', 'Halaman ini memuat sebagian objek dari prefix ini. Gunakan "Indeks semua yang belum" untuk memproses hingga 500 objek sekaligus.')}
      </p>
    {/if}

    <section class="card card--flush" aria-labelledby="storage-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="storage-title">{data.prefix || tr('Bucket root', 'Akar bucket')}</h2>
          <p class="t-body-md muted">
            {tr('Artist and album are detected automatically from audio tags (indexed) or file/folder naming (unindexed).', 'Artis dan album otomatis terdeteksi dari tag audio (terindeks) atau struktur nama/folder (belum terindeks).')}
          </p>
        </div>
        <span class="pill">{tr(`${filteredObjects.length} objects`, `${filteredObjects.length} objek`)}</span>
      </div>

      {#if filteredFolders.length > 0 || filteredObjects.length > 0}
        <table class="keys-table">
          <caption>{tr(`Contents of ${data.prefix || 'bucket'}`, `Isi ${data.prefix || 'bucket'}`)}</caption>
          <thead>
            <tr>
              <th scope="col" class="storage-select-col">
                <input
                  class="storage-check"
                  type="checkbox"
                  checked={allChecked}
                  disabled={allObjectKeys.length === 0}
                  aria-label={tr('Select all objects on this page', 'Pilih semua objek di halaman ini')}
                  onchange={(e) => toggleAll((e.currentTarget as HTMLInputElement).checked)}
                />
              </th>
              <th scope="col">{tr('File / Title', 'Berkas / Judul')}</th>
              <th scope="col">{tr('Artist & Album', 'Artis & Album')}</th>
              <th scope="col">{tr('Size', 'Ukuran')}</th>
              <th scope="col">{tr('Catalog', 'Katalog')}</th>
              <th scope="col">{tr('Actions', 'Aksi')}</th>
            </tr>
          </thead>
          <tbody>
            {#each filteredFolders as f (f.path)}
              <tr>
                <td class="storage-select-col"></td>
                <td>
                  <button
                    type="button"
                    class="cell-name accent-ink crumb-nav__link"
                    onclick={() => void load(f.path, statusFilter, '')}
                  >
                    <Icon name="folder" size={15} />
                    <span>{f.name}</span>
                  </button>
                </td>
                <td><span class="t-body-md muted">Folder</span></td>
                <td><span class="t-body-md muted">—</span></td>
                <td><span class="t-label-sm muted">folder</span></td>
                <td>
                  <div class="cell-actions">
                    <button
                      type="button"
                      class="icon-btn icon-btn--ghost"
                      title={tr(`Open folder ${f.name}`, `Buka folder ${f.name}`)}
                      aria-label={tr(`Open folder ${f.name}`, `Buka folder ${f.name}`)}
                      onclick={() => void load(f.path, statusFilter, '')}
                    >
                      <Icon name="folder_open" size={16} />
                    </button>
                  </div>
                </td>
              </tr>
            {/each}

            {#each filteredObjects as o (o.key)}
              {@const qual = qualityLabel(o)}
              <tr>
                <td class="storage-select-col">
                  <input
                    class="storage-check"
                    type="checkbox"
                    checked={selected.includes(o.key)}
                    aria-label={tr(`Select ${o.name}`, `Pilih ${o.name}`)}
                    onchange={(e) => toggleOne(o.key, (e.currentTarget as HTMLInputElement).checked)}
                  />
                </td>
                <td>
                  <div class="storage-track">
                    {#if o.cover_hash}
                      <img
                        class="storage-cover"
                        src={coverSrc(o.cover_hash)}
                        alt=""
                        loading="lazy"
                      />
                    {:else}
                      <span class="storage-cover storage-cover--empty" aria-hidden="true">
                        <Icon name="music_note" size={15} />
                      </span>
                    {/if}
                    <div class="storage-track__text">
                      <span class="cell-name">{o.title || o.name}</span>
                      {#if o.title && o.title !== o.name}
                        <span class="t-label-sm muted storage-track__file">{o.name}</span>
                      {:else if qual}
                        <span class="t-label-sm muted">{qual}</span>
                      {/if}
                    </div>
                  </div>
                </td>
                <td>
                  <div class="storage-meta">
                    {#if o.artist || o.album}
                      <span class="t-body-md storage-meta__artist">{o.artist || 'Unknown Artist'}</span>
                      <span class="t-label-sm muted storage-meta__album">
                        {o.album || '—'}{#if o.meta_source === 'inferred'} · {tr('from filename', 'deteksi nama')}{/if}
                      </span>
                    {:else}
                      <span class="t-label-sm muted">{tr('Not detected', 'Belum terdeteksi')}</span>
                    {/if}
                  </div>
                </td>
                <td>
                  <div class="storage-meta">
                    <span class="t-body-md nowrap">{o.size}</span>
                    {#if qual}
                      <span class="t-label-sm muted nowrap">{qual}</span>
                    {:else}
                      <span class="t-label-sm muted nowrap">{o.modified}</span>
                    {/if}
                  </div>
                </td>
                <td>
                  {#if o.track_id}
                    <Badge label={tr('Indexed', 'Terindeks')} tone="success" small />
                  {:else}
                    <Badge label={tr('Unindexed', 'Belum')} tone="neutral" small />
                  {/if}
                </td>
                <td>
                  <div class="cell-actions">
                    <button
                      type="button"
                      class="icon-btn icon-btn--ghost"
                      disabled={jobRunning || startingJob}
                      title={o.track_id ? tr('Re-index', 'Indeks ulang') : tr('Index to catalog', 'Indeks ke katalog')}
                      aria-label={o.track_id ? tr(`Re-index ${o.name}`, `Indeks ulang ${o.name}`) : tr(`Index ${o.name}`, `Indeks ${o.name}`)}
                      onclick={() => void startStorageJob({ keys: [o.key], prefix })}
                    >
                      <Icon name={o.track_id ? 'refresh' : 'add_circle'} size={16} />
                    </button>
                    {#if o.download_url}
                      <a
                        class="icon-btn icon-btn--ghost"
                        href={o.download_url}
                        target="_blank"
                        rel="noopener"
                        title={tr(`Download ${o.name}`, `Unduh ${o.name}`)}
                        aria-label={tr(`Download ${o.name}`, `Unduh ${o.name}`)}
                      >
                        <Icon name="download" size={16} />
                      </a>
                    {/if}
                    <button
                      type="button"
                      class="icon-btn icon-btn--ghost icon-btn--danger-hover"
                      disabled={jobRunning || deleting}
                      title={tr(`Delete ${o.name}`, `Hapus ${o.name}`)}
                      aria-label={tr(`Delete ${o.name}`, `Hapus ${o.name}`)}
                      onclick={() => openDeleteSingle(o)}
                    >
                      <Icon name="delete" size={16} />
                    </button>
                  </div>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>

        <ul class="keys-cards">
          {#each filteredFolders as f (f.path)}
            <li class="key-card">
              <div class="key-card__head">
                <button
                  type="button"
                  class="key-card__name accent-ink crumb-nav__link"
                  onclick={() => void load(f.path, statusFilter, '')}
                >
                  <Icon name="folder" size={15} />
                  <span>{f.name}</span>
                </button>
                <button
                  type="button"
                  class="icon-btn icon-btn--sm"
                  title={tr(`Open folder ${f.name}`, `Buka folder ${f.name}`)}
                  aria-label={tr(`Open folder ${f.name}`, `Buka folder ${f.name}`)}
                  onclick={() => void load(f.path, statusFilter, '')}
                >
                  <Icon name="folder_open" size={16} />
                </button>
              </div>
            </li>
          {/each}

          {#each filteredObjects as o (o.key)}
            {@const qual = qualityLabel(o)}
            <li class="key-card">
              <div class="key-card__head">
                <label class="row gap-8" style="min-width:0;flex:1">
                  <input
                    class="storage-check"
                    type="checkbox"
                    checked={selected.includes(o.key)}
                    aria-label={tr(`Select ${o.name}`, `Pilih ${o.name}`)}
                    onchange={(e) => toggleOne(o.key, (e.currentTarget as HTMLInputElement).checked)}
                  />
                  {#if o.cover_hash}
                    <img
                      class="storage-cover storage-cover--sm"
                      src={coverSrc(o.cover_hash)}
                      alt=""
                      loading="lazy"
                    />
                  {/if}
                  <span class="key-card__name">{o.title || o.name}</span>
                </label>
                {#if o.track_id}
                  <Badge label={tr('Indexed', 'Terindeks')} tone="success" small />
                {:else}
                  <Badge label={tr('Unindexed', 'Belum')} tone="neutral" small />
                {/if}
              </div>
              {#if o.artist || o.album}
                <span class="t-body-md muted">
                  {[o.artist, o.album].filter(Boolean).join(' · ')}
                  {#if o.meta_source === 'inferred'} ({tr('from filename', 'deteksi nama')}){/if}
                </span>
              {/if}
              <div class="key-card__foot">
                <span class="key-card__meta">
                  <span class="t-label-sm muted">{o.size}{#if qual} · {qual}{/if} · {o.modified}</span>
                </span>
                <span class="key-card__actions">
                  <button
                    type="button"
                    class="icon-btn icon-btn--sm"
                    disabled={jobRunning || startingJob}
                    title={o.track_id ? tr('Re-index', 'Indeks ulang') : tr('Index to catalog', 'Indeks ke katalog')}
                    aria-label={o.track_id ? tr(`Re-index ${o.name}`, `Indeks ulang ${o.name}`) : tr(`Index ${o.name}`, `Indeks ${o.name}`)}
                    onclick={() => void startStorageJob({ keys: [o.key], prefix })}
                  >
                    <Icon name={o.track_id ? 'refresh' : 'add_circle'} size={16} />
                  </button>
                  {#if o.download_url}
                    <a
                      class="icon-btn icon-btn--sm"
                      href={o.download_url}
                      target="_blank"
                      rel="noopener"
                      title={tr(`Download ${o.name}`, `Unduh ${o.name}`)}
                      aria-label={tr(`Download ${o.name}`, `Unduh ${o.name}`)}
                    >
                      <Icon name="download" size={16} />
                    </a>
                  {/if}
                  <button
                    type="button"
                    class="icon-btn icon-btn--sm icon-btn--danger-hover"
                    disabled={jobRunning || deleting}
                    title={tr(`Delete ${o.name}`, `Hapus ${o.name}`)}
                    aria-label={tr(`Delete ${o.name}`, `Hapus ${o.name}`)}
                    onclick={() => openDeleteSingle(o)}
                  >
                    <Icon name="delete" size={16} />
                  </button>
                </span>
              </div>
            </li>
          {/each}
        </ul>

        <div class="card__foot row gap-12" style="flex-wrap:wrap;align-items:center">
          <button
            type="button"
            class="btn btn--primary btn--sm"
            disabled={selected.length === 0 || jobRunning || startingJob}
            onclick={() => void startStorageJob({ keys: selected, prefix })}
          >
            <Icon name="check" size={15} />
            <span>{tr('Index selected', 'Indeks terpilih')} ({selected.length})</span>
          </button>
          <button
            type="button"
            class="btn btn--secondary btn--sm"
            disabled={data.count_belum === 0 || jobRunning || startingJob}
            onclick={() => void startStorageJob({ mode: 'belum', prefix })}
          >
            {tr('Index all unindexed', 'Indeks semua yang belum')} ({data.count_belum})
          </button>
          <button
            type="button"
            class="btn btn--destructive btn--sm"
            disabled={selected.length === 0 || jobRunning || deleting}
            onclick={openDeleteSelected}
          >
            <Icon name="delete" size={15} />
            <span>{tr('Delete selected', 'Hapus terpilih')} ({selected.length})</span>
          </button>
          {#if data.next}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={() => void load(prefix, statusFilter, data?.next ?? '')}
            >
              {tr('Next page', 'Halaman berikutnya')}
            </button>
          {/if}
        </div>
      {:else}
        <EmptyState
          icon="folder_open"
          title={searchQuery.trim() ? tr('No matching results', 'Tidak ada hasil cocok') : tr('No objects', 'Tidak ada objek')}
          text={searchQuery.trim()
            ? tr('Try adjusting your search query for title, artist, or album.', 'Coba ubah kata kunci pencarian judul, artis, atau album.')
            : tr('Drag & drop FLAC/M4A/ALAC files into the upload box above to populate the library.', 'Tarik & lepas file FLAC/M4A/ALAC ke kotak unggah di atas untuk langsung mengisi pustaka.')}
        />
      {/if}
    </section>
  {/if}

  <ConfirmDialog
    open={Boolean(deleteTargets && deleteTargets.length > 0)}
    title={deleteTargets && deleteTargets.length > 1
      ? tr(`Permanently delete ${deleteTargets.length} files?`, `Hapus ${deleteTargets.length} berkas permanen?`)
      : tr('Permanently delete file?', 'Hapus berkas permanen?')}
    message={tr('Files will be deleted from the R2 bucket along with their SQLite catalog entries (unused covers are also cleaned up). This action cannot be undone.', 'Berkas akan dihapus dari bucket R2 beserta entri katalog SQLite (sampul yang tidak lagi terpakai ikut dibersihkan). Tindakan ini tidak dapat dibatalkan.')}
    details={deleteTargets ? deleteDialogDetails(deleteTargets) : []}
    confirmLabel={tr('Delete permanently', 'Hapus permanen')}
    destructive
    busy={deleting}
    onConfirm={confirmDelete}
    onCancel={() => {
      if (!deleting) deleteTargets = null;
    }}
  />
  <ModalDialog
    open={Boolean(organizePreview)}
    title={tr('Auto-sync Artist / Album folders', 'Auto-sync folder Artis / Album')}
    subtitle={organizePreview && organizePreview.pending_count > 0
      ? tr(
          `${organizePreview.pending_count} of ${organizePreview.total_tracks} indexed tracks are not yet organized into Artist / Album folders.`,
          `${organizePreview.pending_count} dari ${organizePreview.total_tracks} lagu terindeks belum masuk struktur folder Artis / Album.`,
        )
      : tr('All indexed tracks are already organized into Artist / Album folders.', 'Seluruh lagu terindeks sudah tersusun rapi di folder Artis / Album.')}
    icon="folder_open"
    size="md"
    onClose={() => {
      if (!startingJob) organizePreview = null;
    }}
  >
    {#if organizePreview && organizePreview.pending_count > 0}
      <p class="t-body-md muted" style="margin-bottom:12px">
        {tr('Moves run server-side on Cloudflare R2 without re-downloading through the VPS. Track IDs and covers remain unchanged.', 'Pemindahan dijalankan langsung di sisi Cloudflare R2 (tanpa mengunduh ulang lewat VPS). ID lagu & sampul tetap sama.')}
      </p>
      <ul class="job-items" style="max-height:240px;margin-bottom:16px">
        {#each organizePreview.pending.slice(0, 12) as mv (mv.track_id)}
          <li class="job-item">
            <div class="job-item__info">
              <span class="job-item__key">{mv.from}</span>
              <span class="t-label-sm accent-ink">→ {mv.to}</span>
            </div>
          </li>
        {/each}
      </ul>
      {#if organizePreview.pending_count > 12}
        <p class="t-label-sm muted" style="margin-bottom:12px">
          {tr(`… and ${organizePreview.pending_count - 12} more files.`, `… dan ${organizePreview.pending_count - 12} berkas lainnya.`)}
        </p>
      {/if}
      <div class="modal__footer">
        <button
          type="button"
          class="btn btn--secondary"
          disabled={startingJob}
          onclick={() => (organizePreview = null)}
        >
          {tr('Cancel', 'Batal')}
        </button>
        <button
          type="button"
          class="btn btn--primary"
          disabled={startingJob}
          onclick={() => void runOrganizeFromDialog()}
        >
          <Icon name="check" size={15} />
          <span>{startingJob ? tr('Starting...', 'Memulai...') : tr(`Start auto-sync (${organizePreview.pending_count})`, `Mulai auto-sync (${organizePreview.pending_count})`)}</span>
        </button>
      </div>
    {:else if organizePreview}
      <p class="t-body-md muted" style="margin-bottom:16px">
        {tr(`${organizePreview.already_organized} tracks are already in the correct folders.`, `${organizePreview.already_organized} lagu sudah berada di folder yang sesuai.`)}
      </p>
      <div class="modal__footer">
        <button type="button" class="btn btn--primary" onclick={() => (organizePreview = null)}>
          {tr('Close', 'Tutup')}
        </button>
      </div>
    {/if}
  </ModalDialog>
</AppShell>
