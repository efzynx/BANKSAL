<script lang="ts">
  import { onMount } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import {
    api,
    ApiError,
    type ApiIndexJob,
    type ApiIndexJobItem,
    type ApiStorageResponse,
  } from '../lib/api';
  import {
    storageJob,
    startStorageJob,
    cancelStorageJob,
    resumeStorageJob,
    dismissStorageJob,
    onStorageJobFinished,
  } from '../lib/storageJob.svelte';
  import { pct } from '../lib/format';

  let loading = $state(true);
  let errorMsg = $state('');
  let prefix = $state('');
  let statusFilter = $state<'' | 'belum' | 'sudah'>('');
  let afterToken = $state('');
  let data = $state<ApiStorageResponse | null>(null);

  let selected = $state<string[]>([]);

  let allObjectKeys = $derived((data?.objects ?? []).map((o) => o.key));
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

  function formatMB(bytes: number): string {
    return `${(bytes / (1024 * 1024)).toFixed(1).replace('.', ',')} MB`;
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
    return onStorageJobFinished(() => {
      void load(prefix, statusFilter, afterToken, { preserveSelection: true });
    });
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
</script>

<AppShell nav="admin" active="storage">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Penyimpanan</h1>
      <p class="t-body-lg muted">
        Isi bucket R2. Yang tampil adalah path relatif terhadap prefix, sama dengan kunci objek di katalog.
      </p>
    </div>
    {#if data?.available}
      <span class="pill">{data.bucket}</span>
    {/if}
  </div>

  <Subnav kind="admin" active="storage" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}
  {#if storageJob.error}
    <Alert kind="error" text={storageJob.error} />
  {/if}

  {#if activeJob}
    {@const jb = jobBadge(activeJob.status)}
    <section class="card card--roomy job-panel" aria-labelledby="job-progress-title" aria-live="polite">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="job-progress-title">Progres indeks katalog</h2>
          <p class="t-body-md muted">
            {activeJob.done} dari {activeJob.total} berkas diproses · {activeJob.ok} berhasil · {activeJob.failed} gagal{#if activeJob.canceled && activeJob.canceled > 0} · {activeJob.canceled} dibatalkan{/if}.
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
              {#if item.error}
                <span class="job-item__err">{item.error}</span>
              {:else if item.status === 'running' && item.bytes_total && item.bytes_total > 0}
                <span class="t-label-sm muted">
                  Mengunduh {formatMB(item.bytes_done ?? 0)} / {formatMB(item.bytes_total)} ({item.percent ?? 0}%)
                </span>
              {:else if item.outcome}
                <span class="t-label-sm muted">Status katalog: {item.outcome}</span>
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
            Folder adalah prefix S3, bukan direktori nyata. Indeks berjalan di latar belakang per berkas tanpa membekukan halaman.
          </p>
        </div>
        <span class="pill">{data.objects.length} objek</span>
      </div>

      {#if data.folders.length > 0 || data.objects.length > 0}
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
              <th scope="col">Nama</th>
              <th scope="col">Ukuran</th>
              <th scope="col">Diubah</th>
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
                <td><span class="t-body-md muted">—</span></td>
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

            {#each data.objects as o (o.key)}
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
                <td><span class="cell-name">{o.name}</span></td>
                <td><span class="t-body-md nowrap">{o.size}</span></td>
                <td><span class="t-body-md nowrap">{o.modified}</span></td>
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

          {#each data.objects as o (o.key)}
            <li class="key-card">
              <div class="key-card__head">
                <label class="row gap-8">
                  <input
                    class="storage-check"
                    type="checkbox"
                    checked={selected.includes(o.key)}
                    aria-label={`Pilih ${o.name}`}
                    onchange={(e) => toggleOne(o.key, (e.currentTarget as HTMLInputElement).checked)}
                  />
                  <span class="key-card__name">{o.name}</span>
                </label>
                {#if o.track_id}
                  <Badge label="Terindeks" tone="success" small />
                {:else}
                  <Badge label="Belum" tone="neutral" small />
                {/if}
              </div>
              <div class="key-card__foot">
                <span class="key-card__meta">
                  <span class="t-label-sm muted">{o.size} · {o.modified}</span>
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
          title="Tidak ada objek"
          text="Tidak ada objek yang cocok di bawah prefix atau filter ini."
        />
      {/if}
    </section>
  {/if}
</AppShell>
