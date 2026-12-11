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

  let loading = $state(true);
  let errorMsg = $state('');
  let prefix = $state('');
  let statusFilter = $state<'' | 'belum' | 'sudah'>('');
  let afterToken = $state('');
  let data = $state<ApiStorageResponse | null>(null);

  let selected = $state<string[]>([]);
  let searchQuery = $state('');
  let autoOrganize = $state(true);
  let dragOver = $state(false);
  let fileInputEl = $state<HTMLInputElement | null>(null);
  let deleteTargets = $state<ApiStorageObject[] | null>(null);
  let deleting = $state(false);
  let organizePreview = $state<ApiOrganizePreviewResponse | null>(null);
  let loadingOrganize = $state(false);

  let filteredObjects = $derived.by(() => {
    const list = data?.objects ?? [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return list;
    return list.filter(
      (o) =>
        o.name.toLowerCase().includes(q) ||
        (o.title ?? '').toLowerCase().includes(q) ||
        (o.artist ?? '').toLowerCase().includes(q) ||
        (o.album ?? '').toLowerCase().includes(q),
    );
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
    opts?: { preserveSelection?: boolean },
  ) {
    loading = true;
    errorMsg = '';
    try {
      const res = await api.listStorage({
        prefix: nextPrefix || undefined,
        status: nextStatus || undefined,
        after: nextAfter || undefined,
      });
      data = res;
      prefix = res.prefix;
      statusFilter = res.status;
      afterToken = nextAfter;
      if (opts?.preserveSelection) {
        const visible = new Set(res.objects.map((o) => o.key));
        selected = selected.filter((k) => visible.has(k));
      } else {
        selected = [];
      }
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memuat isi storage.';
    } finally {
      loading = false;
    }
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
        { label: 'Berkas', value: o.title || o.name },
      ];
      if (o.artist || o.album) {
        rows.push({
          label: 'Artis & Album',
          value: [o.artist, o.album].filter(Boolean).join(' · '),
        });
      }
      rows.push({ label: 'Ukuran', value: o.size });
      return rows;
    }
    const preview = targets
      .slice(0, 3)
      .map((o) => o.title || o.name)
      .join(', ');
    const more = targets.length > 3 ? ` (+${targets.length - 3} lainnya)` : '';
    return [
      { label: 'Jumlah berkas', value: `${targets.length} berkas` },
      { label: 'Daftar', value: `${preview}${more}` },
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
            ? 'Berkas dihapus dari R2 dan katalog.'
            : `${res.deleted_count} berkas dihapus dari R2 dan katalog.`,
          'success',
        );
      } else if (res.deleted_count > 0) {
        showToast(`${res.deleted_count} berkas dihapus, ${res.failed_count} gagal.`, 'warning');
      } else {
        errorMsg = res.failed[0]?.error || 'Gagal menghapus berkas dari R2.';
      }
      await load(prefix, statusFilter, afterToken, { preserveSelection: true });
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus berkas.';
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
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memeriksa susunan folder.';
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
        return { label: 'Berhasil', tone: 'success' };
      case 'failed':
        return { label: 'Gagal', tone: 'error' };
      case 'canceled':
        return { label: 'Dibatalkan', tone: 'neutral' };
      case 'running':
        return {
          label: item.percent && item.percent > 0 ? `Memproses · ${item.percent}%` : 'Memproses',
          tone: 'warning',
        };
      default:
        return { label: 'Antre', tone: 'neutral' };
    }
  }

  function uploadItemBadge(item: StorageUploadItem): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    switch (item.status) {
      case 'ok':
        return { label: 'Terindeks', tone: 'success' };
      case 'failed':
        return { label: 'Gagal', tone: 'error' };
      case 'canceled':
        return { label: 'Dibatalkan', tone: 'neutral' };
      case 'indexing':
        return { label: 'Menyimpan & indeks', tone: 'warning' };
      case 'uploading':
        return { label: `Mengunggah · ${item.percent}%`, tone: 'warning' };
      default:
        return { label: 'Antre', tone: 'neutral' };
    }
  }

  function jobBadge(status: ApiIndexJob['status']): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    switch (status) {
      case 'done':
        return { label: 'Selesai', tone: 'success' };
      case 'partial':
        return { label: 'Sebagian gagal', tone: 'warning' };
      case 'canceled':
        return { label: 'Dibatalkan', tone: 'neutral' };
      case 'failed':
        return { label: 'Gagal', tone: 'error' };
      default:
        return { label: 'Berjalan', tone: 'warning' };
    }
  }

  function uploadOverallBadge(): {
    label: string;
    tone: 'success' | 'warning' | 'error' | 'neutral';
  } {
    if (uploadRunning) return { label: 'Mengunggah', tone: 'warning' };
    if (uploadProg.canceled > 0) return { label: 'Dibatalkan', tone: 'neutral' };
    if (uploadProg.failed > 0 && uploadProg.ok > 0) return { label: 'Sebagian gagal', tone: 'warning' };
    if (uploadProg.failed > 0) return { label: 'Gagal', tone: 'error' };
    return { label: 'Selesai', tone: 'success' };
  }
</script>

<AppShell nav="admin" active="storage">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Penyimpanan</h1>
      <p class="t-body-lg muted">
        Unggah audio langsung ke R2 beserta indeks katalog &amp; sampul otomatis, atau kelola berkas yang sudah ada.
      </p>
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
          <span>{loadingOrganize ? 'Memeriksa...' : 'Auto-sync folder'}</span>
        </button>
        <span class="pill">{data.bucket}</span>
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

  {#if data?.available}
    <section class="card card--roomy upload-card" aria-labelledby="upload-drop-title">
      <div
        class="upload-drop"
        class:upload-drop--drag={dragOver}
        role="region"
        aria-label="Area tarik dan lepas berkas audio"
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
          aria-label="Pilih berkas audio untuk diunggah"
          onchange={handleFileInputChange}
        />
        <span class="icon-tile">
          <Icon name="upload" size={20} />
        </span>
        <div class="upload-drop__text">
          <h2 class="t-title-md" id="upload-drop-title">
            {dragOver ? 'Lepaskan berkas untuk langsung unggah & indeks' : 'Tarik & lepas file audio ke sini'}
          </h2>
          <p class="t-body-md muted">
            Mendukung <strong>.flac</strong>, <strong>.m4a</strong>, dan <strong>.alac</strong> (hingga 512 MB/berkas, unggah bertahap otomatis). Tag judul, artis, album, ISRC, dan cover langsung masuk katalog.
          </p>
        </div>
        <button
          type="button"
          class="btn btn--primary btn--sm"
          onclick={() => fileInputEl?.click()}
        >
          <Icon name="upload" size={15} />
          <span>Pilih berkas</span>
        </button>
      </div>

      <div class="upload-opts">
        <label class="upload-opt">
          <input
            type="checkbox"
            class="storage-check"
            bind:checked={autoOrganize}
          />
          <span class="t-body-md">Susun folder otomatis <strong>Artis / Album</strong> dari tag audio</span>
        </label>
        <span class="t-label-sm muted">
          Tujuan: {prefix || 'Akar bucket'}{autoOrganize ? ' / <Artis> / <Album>' : ''}
        </span>
      </div>
    </section>
  {/if}

  {#if uploadItems.length > 0}
    {@const ub = uploadOverallBadge()}
    <section class="card card--roomy job-panel" aria-labelledby="upload-progress-title" aria-live="polite">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="upload-progress-title">Antrean unggah &amp; indeks otomatis</h2>
          <p class="t-body-md muted">
            {uploadProg.done} dari {uploadProg.total} berkas selesai · {uploadProg.ok} berhasil · {uploadProg.failed} gagal{#if uploadProg.canceled > 0} · {uploadProg.canceled} dibatalkan{/if}.
            {#if uploadRunning}Tetap berjalan walau kamu pindah halaman.{/if}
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
              <span>{uploadCanceling ? 'Membatalkan...' : 'Batalkan'}</span>
            </button>
          {:else}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={dismissStorageUpload}
            >
              Tutup
            </button>
          {/if}
        </div>
      </div>

      <div class="job-progress-row">
        <div
          class="track track--thick"
          role="progressbar"
          aria-label="Progres unggah berkas"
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
                    Mengunggah {formatMB(item.bytesDone)} / {formatMB(item.size)} ({item.percent}%)
                  </span>
                {:else if item.status === 'indexing'}
                  <span class="t-label-sm muted">Mengirim ke R2, membaca tag &amp; ekstrak cover...</span>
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
            {isOrganizeJob ? 'Progres auto-sync folder' : 'Progres indeks katalog'}
          </h2>
          <p class="t-body-md muted">
            {activeJob.done} dari {activeJob.total} berkas {isOrganizeJob ? 'dipindahkan' : 'diproses'} · {activeJob.ok} berhasil · {activeJob.failed} gagal{#if activeJob.canceled && activeJob.canceled > 0} · {activeJob.canceled} dibatalkan{/if}.
            {#if jobRunning}Tetap berjalan walau kamu pindah halaman.{/if}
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
              <span>{cancelingJob ? 'Membatalkan...' : 'Batalkan'}</span>
            </button>
          {:else}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={dismissStorageJob}
            >
              Tutup
            </button>
          {/if}
        </div>
      </div>

      <div class="job-progress-row">
        <div
          class="track track--thick"
          role="progressbar"
          aria-label="Progres indeks berkas"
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
                  Mengunduh {formatMB(item.bytes_done ?? 0)} / {formatMB(item.bytes_total)} ({item.percent ?? 0}%)
                </span>
              {:else if item.outcome}
                <span class="t-label-sm muted">Status: {item.outcome}</span>
              {/if}
            </div>
            <Badge label={b.label} tone={b.tone} small />
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if loading && !data}
    <div class="loading-shell">Memuat isi bucket...</div>
  {:else if data && !data.available}
    <section class="card card--roomy">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg">Penjelajah tidak aktif</h2>
          <p class="t-body-md muted">{data.reason}</p>
        </div>
      </div>
    </section>
  {:else if data}
    <nav class="crumb-nav" aria-label="Lokasi folder">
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
      <nav class="row gap-8" aria-label="Filter status katalog" style="flex-wrap:wrap">
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === ''}
          class:btn--secondary={statusFilter !== ''}
          onclick={() => void load(prefix, '', '')}
        >
          Semua
        </button>
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === 'belum'}
          class:btn--secondary={statusFilter !== 'belum'}
          onclick={() => void load(prefix, 'belum', '')}
        >
          Belum terindeks ({data.count_belum})
        </button>
        <button
          type="button"
          class="btn btn--sm"
          class:btn--primary={statusFilter === 'sudah'}
          class:btn--secondary={statusFilter !== 'sudah'}
          onclick={() => void load(prefix, 'sudah', '')}
        >
          Sudah terindeks ({data.count_sudah})
        </button>
      </nav>

      <div class="storage-search">
        <Icon name="search" size={15} />
        <input
          type="search"
          class="storage-search__input"
          placeholder="Filter judul, artis, atau album..."
          aria-label="Filter judul, artis, atau album"
          bind:value={searchQuery}
        />
      </div>
    </div>

    {#if data.truncated}
      <p class="t-label-sm muted">
        Halaman ini memuat sebagian objek dari prefix ini. Gunakan "Indeks semua yang belum" untuk memproses hingga 500 objek sekaligus.
      </p>
    {/if}

    <section class="card card--flush" aria-labelledby="storage-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="storage-title">{data.prefix || 'Akar bucket'}</h2>
          <p class="t-body-md muted">
            Artis dan album otomatis terdeteksi dari tag audio (terindeks) atau struktur nama/folder (belum terindeks).
          </p>
        </div>
        <span class="pill">{filteredObjects.length} objek</span>
      </div>

      {#if data.folders.length > 0 || filteredObjects.length > 0}
        <table class="keys-table">
          <caption>Isi {data.prefix || 'bucket'}</caption>
          <thead>
            <tr>
              <th scope="col" class="storage-select-col">
                <input
                  class="storage-check"
                  type="checkbox"
                  checked={allChecked}
                  disabled={allObjectKeys.length === 0}
                  aria-label="Pilih semua objek di halaman ini"
                  onchange={(e) => toggleAll((e.currentTarget as HTMLInputElement).checked)}
                />
              </th>
              <th scope="col">Berkas / Judul</th>
              <th scope="col">Artis &amp; Album</th>
              <th scope="col">Ukuran</th>
              <th scope="col">Katalog</th>
              <th scope="col">Aksi</th>
            </tr>
          </thead>
          <tbody>
            {#each data.folders as f (f.path)}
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
                      title={`Buka folder ${f.name}`}
                      aria-label={`Buka folder ${f.name}`}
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
                    aria-label={`Pilih ${o.name}`}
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
                        {o.album || '—'}{#if o.meta_source === 'inferred'} · deteksi nama{/if}
                      </span>
                    {:else}
                      <span class="t-label-sm muted">Belum terdeteksi</span>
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
                    <Badge label="Terindeks" tone="success" small />
                  {:else}
                    <Badge label="Belum" tone="neutral" small />
                  {/if}
                </td>
                <td>
                  <div class="cell-actions">
                    <button
                      type="button"
                      class="icon-btn icon-btn--ghost"
                      disabled={jobRunning || startingJob}
                      title={o.track_id ? 'Indeks ulang' : 'Indeks ke katalog'}
                      aria-label={o.track_id ? `Indeks ulang ${o.name}` : `Indeks ${o.name}`}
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
                        title={`Unduh ${o.name}`}
                        aria-label={`Unduh ${o.name}`}
                      >
                        <Icon name="download" size={16} />
                      </a>
                    {/if}
                    <button
                      type="button"
                      class="icon-btn icon-btn--ghost icon-btn--danger-hover"
                      disabled={jobRunning || deleting}
                      title={`Hapus ${o.name}`}
                      aria-label={`Hapus ${o.name}`}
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
          {#each data.folders as f (f.path)}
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
                  title={`Buka folder ${f.name}`}
                  aria-label={`Buka folder ${f.name}`}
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
                    aria-label={`Pilih ${o.name}`}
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
                  <Badge label="Terindeks" tone="success" small />
                {:else}
                  <Badge label="Belum" tone="neutral" small />
                {/if}
              </div>
              {#if o.artist || o.album}
                <span class="t-body-md muted">
                  {[o.artist, o.album].filter(Boolean).join(' · ')}
                  {#if o.meta_source === 'inferred'} (deteksi nama){/if}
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
                    title={o.track_id ? 'Indeks ulang' : 'Indeks ke katalog'}
                    aria-label={o.track_id ? `Indeks ulang ${o.name}` : `Indeks ${o.name}`}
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
                      title={`Unduh ${o.name}`}
                      aria-label={`Unduh ${o.name}`}
                    >
                      <Icon name="download" size={16} />
                    </a>
                  {/if}
                  <button
                    type="button"
                    class="icon-btn icon-btn--sm icon-btn--danger-hover"
                    disabled={jobRunning || deleting}
                    title={`Hapus ${o.name}`}
                    aria-label={`Hapus ${o.name}`}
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
            <span>Indeks terpilih ({selected.length})</span>
          </button>
          <button
            type="button"
            class="btn btn--secondary btn--sm"
            disabled={data.count_belum === 0 || jobRunning || startingJob}
            onclick={() => void startStorageJob({ mode: 'belum', prefix })}
          >
            Indeks semua yang belum ({data.count_belum})
          </button>
          <button
            type="button"
            class="btn btn--destructive btn--sm"
            disabled={selected.length === 0 || jobRunning || deleting}
            onclick={openDeleteSelected}
          >
            <Icon name="delete" size={15} />
            <span>Hapus terpilih ({selected.length})</span>
          </button>
          {#if data.next}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              onclick={() => void load(prefix, statusFilter, data?.next ?? '')}
            >
              Halaman berikutnya
            </button>
          {/if}
        </div>
      {:else}
        <EmptyState
          icon="folder_open"
          title={searchQuery.trim() ? 'Tidak ada hasil cocok' : 'Tidak ada objek'}
          text={searchQuery.trim()
            ? 'Coba ubah kata kunci pencarian judul, artis, atau album.'
            : 'Tarik & lepas file FLAC/M4A/ALAC ke kotak unggah di atas untuk langsung mengisi pustaka.'}
        />
      {/if}
    </section>
  {/if}

  <ConfirmDialog
    open={Boolean(deleteTargets && deleteTargets.length > 0)}
    title={deleteTargets && deleteTargets.length > 1
      ? `Hapus ${deleteTargets.length} berkas permanen?`
      : 'Hapus berkas permanen?'}
    message="Berkas akan dihapus dari bucket R2 beserta entri katalog SQLite (sampul yang tidak lagi terpakai ikut dibersihkan). Tindakan ini tidak dapat dibatalkan."
    details={deleteTargets ? deleteDialogDetails(deleteTargets) : []}
    confirmLabel="Hapus permanen"
    destructive
    busy={deleting}
    onConfirm={confirmDelete}
    onCancel={() => {
      if (!deleting) deleteTargets = null;
    }}
  />
  <ModalDialog
    open={Boolean(organizePreview)}
    title="Auto-sync folder Artis / Album"
    subtitle={organizePreview && organizePreview.pending_count > 0
      ? `${organizePreview.pending_count} dari ${organizePreview.total_tracks} lagu terindeks belum masuk struktur folder Artis / Album.`
      : 'Seluruh lagu terindeks sudah tersusun rapi di folder Artis / Album.'}
    icon="folder_open"
    size="md"
    onClose={() => {
      if (!startingJob) organizePreview = null;
    }}
  >
    {#if organizePreview && organizePreview.pending_count > 0}
      <p class="t-body-md muted" style="margin-bottom:12px">
        Pemindahan dijalankan langsung di sisi Cloudflare R2 (tanpa mengunduh ulang lewat VPS). ID lagu &amp; sampul di BitChord tetap sama.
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
          … dan {organizePreview.pending_count - 12} berkas lainnya.
        </p>
      {/if}
      <div class="modal__footer">
        <button
          type="button"
          class="btn btn--secondary"
          disabled={startingJob}
          onclick={() => (organizePreview = null)}
        >
          Batal
        </button>
        <button
          type="button"
          class="btn btn--primary"
          disabled={startingJob}
          onclick={() => void runOrganizeFromDialog()}
        >
          <Icon name="check" size={15} />
          <span>{startingJob ? 'Memulai...' : `Mulai auto-sync (${organizePreview.pending_count})`}</span>
        </button>
      </div>
    {:else if organizePreview}
      <p class="t-body-md muted" style="margin-bottom:16px">
        {organizePreview.already_organized} lagu sudah berada di folder yang sesuai.
      </p>
      <div class="modal__footer">
        <button type="button" class="btn btn--primary" onclick={() => (organizePreview = null)}>
          Tutup
        </button>
      </div>
    {/if}
  </ModalDialog>
</AppShell>
