<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import Alert from '../components/Alert.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { formatAudioBadge, formatBytes, formatDuration } from '../lib/format';
  import {
    offlineState,
    offlineTrackList,
    totalOfflineBytes,
    removeTrackOffline,
    clearAllOfflineTracks,
    refreshOfflineEstimate,
  } from '../lib/offline.svelte';
  import { player, playTrack } from '../lib/player.svelte';
  import { navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  let confirmClear = $state(false);
  let records = $derived(offlineTrackList());
  let cachedBytes = $derived(totalOfflineBytes());

  $effect(() => {
    void refreshOfflineEstimate();
  });

  async function handleClearAll() {
    confirmClear = false;
    await clearAllOfflineTracks();
    showToast('Seluruh cache audio offline dibersihkan.', 'info');
  }
</script>

<AppShell nav="player" active="offline">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-md">Pustaka Offline PWA</h1>
      <p class="t-body-md muted">
        Track lossless yang disimpan di Cache API perangkat ini tetap bisa diputar lancar tanpa koneksi internet.
      </p>
    </div>
    {#if records.length > 0}
      <div class="form-actions">
        <button
          type="button"
          class="btn btn--primary"
          onclick={() => void playTrack(records[0].track, records.map((r) => r.track))}
        >
          <Icon name="play" size={16} />
          <span>Putar Semua Offline</span>
        </button>
        <button type="button" class="btn btn--danger" onclick={() => (confirmClear = true)}>
          <Icon name="delete" size={15} />
          <span>Bersihkan Cache</span>
        </button>
      </div>
    {/if}
  </div>

  {#if !offlineState.supported}
    <Alert kind="warning" text="Browser ini tidak mengekspos Cache API (pastikan diakses lewat HTTPS atau localhost)." />
  {/if}

  <div class="kpi-row kpi-row--3">
    <div class="kpi">
      <div class="kpi__head">
        <span class="kpi__label">Track Tersimpan</span>
        <span class="icon-tile icon-tile--sm"><Icon name="offline_pin" size={16} /></span>
      </div>
      <span class="kpi__value">{records.length}</span>
    </div>
    <div class="kpi">
      <div class="kpi__head">
        <span class="kpi__label">Ukuran Cache Audio</span>
        <span class="icon-tile icon-tile--sm"><Icon name="cloud" size={16} /></span>
      </div>
      <span class="kpi__value">{formatBytes(cachedBytes)}</span>
    </div>
    <div class="kpi">
      <div class="kpi__head">
        <span class="kpi__label">Kapasitas Browser</span>
        <span class="icon-tile icon-tile--sm"><Icon name="speed" size={16} /></span>
      </div>
      <span class="kpi__value">
        {offlineState.storageQuotaBytes > 0 ? formatBytes(offlineState.storageQuotaBytes) : 'Dinamis'}
      </span>
    </div>
  </div>

  {#if records.length === 0}
    <section class="card" style="text-align:center;padding:42px 24px;">
      <h2 class="t-title-lg">Belum ada lagu tersimpan offline</h2>
      <p class="t-body-md muted" style="margin:6px 0 18px;">
        Klik ikon unduh offline pada track, album, atau playlist untuk menyimpannya di perangkat ini.
      </p>
      <div class="form-actions" style="justify-content:center;">
        <button type="button" class="btn btn--primary" onclick={() => navigate('/player')}>
          <Icon name="library_music" size={16} />
          <span>Jelajah Pustaka</span>
        </button>
      </div>
    </section>
  {:else}
    <section class="card">
      <div class="track-list">
        {#each records as rec (rec.track.id)}
          <div class="track-row" class:track-row--active={player.current?.id === rec.track.id}>
            <button
              type="button"
              class="track-row__cover"
              onclick={() => void playTrack(rec.track, records.map((r) => r.track))}
            >
              {#if rec.track.cover_url}
                <img src={apiAssetUrl(rec.track.cover_url)} alt="" />
              {:else}
                <Icon name="music_note" size={18} />
              {/if}
            </button>
            <button
              type="button"
              class="track-row__meta"
              onclick={() => void playTrack(rec.track, records.map((r) => r.track))}
            >
              <div class="track-row__title">{rec.track.title}</div>
              <div class="track-row__sub">
                {rec.track.artist} · {formatBytes(rec.sizeBytes)}
              </div>
            </button>
            <span class="spec-pill spec-pill--offline track-row__spec-col">{formatAudioBadge(rec.track)}</span>
            <span class="track-row__dur">{formatDuration(rec.track.duration)}</span>
            <button
              type="button"
              class="tactile-icon-btn"
              aria-label={`Hapus ${rec.track.title} dari offline`}
              onclick={async () => {
                await removeTrackOffline(rec.track.id);
                showToast(`"${rec.track.title}" dihapus dari cache offline.`, 'info');
              }}
            >
              <Icon name="delete" size={16} />
            </button>
          </div>
        {/each}
      </div>
    </section>
  {/if}

  <ConfirmDialog
    open={confirmClear}
    title="Bersihkan seluruh cache offline?"
    message="Semua file audio yang tersimpan di perangkat ini akan dihapus. File asli di server R2 tidak terpengaruh."
    confirmLabel="Bersihkan Semua"
    destructive
    onConfirm={handleClearAll}
    onCancel={() => (confirmClear = false)}
  />
</AppShell>
