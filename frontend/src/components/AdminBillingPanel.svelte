<script lang="ts">
  import Alert from './Alert.svelte';
  import Icon from './Icon.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import ModalDialog from './ModalDialog.svelte';
  import {
    api,
    ApiError,
    type ApiAdminBillingConfigResponse,
    type ApiAdminBillingOrder,
  } from '../lib/api';
  import { decodeQRISImageFile } from '../lib/qrisDecode';
  import { showToast } from '../lib/toast.svelte';

  interface Props {
    onPendingCountChange?: (count: number) => void;
  }

  let { onPendingCountChange }: Props = $props();

  let loading = $state(true);
  let saving = $state(false);
  let decoding = $state(false);
  let errorMsg = $state('');
  let savedMsg = $state('');

  let cfg = $state<ApiAdminBillingConfigResponse | null>(null);
  let mayarEnabled = $state(true);
  let qrisEnabled = $state(false);
  let qrisPayload = $state('');
  let qrisUniqueCode = $state(true);
  let qrisTTL = $state(15);
  let qrisInjectMeta = $state(false);

  let transactions = $state<ApiAdminBillingOrder[]>([]);
  let txFilter = $state<'review' | 'all'>('review');
  let pendingReviewCount = $state(0);

  let approveTarget = $state<ApiAdminBillingOrder | null>(null);
  let approveAllowExpired = $state(false);
  let approveBusy = $state(false);

  let rejectTarget = $state<ApiAdminBillingOrder | null>(null);
  let rejectReason = $state('');
  let rejectBusy = $state(false);

  let fileInput = $state<HTMLInputElement | null>(null);

  const STATUS_LABELS: Record<string, string> = {
    creating: 'Membuat',
    pending: 'Menunggu Bayar',
    awaiting_verification: 'Perlu Verifikasi',
    paid: 'Lunas',
    expired: 'Kedaluwarsa',
    failed: 'Gagal',
    cancelled: 'Ditolak/Batal',
  };

  let filteredTx = $derived.by(() => {
    if (txFilter === 'all') return transactions;
    return transactions.filter(
      (t) =>
        t.provider === 'qris_manual' &&
        (t.status === 'awaiting_verification' || t.status === 'pending'),
    );
  });

  function fmtIDR(v: number): string {
    return new Intl.NumberFormat('id-ID', {
      style: 'currency',
      currency: 'IDR',
      maximumFractionDigits: 0,
    }).format(v);
  }

  function fmtDateTime(epochSec?: number): string {
    if (!epochSec) return '-';
    return new Date(epochSec * 1000).toLocaleString('id-ID', {
      day: '2-digit',
      month: 'short',
      hour: '2-digit',
      minute: '2-digit',
    });
  }

  function applyConfig(next: ApiAdminBillingConfigResponse) {
    cfg = next;
    mayarEnabled = next.mayar_enabled;
    qrisEnabled = next.qris_manual_enabled;
    qrisPayload = next.qris_static_payload ?? '';
    qrisUniqueCode = next.qris_unique_code;
    qrisTTL = next.qris_ttl_minutes || 15;
    qrisInjectMeta = Boolean(next.qris_inject_meta);
    pendingReviewCount = next.pending_review_count ?? 0;
    onPendingCountChange?.(pendingReviewCount);
  }

  async function loadAll() {
    loading = true;
    errorMsg = '';
    try {
      const [cfgRes, txRes] = await Promise.all([
        api.getAdminBillingConfig(),
        api.listAdminBilling(),
      ]);
      applyConfig(cfgRes);
      transactions = txRes.transactions ?? [];
      pendingReviewCount = txRes.pending_review_count ?? cfgRes.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
    } catch (err) {
      errorMsg =
        err instanceof ApiError ? err.detail || err.message : 'Gagal memuat konfigurasi pembayaran.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void loadAll();
  });

  async function handleFilePicked(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    decoding = true;
    errorMsg = '';
    savedMsg = '';
    try {
      const decoded = await decodeQRISImageFile(file);
      qrisPayload = decoded;
      showToast('Foto QRIS berhasil dibaca. Klik Simpan Konfigurasi untuk menerapkan.', 'success');
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Gagal membaca foto QRIS.';
    } finally {
      decoding = false;
      input.value = '';
    }
  }

  async function saveConfig(event: SubmitEvent) {
    event.preventDefault();
    if (saving) return;
    saving = true;
    errorMsg = '';
    savedMsg = '';
    try {
      const res = await api.putAdminBillingConfig({
        mayar_enabled: mayarEnabled,
        qris_manual_enabled: qrisEnabled,
        qris_static_payload: qrisPayload.trim(),
        qris_unique_code: qrisUniqueCode,
        qris_ttl_minutes: Number(qrisTTL),
        qris_inject_meta: qrisInjectMeta,
      });
      applyConfig(res);
      savedMsg = 'Konfigurasi pembayaran disimpan dan langsung aktif.';
      showToast(savedMsg, 'success');
    } catch (err) {
      errorMsg =
        err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan konfigurasi pembayaran.';
    } finally {
      saving = false;
    }
  }

  async function copyWebhookURL() {
    if (!cfg?.webhook_url_mayar) return;
    try {
      await navigator.clipboard.writeText(cfg.webhook_url_mayar);
      showToast('URL webhook Mayar disalin.', 'success');
    } catch {
      showToast('Gagal menyalin URL webhook.', 'error');
    }
  }

  async function refreshTransactions() {
    try {
      const txRes = await api.listAdminBilling();
      transactions = txRes.transactions ?? [];
      pendingReviewCount = txRes.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : 'Gagal memuat ulang transaksi.',
        'error',
      );
    }
  }

  async function confirmApprove() {
    if (!approveTarget || approveBusy) return;
    approveBusy = true;
    try {
      const res = await api.approveAdminBillingOrder(approveTarget.id, approveAllowExpired);
      showToast('Transaksi disetujui dan pesanan telah diaktifkan.', 'success');
      approveTarget = null;
      approveAllowExpired = false;
      pendingReviewCount = res.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
      await refreshTransactions();
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : 'Gagal menyetujui transaksi.',
        'error',
      );
    } finally {
      approveBusy = false;
    }
  }

  async function confirmReject(event: SubmitEvent) {
    event.preventDefault();
    if (!rejectTarget || rejectBusy) return;
    rejectBusy = true;
    try {
      const res = await api.rejectAdminBillingOrder(rejectTarget.id, rejectReason.trim());
      showToast('Transaksi ditolak/dibatalkan.', 'info');
      rejectTarget = null;
      rejectReason = '';
      pendingReviewCount = res.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
      await refreshTransactions();
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : 'Gagal menolak transaksi.',
        'error',
      );
    } finally {
      rejectBusy = false;
    }
  }
</script>

<div class="bp-root">
  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {:else if savedMsg}
    <Alert kind="success" text={savedMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">Memuat pengaturan pembayaran...</div>
  {:else}
    <form class="bp-form" onsubmit={saveConfig}>
      <section class="setting-card" aria-labelledby="bp-providers-title">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="bp-providers-title">Provider Pembayaran Aktif</h2>
            <p class="t-label-sm muted">Aktifkan salah satu, keduanya sekaligus, atau matikan sementara tanpa restart server.</p>
          </div>
          <span class="icon-tile icon-tile--sm"><Icon name="verified_user" size={17} /></span>
        </div>

        <div class="bp-provider-grid">
          <div class="bp-provider-card">
            <div class="bp-provider-head">
              <div>
                <h3 class="t-title-md">QRIS Mandiri</h3>
                <p class="t-label-sm muted">QRIS dinamis dari QRIS statis · verifikasi manual admin</p>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={qrisEnabled}
                aria-label="Aktifkan QRIS Mandiri"
                class="set-switch"
                class:is-on={qrisEnabled}
                onclick={() => (qrisEnabled = !qrisEnabled)}
              >
                <span class="set-switch__thumb"></span>
                <span class="set-switch__txt">{qrisEnabled ? 'Aktif' : 'Mati'}</span>
              </button>
            </div>
            {#if cfg?.qris_info?.valid}
              <p class="t-body-sm bp-ok">
                Siap: <strong>{cfg.qris_info.merchant_name || 'Merchant QRIS'}</strong>{cfg.qris_info.merchant_city ? ` · ${cfg.qris_info.merchant_city}` : ''}
                {#if cfg.qris_source === 'env'}
                  <span class="muted"> (dari env)</span>
                {/if}
              </p>
            {:else if cfg?.qris_error}
              <p class="t-body-sm bp-warn">Payload tidak valid: {cfg.qris_error}</p>
            {:else}
              <p class="t-body-sm muted">Upload foto QRIS atau tempel string QRIS statis di bawah.</p>
            {/if}
          </div>

          <div class="bp-provider-card">
            <div class="bp-provider-head">
              <div>
                <h3 class="t-title-md">Mayar V2</h3>
                <p class="t-label-sm muted">Otomatis via API &amp; webhook ({cfg?.mayar_env || 'sandbox'})</p>
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={mayarEnabled}
                aria-label="Aktifkan Mayar V2"
                class="set-switch"
                class:is-on={mayarEnabled}
                onclick={() => (mayarEnabled = !mayarEnabled)}
              >
                <span class="set-switch__thumb"></span>
                <span class="set-switch__txt">{mayarEnabled ? 'Aktif' : 'Mati'}</span>
              </button>
            </div>
            {#if cfg?.mayar_configured}
              <p class="t-body-sm bp-ok"><code>MAYAR_API_KEY</code> terkonfigurasi di server.</p>
            {:else}
              <p class="t-body-sm muted"><code>MAYAR_API_KEY</code> belum diisi di <code>.env</code> server.</p>
            {/if}
            {#if cfg?.webhook_url_mayar}
              <div class="bp-webhook-row">
                <code class="bp-webhook-url">{cfg.webhook_url_mayar}</code>
                <button type="button" class="btn btn--secondary btn--sm" onclick={copyWebhookURL}>
                  Salin Webhook
                </button>
              </div>
            {/if}
          </div>
        </div>
      </section>

      <section class="setting-card" aria-labelledby="bp-qris-title">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="bp-qris-title">Konfigurasi QRIS Mandiri</h2>
            <p class="t-label-sm muted">Upload foto/screenshot QRIS statis atau tempel string EMVCo secara langsung. QR dinamis akan dibuat ulang dengan checksum CRC-16.</p>
          </div>
          <div class="bp-upload-actions">
            <input
              bind:this={fileInput}
              type="file"
              accept="image/png,image/jpeg,image/webp"
              class="bp-hidden-file"
              onchange={handleFilePicked}
            />
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              disabled={decoding}
              onclick={() => fileInput?.click()}
            >
              <Icon name="upload" size={14} />
              <span>{decoding ? 'Membaca QR...' : 'Upload Foto QRIS'}</span>
            </button>
          </div>
        </div>

        <label class="field">
          <span class="field__label field__label--sm">String QRIS Statis (EMVCo)</span>
          <textarea
            class="input bp-textarea mono"
            rows="3"
            bind:value={qrisPayload}
            placeholder="00020101021126..."
          ></textarea>
          <span class="t-label-sm muted">
            Setelah di-upload atau ditempel, klik <strong>Simpan Konfigurasi</strong> untuk memvalidasi CRC-16 dan membaca nama merchant.
          </span>
        </label>

        <div class="bp-qris-opts">
          <div class="set-row">
            <div class="set-row__text">
              <span class="setting__label">Kode unik otomatis (+1..+499)</span>
              <p class="setting__hint">
                Membedakan nominal setiap transaksi pending agar mudah dicocokkan dengan mutasi.
                {#if !qrisUniqueCode}
                  <strong class="bp-warn"> Nonaktif: hanya 1 pembeli aktif per nominal harga dalam satu waktu.</strong>
                {/if}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={qrisUniqueCode}
              class="set-switch"
              class:is-on={qrisUniqueCode}
              onclick={() => (qrisUniqueCode = !qrisUniqueCode)}
            >
              <span class="set-switch__thumb"></span>
              <span class="set-switch__txt">{qrisUniqueCode ? 'Aktif' : 'Mati'}</span>
            </button>
          </div>

          <div class="set-row">
            <div class="set-row__text">
              <label class="setting__label" for="bp-qris-ttl">Timer pembayaran (menit)</label>
              <p class="setting__hint">Batas waktu scan sebelum order pending kedaluwarsa otomatis (5–120 menit).</p>
            </div>
            <div class="number-box set-num">
              <input id="bp-qris-ttl" type="number" min={5} max={120} bind:value={qrisTTL} />
              <span class="number-box__unit">mnt</span>
            </div>
          </div>

          <div class="set-row">
            <div class="set-row__text">
              <span class="setting__label">Sisipkan metadata order (EMVCo tag 62)</span>
              <p class="setting__hint">
                Menambahkan referensi order (<code>62.05</code>) dan label <code>BKS &lt;userid&gt; &lt;tier&gt;</code> (<code>62.08</code>) tanpa menghapus tag 62 asli.
                <strong>Opsional:</strong> tidak semua aplikasi merchant menampilkannya di notifikasi dan teks tag 62 tetap dapat diedit pembeli — sumber kebenaran selalu data server.
              </p>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={qrisInjectMeta}
              class="set-switch"
              class:is-on={qrisInjectMeta}
              onclick={() => (qrisInjectMeta = !qrisInjectMeta)}
            >
              <span class="set-switch__thumb"></span>
              <span class="set-switch__txt">{qrisInjectMeta ? 'Aktif' : 'Mati'}</span>
            </button>
          </div>
        </div>

        <div class="bp-save-row">
          <button type="submit" class="btn btn--primary" disabled={saving}>
            <Icon name="check" size={15} />
            <span>{saving ? 'Menyimpan...' : 'Simpan Konfigurasi Pembayaran'}</span>
          </button>
        </div>
      </section>
    </form>

    <section class="setting-card" aria-labelledby="bp-tx-title">
      <div class="setting-card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="bp-tx-title">Verifikasi &amp; Riwayat Transaksi</h2>
          <p class="t-label-sm muted">Periksa mutasi bank/merchant sebelum menekan Setujui. Tier atau donasi hanya diproses setelah disetujui.</p>
        </div>
        <div class="bp-tx-tools">
          <div class="set-tabs">
            <button
              type="button"
              class="set-tab"
              class:is-active={txFilter === 'review'}
              onclick={() => (txFilter = 'review')}
            >
              Perlu Cek{#if pendingReviewCount > 0} ({pendingReviewCount}){/if}
            </button>
            <button
              type="button"
              class="set-tab"
              class:is-active={txFilter === 'all'}
              onclick={() => (txFilter = 'all')}
            >
              Semua
            </button>
          </div>
          <button type="button" class="btn btn--secondary btn--sm" onclick={refreshTransactions}>
            <Icon name="refresh" size={14} />
            <span>Segarkan</span>
          </button>
        </div>
      </div>

      {#if filteredTx.length === 0}
        <p class="t-body-sm muted">
          {txFilter === 'review' ? 'Tidak ada transaksi QRIS Mandiri yang menunggu verifikasi.' : 'Belum ada transaksi tercatat.'}
        </p>
      {:else}
        <div class="table-wrap">
          <table class="table bp-table">
            <thead>
              <tr>
                <th>Order</th>
                <th>Akun</th>
                <th>Jenis</th>
                <th>Provider</th>
                <th>Nominal</th>
                <th>Catatan</th>
                <th>Status</th>
                <th>Waktu</th>
                <th>Aksi</th>
              </tr>
            </thead>
            <tbody>
              {#each filteredTx as tx (tx.id)}
                <tr>
                  <td class="mono">{tx.id}</td>
                  <td>{tx.username ? `@${tx.username}` : `#${tx.user_id}`}</td>
                  <td>{tx.kind === 'donation' ? 'Donasi' : `${tx.tier_slug || '-'} (${tx.billing_period || '-'})`}</td>
                  <td>{tx.provider === 'qris_manual' ? 'QRIS Mandiri' : 'Mayar V2'}</td>
                  <td>
                    <strong>{fmtIDR(tx.amount_idr)}</strong>
                    {#if tx.unique_code && tx.unique_code > 0}
                      <span class="bp-uniq">+{tx.unique_code}</span>
                    {/if}
                  </td>
                  <td class="bp-note">{tx.payer_note || '-'}</td>
                  <td>
                    <span class={`bp-status bp-status--${tx.status}`}>
                      {STATUS_LABELS[tx.status] || tx.status}
                    </span>
                  </td>
                  <td>{fmtDateTime(tx.created_at)}</td>
                  <td>
                    {#if tx.provider === 'qris_manual' && (tx.status === 'awaiting_verification' || tx.status === 'pending')}
                      <div class="bp-actions">
                        <button
                          type="button"
                          class="btn btn--primary btn--sm"
                          onclick={() => {
                            approveAllowExpired = false;
                            approveTarget = tx;
                          }}
                        >
                          Setujui
                        </button>
                        <button
                          type="button"
                          class="btn btn--secondary btn--sm"
                          onclick={() => {
                            rejectTarget = tx;
                            rejectReason = '';
                          }}
                        >
                          Tolak
                        </button>
                      </div>
                    {:else if tx.provider === 'qris_manual' && (tx.status === 'expired' || tx.status === 'cancelled')}
                      <button
                        type="button"
                        class="btn btn--secondary btn--sm"
                        onclick={() => {
                          approveAllowExpired = true;
                          approveTarget = tx;
                        }}
                      >
                        Setujui Terlambat
                      </button>
                    {:else}
                      <span class="muted">-</span>
                    {/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}

  <ConfirmDialog
    open={Boolean(approveTarget)}
    title={approveAllowExpired ? 'Setujui transaksi QRIS yang sudah kedaluwarsa?' : 'Setujui pembayaran QRIS Mandiri?'}
    message={approveAllowExpired
      ? 'Order ini sudah melewati batas waktu. Lanjutkan hanya jika mutasi dana dengan nominal tepat benar-benar sudah masuk.'
      : 'Pastikan dana dengan nominal tepat sudah masuk ke mutasi rekening/merchant Anda sebelum menyetujui.'}
    details={approveTarget
      ? [
          { label: 'Order', value: approveTarget.id },
          { label: 'Akun', value: approveTarget.username ? `@${approveTarget.username}` : `#${approveTarget.user_id}` },
          { label: 'Nominal', value: fmtIDR(approveTarget.amount_idr) },
          { label: 'Catatan', value: approveTarget.payer_note || '-' },
        ]
      : []}
    confirmLabel={approveAllowExpired ? 'Ya, Setujui Terlambat' : 'Ya, Setujui & Aktifkan'}
    busy={approveBusy}
    onConfirm={confirmApprove}
    onCancel={() => {
      if (!approveBusy) {
        approveTarget = null;
        approveAllowExpired = false;
      }
    }}
  />

  <ModalDialog
    open={Boolean(rejectTarget)}
    title="Tolak transaksi QRIS?"
    subtitle={rejectTarget ? `${rejectTarget.id} · ${fmtIDR(rejectTarget.amount_idr)}` : ''}
    onClose={() => {
      if (!rejectBusy) rejectTarget = null;
    }}
    size="sm"
  >
    <form class="modal__body bp-reject-form" onsubmit={confirmReject}>
      <label class="field">
        <span class="field__label field__label--sm">Alasan (opsional)</span>
        <input class="input" type="text" maxlength={300} bind:value={rejectReason} placeholder="mis. mutasi tidak ditemukan" />
      </label>
      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={rejectBusy} onclick={() => (rejectTarget = null)}>
          Batal
        </button>
        <button type="submit" class="btn btn--primary" disabled={rejectBusy}>
          {rejectBusy ? 'Memproses...' : 'Tolak Transaksi'}
        </button>
      </div>
    </form>
  </ModalDialog>
</div>

<style>
  .bp-root, .bp-form { display: flex; flex-direction: column; gap: 16px; }
  .bp-provider-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); gap: 12px; }
  .bp-provider-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 14px;
    border-radius: 12px;
    border: 1px solid var(--border, rgba(255,255,255,0.12));
    background: var(--surface-2, rgba(255,255,255,0.02));
  }
  .bp-provider-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
  .bp-ok { color: #34d399; }
  .bp-warn { color: #f59e0b; }
  .bp-webhook-row { display: flex; gap: 8px; align-items: center; justify-content: space-between; }
  .bp-webhook-url { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 0.78rem; }
  .bp-hidden-file { display: none; }
  .bp-upload-actions { display: flex; gap: 8px; align-items: center; }
  .bp-textarea { width: 100%; resize: vertical; font-size: 0.82rem; line-height: 1.45; }
  .bp-qris-opts { display: flex; flex-direction: column; gap: 8px; margin-top: 8px; }
  .bp-save-row { display: flex; justify-content: flex-end; margin-top: 8px; }
  .bp-tx-tools { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
  .bp-table td { vertical-align: middle; font-size: 0.86rem; }
  .bp-uniq { margin-left: 6px; font-size: 0.74rem; color: #f59e0b; font-weight: 600; }
  .bp-note { max-width: 180px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .bp-actions { display: flex; gap: 6px; }
  .bp-status {
    display: inline-block;
    padding: 3px 8px;
    border-radius: 999px;
    font-size: 0.75rem;
    font-weight: 600;
    background: rgba(255,255,255,0.08);
  }
  .bp-status--awaiting_verification { background: rgba(245,158,11,0.2); color: #fbbf24; }
  .bp-status--paid { background: rgba(52,211,153,0.2); color: #34d399; }
  .bp-status--cancelled, .bp-status--failed, .bp-status--expired { background: rgba(248,113,113,0.18); color: #fca5a5; }
  .bp-reject-form { display: flex; flex-direction: column; gap: 14px; }
</style>
