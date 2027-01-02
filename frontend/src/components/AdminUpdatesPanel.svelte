<script lang="ts">
  import ConfirmDialog from './ConfirmDialog.svelte';
  import ToggleSwitch from './ToggleSwitch.svelte';
  import { ApiError, apiAssetUrl, request } from '../lib/api';
  import { tr } from '../lib/i18n.svelte';
  import { showToast } from '../lib/toast.svelte';

  let status = $state<any>(null);
  let loading = $state(false);
  let checking = $state(false);
  let installing = $state(false);
  let pendingChannel = $state<'stable' | 'beta' | null>(null);
  let ackBeta = $state(false);

  async function loadStatus() {
    loading = true;
    try {
      status = await request('GET', '/api/v1/admin/update/status');
    } catch {
      /* ignore */
    } finally {
      loading = false;
    }
  }

  async function checkNow() {
    checking = true;
    try {
      const result = await request('POST', '/api/v1/admin/update/check', { force: true });
      status = { ...(status || {}), result };
    } catch {
      showToast(tr('Failed to check updates.', 'Gagal memeriksa pembaruan.'), 'error');
    } finally {
      checking = false;
    }
  }

  async function confirmChannel(target: 'stable' | 'beta') {
    pendingChannel = null;
    try {
      await request('PUT', '/api/v1/admin/update/settings', { channel: target });
      await loadStatus();
      await checkNow();
    } catch {
      showToast(tr('Failed to switch release channel.', 'Gagal mengganti channel rilis.'), 'error');
    }
  }

  async function toggleAutoCheck() {
    const next = !(status?.auto_check ?? true);
    try {
      await request('PUT', '/api/v1/admin/update/settings', { auto_check: next });
      status = { ...(status || {}), auto_check: next };
    } catch {
      showToast(tr('Failed to update auto-check setting.', 'Gagal memperbarui pengaturan cek otomatis.'), 'error');
    }
  }

  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let pollInFlight = false;

  function stopPolling() {
    if (pollTimer !== null) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
    pollInFlight = false;
  }

  async function installUpdate() {
    const tag = status?.result?.release?.tag_name;
    if (!tag || installing) return;
    stopPolling();
    installing = true;
    try {
      const jobSnap = await request<{ running?: boolean; stage?: string; error?: string }>('POST', '/api/v1/admin/update/install', {
        tag_name: tag,
        ack_beta_risk: status.channel === 'beta' ? ackBeta : false,
      });
      status = { ...(status || {}), job: jobSnap };
      showToast(tr('Downloading, verifying, backing up DB, and restarting…', 'Mengunduh, memverifikasi, membackup DB, dan restart…'), 'success');
      pollTimer = setInterval(async () => {
        if (pollInFlight) return;
        pollInFlight = true;
        try {
          const job = await request<{ running?: boolean; stage?: string; error?: string }>('GET', '/api/v1/admin/update/job', undefined, { skipUnauthorizedHook: true });
          status = { ...(status || {}), job };
          if (!job.running && job.stage !== 'restarting') {
            stopPolling();
            installing = false;
            if (job.stage === 'failed') {
              showToast(job.error || tr('Update failed.', 'Pembaruan gagal.'), 'error');
            } else {
              await loadStatus();
              const targetVer = tag.replace(/^v/i, '');
              if (status?.current_version === targetVer) {
                showToast(tr('Server restarted on new version.', 'Server aktif kembali pada versi baru.'), 'success');
              }
            }
          }
        } catch {
          // Server restarting; poll /healthz until back online.
          const hz = await fetch(apiAssetUrl('/healthz')).catch(() => null);
          if (hz?.ok) {
            stopPolling();
            installing = false;
            await loadStatus();
            const targetVer = tag.replace(/^v/i, '');
            if (status?.current_version === targetVer) {
              showToast(tr('Server restarted on new version.', 'Server aktif kembali pada versi baru.'), 'success');
            } else {
              showToast(tr('Server returned, but version did not change. Check server logs.', 'Server aktif kembali, namun versi belum berubah. Periksa log server.'), 'error');
            }
          }
        } finally {
          pollInFlight = false;
        }
      }, 2000);
    } catch (err) {
      installing = false;
      const msg = err instanceof ApiError ? (err.detail || err.message) : '';
      showToast(msg || tr('Update refused.', 'Pembaruan ditolak.'), 'error');
    }
  }

  $effect(() => {
    void loadStatus();
    return () => stopPolling();
  });

  let curRes = $derived(status?.result);
  let curCh = $derived(status?.channel === 'beta' ? 'beta' : 'stable');
</script>

<section class="setting-card" style="display:flex;flex-direction:column;gap:14px;">
  <div class="setting-card__head">
    <div class="card__text">
      <h2 class="t-title-lg">{tr('Server Updates (Strict 2-Channel)', 'Pembaruan Server (2 Channel Ketat)')}</h2>
      <p class="t-label-sm muted">
        {tr('Running version:', 'Versi aktif:')} <strong>{status?.current_version ?? '…'}</strong>
        · {curCh.toUpperCase()}
      </p>
    </div>
    <button type="button" class="btn btn--secondary" disabled={checking || loading} onclick={checkNow}>
      {checking ? tr('Checking…', 'Mengecek…') : tr('Check now', 'Cek sekarang')}
    </button>
  </div>

  <div class="set-row">
    <div class="set-row__text">
      <span class="setting__label">{tr('Release channel', 'Channel rilis')}</span>
      <p class="setting__hint">
        {tr('Stable and Beta are strictly isolated. Switching requires manual confirmation.', 'Stable dan Beta terpisah ketat. Perpindahan wajib konfirmasi manual.')}
      </p>
    </div>
    <div style="display:flex;gap:8px;">
      <button type="button" class="btn {curCh === 'stable' ? 'btn--primary' : 'btn--secondary'}" onclick={() => curCh !== 'stable' && (pendingChannel = 'stable')}>Stable</button>
      <button type="button" class="btn {curCh === 'beta' ? 'btn--primary' : 'btn--secondary'}" onclick={() => curCh !== 'beta' && (pendingChannel = 'beta')}>Beta</button>
    </div>
  </div>

  <div class="set-row">
    <div class="set-row__text">
      <span class="setting__label">{tr('Automatic update check', 'Cek pembaruan otomatis')}</span>
    </div>
    <ToggleSwitch checked={status?.auto_check ?? true} onchange={toggleAutoCheck} />
  </div>

  {#if status && !status.can_self_update}
    <p class="t-label-sm muted">
      {tr('Self-update install locked:', 'Install otomatis dikunci:')} <code>{status.blocked_reason}</code>
    </p>
  {/if}

  {#if curRes}
    <div style="padding:12px;border-radius:10px;border:1px solid var(--border, rgba(255,255,255,0.12));display:flex;flex-direction:column;gap:8px;">
      <strong class="t-label-sm">
        {#if curRes.status === 'update_available'}
          {tr(`Update available: ${curRes.release?.tag_name}`, `Pembaruan tersedia: ${curRes.release?.tag_name}`)}
        {:else if curRes.status === 'installed_newer_than_channel'}
          {tr('Installed version is newer than this channel.', 'Versi terpasang lebih baru dari channel ini.')}
        {:else if curRes.status === 'asset_unavailable'}
          {tr('Release found, but archive or minisign signature is missing.', 'Rilis ditemukan, namun arsip atau signature minisign belum lengkap.')}
        {:else if curRes.status === 'rate_limited'}
          {tr('GitHub API rate limit reached.', 'Batas API GitHub tercapai.')}
        {:else if curRes.status === 'up_to_date'}
          {tr('Server is up to date.', 'Server sudah versi terbaru.')}
        {:else}
          {tr('Unable to check updates.', 'Gagal memeriksa pembaruan.')}{curRes.message ? ` (${curRes.message})` : ''}
        {/if}
      </strong>
      {#if curRes.status === 'update_available' && status?.can_self_update}
        {#if curCh === 'beta'}
          <label class="t-label-sm" style="display:flex;gap:8px;align-items:center;">
            <input type="checkbox" bind:checked={ackBeta} />
            <span>{tr('I understand Beta pre-releases may contain bugs.', 'Saya memahami pre-release Beta berisiko memiliki bug.')}</span>
          </label>
        {/if}
        <button
          type="button"
          class="btn btn--primary"
          disabled={installing || (curCh === 'beta' && !ackBeta)}
          onclick={installUpdate}
        >
          {installing
            ? tr('Updating…', 'Memperbarui…')
            : tr('Download, Verify, Backup DB & Install', 'Unduh, Verifikasi, Backup DB & Pasang')}
        </button>
      {/if}
    </div>
  {/if}
</section>

{#if pendingChannel}
  <ConfirmDialog
    open={Boolean(pendingChannel)}
    destructive={false}
    title={pendingChannel === 'beta'
      ? tr('Switch to Beta Channel?', 'Pindah ke Channel Beta?')
      : tr('Switch to Stable Channel?', 'Pindah ke Channel Stable?')}
    message={pendingChannel === 'beta'
      ? tr('Beta only receives pre-releases and may contain bugs. Return to Stable manually.', 'Beta hanya menerima pre-release dan mungkin mengandung bug. Kembali ke Stable harus manual.')
      : tr('Stable only receives verified vX.Y.Z releases.', 'Stable hanya menerima rilis vX.Y.Z yang terverifikasi.')}
    confirmLabel={tr('Confirm', 'Lanjutkan')}
    cancelLabel={tr('Cancel', 'Batal')}
    onConfirm={() => {
      if (pendingChannel) void confirmChannel(pendingChannel);
    }}
    onCancel={() => (pendingChannel = null)}
  />
{/if}
