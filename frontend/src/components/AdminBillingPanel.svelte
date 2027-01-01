<script lang="ts">
  import Alert from './Alert.svelte';
  import Icon from './Icon.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import ModalDialog from './ModalDialog.svelte';
  import ToggleSwitch from './ToggleSwitch.svelte';
  import UnsavedChangesBar from './UnsavedChangesBar.svelte';
  import {
    api,
    ApiError,
    type ApiAdminBillingConfigResponse,
    type ApiAdminBillingOrder,
  } from '../lib/api';
  import { decodeQRISImageFile } from '../lib/qrisDecode';
  import { showToast } from '../lib/toast.svelte';
  import { dateLocale, tr } from '../lib/i18n.svelte';

  interface Props {
    onPendingCountChange?: (count: number) => void;
  }

  let { onPendingCountChange }: Props = $props();

  let loading = $state(true);
  let saving = $state(false);
  let decoding = $state(false);
  let decodeSeq = 0;
  let errorMsg = $state('');
  let txErrorMsg = $state('');
  let savedMsg = $state('');

  interface BillingDraft {
    mayarEnabled: boolean;
    qrisEnabled: boolean;
    qrisPayload: string;
    qrisUniqueCode: boolean;
    qrisTTL: number;
    qrisInjectMeta: boolean;
    byoEnabled: boolean;
    byoPriceIDR: number;
  }

  let cfg = $state<ApiAdminBillingConfigResponse | null>(null);
  let initial = $state<BillingDraft | null>(null);
  let mayarEnabled = $state(true);
  let qrisEnabled = $state(false);
  let qrisPayload = $state('');
  let qrisUniqueCode = $state(true);
  let qrisTTL = $state(15);
  let qrisInjectMeta = $state(false);
  let byoEnabled = $state(false);
  let byoPriceIDR = $state(0);

  let changedCount = $derived.by(() => {
    if (!initial) return 0;
    let count = 0;
    if (mayarEnabled !== initial.mayarEnabled) count++;
    if (qrisEnabled !== initial.qrisEnabled) count++;
    if (qrisPayload.trim() !== initial.qrisPayload) count++;
    if (qrisUniqueCode !== initial.qrisUniqueCode) count++;
    const ttlRaw = String(qrisTTL ?? '').trim();
    if (ttlRaw === '' || Number(ttlRaw) !== initial.qrisTTL) count++;
    if (qrisInjectMeta !== initial.qrisInjectMeta) count++;
    if (byoEnabled !== initial.byoEnabled) count++;
    const priceRaw = String(byoPriceIDR ?? '').trim();
    if (priceRaw === '' || Number(priceRaw) !== initial.byoPriceIDR) count++;
    return count;
  });
  let dirty = $derived(changedCount > 0);
  let qrisPayloadDirty = $derived(Boolean(initial) && qrisPayload.trim() !== initial!.qrisPayload);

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

  function statusLabel(status: string): string {
    switch (status) {
      case 'creating':
        return tr('Creating', 'Membuat');
      case 'pending':
        return tr('Awaiting Payment', 'Menunggu Bayar');
      case 'awaiting_verification':
        return tr('Needs Review', 'Perlu Verifikasi');
      case 'paid':
        return tr('Paid', 'Lunas');
      case 'expired':
        return tr('Expired', 'Kedaluwarsa');
      case 'failed':
        return tr('Failed', 'Gagal');
      case 'cancelled':
        return tr('Rejected/Cancelled', 'Ditolak/Batal');
      default:
        return status;
    }
  }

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
    return new Date(epochSec * 1000).toLocaleString(dateLocale(), {
      day: '2-digit',
      month: 'short',
      hour: '2-digit',
      minute: '2-digit',
    });
  }

  function applyConfig(next: ApiAdminBillingConfigResponse) {
    decodeSeq++;
    decoding = false;
    cfg = next;
    const snap: BillingDraft = {
      mayarEnabled: Boolean(next.mayar_enabled),
      qrisEnabled: Boolean(next.qris_manual_enabled),
      qrisPayload: (next.qris_static_payload ?? '').trim(),
      qrisUniqueCode: Boolean(next.qris_unique_code),
      qrisTTL: next.qris_ttl_minutes || 15,
      qrisInjectMeta: Boolean(next.qris_inject_meta),
      byoEnabled: Boolean(next.byo_enabled),
      byoPriceIDR: Math.max(0, Math.round(Number(next.byo_price_idr) || 0)),
    };
    initial = snap;
    mayarEnabled = snap.mayarEnabled;
    qrisEnabled = snap.qrisEnabled;
    qrisPayload = snap.qrisPayload;
    qrisUniqueCode = snap.qrisUniqueCode;
    qrisTTL = snap.qrisTTL;
    qrisInjectMeta = snap.qrisInjectMeta;
    byoEnabled = snap.byoEnabled;
    byoPriceIDR = snap.byoPriceIDR;
    pendingReviewCount = next.pending_review_count ?? 0;
    onPendingCountChange?.(pendingReviewCount);
  }

  function resetChanges() {
    if (!initial) return;
    decodeSeq++;
    decoding = false;
    mayarEnabled = initial.mayarEnabled;
    qrisEnabled = initial.qrisEnabled;
    qrisPayload = initial.qrisPayload;
    qrisUniqueCode = initial.qrisUniqueCode;
    qrisTTL = initial.qrisTTL;
    qrisInjectMeta = initial.qrisInjectMeta;
    byoEnabled = initial.byoEnabled;
    byoPriceIDR = initial.byoPriceIDR;
    errorMsg = '';
    savedMsg = '';
  }

  async function loadAll() {
    loading = true;
    errorMsg = '';
    txErrorMsg = '';
    try {
      const [cfgResult, txResult] = await Promise.allSettled([
        api.getAdminBillingConfig(),
        api.listAdminBilling(),
      ]);
      if (cfgResult.status === 'fulfilled') {
        applyConfig(cfgResult.value);
      } else {
        const err = cfgResult.reason;
        errorMsg =
          err instanceof ApiError
            ? err.detail || err.message
            : tr('Failed to load payment configuration.', 'Gagal memuat konfigurasi pembayaran.');
      }
      if (txResult.status === 'fulfilled') {
        transactions = txResult.value.transactions ?? [];
        pendingReviewCount =
          txResult.value.pending_review_count ??
          (cfgResult.status === 'fulfilled' ? cfgResult.value.pending_review_count ?? 0 : 0);
        onPendingCountChange?.(pendingReviewCount);
      } else {
        const err = txResult.reason;
        txErrorMsg =
          err instanceof ApiError
            ? err.detail || err.message
            : tr('Failed to load transactions.', 'Gagal memuat riwayat transaksi.');
      }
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
    const op = ++decodeSeq;
    decoding = true;
    errorMsg = '';
    savedMsg = '';
    try {
      const decoded = await decodeQRISImageFile(file);
      if (op !== decodeSeq) return;
      qrisPayload = decoded;
      const matchesSaved = Boolean(initial) && decoded.trim() === initial!.qrisPayload;
      if (matchesSaved) {
        showToast(
          tr('QRIS image matches the currently saved configuration.', 'Foto QRIS sama dengan konfigurasi yang sudah tersimpan.'),
          'info',
        );
      } else {
        showToast(
          tr('QRIS image decoded. Click Save below to apply.', 'Foto QRIS berhasil dibaca. Klik Simpan di bawah untuk menerapkan.'),
          'success',
        );
      }
    } catch (err) {
      if (op !== decodeSeq) return;
      errorMsg = err instanceof Error ? err.message : tr('Failed to read QRIS image.', 'Gagal membaca foto QRIS.');
    } finally {
      if (op === decodeSeq) {
        decoding = false;
      }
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
        byo_enabled: byoEnabled,
        byo_price_idr: Math.max(0, Math.round(Number(byoPriceIDR) || 0)),
      });
      applyConfig(res);
      savedMsg = tr('Payment settings saved and active immediately.', 'Konfigurasi pembayaran disimpan dan langsung aktif.');
      showToast(savedMsg, 'success');
    } catch (err) {
      errorMsg =
        err instanceof ApiError ? err.detail || err.message : tr('Failed to save payment configuration.', 'Gagal menyimpan konfigurasi pembayaran.');
    } finally {
      saving = false;
    }
  }

  async function copyWebhookURL() {
    if (!cfg?.webhook_url_mayar) return;
    try {
      await navigator.clipboard.writeText(cfg.webhook_url_mayar);
      showToast(tr('Mayar webhook URL copied.', 'URL webhook Mayar disalin.'), 'success');
    } catch {
      showToast(tr('Failed to copy webhook URL.', 'Gagal menyalin URL webhook.'), 'error');
    }
  }

  async function refreshTransactions() {
    txErrorMsg = '';
    try {
      const txRes = await api.listAdminBilling();
      transactions = txRes.transactions ?? [];
      pendingReviewCount = txRes.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
    } catch (err) {
      txErrorMsg =
        err instanceof ApiError ? err.detail || err.message : tr('Failed to reload transactions.', 'Gagal memuat ulang transaksi.');
      showToast(txErrorMsg, 'error');
    }
  }

  async function confirmApprove() {
    if (!approveTarget || approveBusy) return;
    approveBusy = true;
    try {
      const res = await api.approveAdminBillingOrder(approveTarget.id, approveAllowExpired);
      showToast(tr('Transaction approved and order activated.', 'Transaksi disetujui dan pesanan telah diaktifkan.'), 'success');
      approveTarget = null;
      approveAllowExpired = false;
      pendingReviewCount = res.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
      await refreshTransactions();
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : tr('Failed to approve transaction.', 'Gagal menyetujui transaksi.'),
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
      showToast(tr('Transaction rejected/cancelled.', 'Transaksi ditolak/dibatalkan.'), 'info');
      rejectTarget = null;
      rejectReason = '';
      pendingReviewCount = res.pending_review_count ?? 0;
      onPendingCountChange?.(pendingReviewCount);
      await refreshTransactions();
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : tr('Failed to reject transaction.', 'Gagal menolak transaksi.'),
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
    <div class="loading-shell">{tr('Loading payment settings...', 'Memuat pengaturan pembayaran...')}</div>
  {:else}
    {#if !initial}
      <section class="setting-card">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg">{tr('Unable to load payment settings', 'Gagal memuat pengaturan pembayaran')}</h2>
            <p class="t-label-sm muted">{tr('Retry loading the current server configuration before making edits.', 'Muat ulang konfigurasi server saat ini sebelum melakukan perubahan.')}</p>
          </div>
          <button type="button" class="btn btn--secondary btn--sm" onclick={loadAll}>
            <Icon name="refresh" size={14} />
            <span>{tr('Retry', 'Coba lagi')}</span>
          </button>
        </div>
      </section>
    {:else}
    <form id="form-billing-settings" class="bp-form" onsubmit={saveConfig}>
      <section class="setting-card" aria-labelledby="bp-providers-title">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="bp-providers-title">{tr('Active Payment Providers', 'Provider Pembayaran Aktif')}</h2>
            <p class="t-label-sm muted">{tr('Enable either provider, both at once, or disable temporarily without restarting the server.', 'Aktifkan salah satu, keduanya sekaligus, atau matikan sementara tanpa restart server.')}</p>
          </div>
          <span class="icon-tile icon-tile--sm"><Icon name="verified_user" size={17} /></span>
        </div>

        <div class="bp-provider-grid">
          <div class="bp-provider-card">
            <div class="bp-provider-head">
              <div>
                <h3 class="t-title-md">{tr('Direct QRIS', 'QRIS Mandiri')}</h3>
                <p class="t-label-sm muted">{tr('Dynamic QRIS from static payload · manual admin verification', 'QRIS dinamis dari QRIS statis · verifikasi manual admin')}</p>
              </div>
              <ToggleSwitch
                id="bp-qris-enabled"
                bind:checked={qrisEnabled}
                ariaLabel={tr('Enable Direct QRIS', 'Aktifkan QRIS Mandiri')}
                stateText={qrisEnabled ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
              />
            </div>
            {#if cfg?.qris_info?.valid}
              <p class="t-body-sm bp-ok">
                {tr('Ready:', 'Siap:')} <strong>{cfg.qris_info.merchant_name || tr('QRIS Merchant', 'Merchant QRIS')}</strong>{cfg.qris_info.merchant_city ? ` · ${cfg.qris_info.merchant_city}` : ''}
                {#if cfg.qris_source === 'env'}
                  <span class="muted"> {tr('(from env)', '(dari env)')}</span>
                {/if}
              </p>
            {:else if cfg?.qris_error}
              <p class="t-body-sm bp-warn">{tr('Invalid payload:', 'Payload tidak valid:')} {cfg.qris_error}</p>
            {:else}
              <p class="t-body-sm muted">{tr('Upload a QRIS image or paste a static QRIS string below.', 'Upload foto QRIS atau tempel string QRIS statis di bawah.')}</p>
            {/if}
          </div>

          <div class="bp-provider-card">
            <div class="bp-provider-head">
              <div>
                <h3 class="t-title-md">Mayar V2</h3>
                <p class="t-label-sm muted">{tr('Automated via API & webhook', 'Otomatis via API & webhook')} ({cfg?.mayar_env || 'sandbox'})</p>
              </div>
              <ToggleSwitch
                id="bp-mayar-enabled"
                bind:checked={mayarEnabled}
                ariaLabel={tr('Enable Mayar V2', 'Aktifkan Mayar V2')}
                stateText={mayarEnabled ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
              />
            </div>
            {#if cfg?.mayar_configured}
              <p class="t-body-sm bp-ok"><code>MAYAR_API_KEY</code> {tr('is configured on the server.', 'terkonfigurasi di server.')}</p>
            {:else}
              <p class="t-body-sm muted"><code>MAYAR_API_KEY</code> {tr('is not set in server', 'belum diisi di')} <code>.env</code>.</p>
            {/if}
            {#if cfg?.webhook_url_mayar}
              <div class="bp-webhook-row">
                <code class="bp-webhook-url">{cfg.webhook_url_mayar}</code>
                <button type="button" class="btn btn--secondary btn--sm" onclick={copyWebhookURL}>
                  {tr('Copy Webhook', 'Salin Webhook')}
                </button>
              </div>
            {/if}
          </div>
        </div>
      </section>

      <section class="setting-card" aria-labelledby="bp-qris-title">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="bp-qris-title">{tr('Direct QRIS Configuration', 'Konfigurasi QRIS Mandiri')}</h2>
            <p class="t-label-sm muted">{tr('Upload a static QRIS image/screenshot or paste the EMVCo string directly. Dynamic QR codes are regenerated with a CRC-16 checksum.', 'Upload foto/screenshot QRIS statis atau tempel string EMVCo secara langsung. QR dinamis akan dibuat ulang dengan checksum CRC-16.')}</p>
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
              <span>{decoding ? tr('Reading QR...', 'Membaca QR...') : tr('Upload QRIS Image', 'Upload Foto QRIS')}</span>
            </button>
          </div>
        </div>

        <label class="field">
          <span class="field__label field__label--sm">{tr('Static QRIS String (EMVCo)', 'String QRIS Statis (EMVCo)')}</span>
          <textarea
            class="input bp-textarea mono"
            rows="3"
            bind:value={qrisPayload}
            placeholder="00020101021126..."
          ></textarea>
          <span class="t-label-sm muted">
            {#if qrisPayloadDirty}
              {tr('Click', 'Klik')} <strong>{tr('Save', 'Simpan')}</strong> {tr('in the bar below to validate CRC-16 and apply this QRIS payload.', 'di bilah bawah untuk memvalidasi CRC-16 dan menerapkan payload QRIS ini.')}
            {:else}
              {tr('Upload a new QRIS image or edit the EMVCo string to update the active merchant QR.', 'Upload foto QRIS baru atau ubah string EMVCo untuk memperbarui QR merchant aktif.')}
            {/if}
          </span>
        </label>

        <div class="bp-qris-opts">
          <div class="set-row">
            <div class="set-row__text">
              <span class="setting__label">{tr('Automatic unique code (+1..+499)', 'Kode unik otomatis (+1..+499)')}</span>
              <p class="setting__hint">
                {tr('Distinguishes pending transaction amounts so bank transfers are easy to match.', 'Membedakan nominal setiap transaksi pending agar mudah dicocokkan dengan mutasi.')}
                {#if !qrisUniqueCode}
                  <strong class="bp-warn"> {tr('Disabled: only 1 active buyer per price tier is allowed at a time.', 'Nonaktif: hanya 1 pembeli aktif per nominal harga dalam satu waktu.')}</strong>
                {/if}
              </p>
            </div>
            <ToggleSwitch
              id="bp-qris-unique"
              bind:checked={qrisUniqueCode}
              ariaLabel={tr('Automatic unique code (+1..+499)', 'Kode unik otomatis (+1..+499)')}
              stateText={qrisUniqueCode ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
            />
          </div>

          <div class="set-row">
            <div class="set-row__text">
              <label class="setting__label" for="bp-qris-ttl">{tr('Payment timer (minutes)', 'Timer pembayaran (menit)')}</label>
              <p class="setting__hint">{tr('Time limit before a pending order expires automatically (5–120 minutes).', 'Batas waktu scan sebelum order pending kedaluwarsa otomatis (5–120 menit).')}</p>
            </div>
            <div class="number-box set-num">
              <input id="bp-qris-ttl" type="number" min={5} max={120} bind:value={qrisTTL} />
              <span class="number-box__unit">{tr('min', 'mnt')}</span>
            </div>
          </div>

          <div class="set-row">
            <div class="set-row__text">
              <span class="setting__label">{tr('Embed order metadata (EMVCo tag 62)', 'Sisipkan metadata order (EMVCo tag 62)')}</span>
              <p class="setting__hint">
                {tr('Adds an order reference', 'Menambahkan referensi order')} (<code>62.05</code>) {tr('and label', 'dan label')} <code>BKS &lt;userid&gt; &lt;tier&gt;</code> (<code>62.08</code>) {tr('without removing the original tag 62.', 'tanpa menghapus tag 62 asli.')}
                <strong>{tr('Optional:', 'Opsional:')}</strong> {tr('not all merchant apps show this in notifications and buyers can still edit tag 62 text — server records remain the source of truth.', 'tidak semua aplikasi merchant menampilkannya di notifikasi dan teks tag 62 tetap dapat diedit pembeli — sumber kebenaran selalu data server.')}
              </p>
            </div>
            <ToggleSwitch
              id="bp-qris-meta"
              bind:checked={qrisInjectMeta}
              ariaLabel={tr('Embed order metadata (EMVCo tag 62)', 'Sisipkan metadata order (EMVCo tag 62)')}
              stateText={qrisInjectMeta ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
            />
          </div>
        </div>
      </section>

      <section class="setting-card" aria-labelledby="bp-byo-title">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="bp-byo-title">{tr('BYO R2 One-Time Unlock', 'Add-On BYO R2 Sekali Bayar')}</h2>
            <p class="t-label-sm muted">{tr('Sell permanent Bring Your Own Cloudflare R2 access as a standalone one-time purchase independent of monthly or yearly subscription tiers.', 'Jual akses Bring Your Own Cloudflare R2 permanen secara sekali bayar terpisah dari langganan tier bulanan atau tahunan.')}</p>
          </div>
          <span class="icon-tile icon-tile--sm"><Icon name="cloud" size={17} /></span>
        </div>

        <div class="bp-qris-opts">
          <div class="set-row">
            <div class="set-row__text">
              <span class="setting__label">{tr('Enable one-time BYO R2 add-on', 'Aktifkan pembelian BYO R2 sekali bayar')}</span>
              <p class="setting__hint">
                {tr('When enabled, any member (including Free tier) can purchase lifetime BYO R2 access on the Plans page. Access persists even if a subscription expires.', 'Saat aktif, semua member (termasuk tier Free) dapat membeli akses BYO R2 seumur hidup di halaman Paket. Akses tetap aktif walau langganan berakhir.')}
              </p>
            </div>
            <ToggleSwitch
              id="bp-byo-enabled"
              bind:checked={byoEnabled}
              ariaLabel={tr('Enable one-time BYO R2 add-on', 'Aktifkan pembelian BYO R2 sekali bayar')}
              stateText={byoEnabled ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
            />
          </div>

          <div class="set-row">
            <div class="set-row__text">
              <label class="setting__label" for="bp-byo-price">{tr('One-time price (IDR)', 'Harga sekali bayar (IDR)')}</label>
              <p class="setting__hint" id="bp-byo-price-hint">
                {tr('Set between Rp10.000 and Rp10.000.000. Buyers pay once via any active payment provider.', 'Atur antara Rp10.000 sampai Rp10.000.000. Pembeli cukup bayar sekali melalui provider pembayaran yang aktif.')}
              </p>
            </div>
            <div class="number-box set-num bp-price-box">
              <span class="number-box__unit">Rp</span>
              <input
                id="bp-byo-price"
                name="byo_price_idr"
                type="number"
                inputmode="numeric"
                min={0}
                max={cfg?.byo_max_price_idr ?? 10_000_000}
                step={1000}
                aria-describedby="bp-byo-price-hint"
                bind:value={byoPriceIDR}
              />
            </div>
          </div>
        </div>

      </section>
    </form>
    {/if}

    <section class="setting-card" aria-labelledby="bp-tx-title">
      <div class="setting-card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="bp-tx-title">{tr('Transaction Review & History', 'Verifikasi & Riwayat Transaksi')}</h2>
          <p class="t-label-sm muted">{tr('Confirm incoming funds in your bank or merchant statement before approving. Tiers and donations are processed only after approval.', 'Periksa mutasi bank/merchant sebelum menekan Setujui. Tier atau donasi hanya diproses setelah disetujui.')}</p>
        </div>
        <div class="bp-tx-tools">
          <div class="set-tabs">
            <button
              type="button"
              class="set-tab"
              class:is-active={txFilter === 'review'}
              onclick={() => (txFilter = 'review')}
            >
              {tr('Needs Review', 'Perlu Cek')}{#if pendingReviewCount > 0} ({pendingReviewCount}){/if}
            </button>
            <button
              type="button"
              class="set-tab"
              class:is-active={txFilter === 'all'}
              onclick={() => (txFilter = 'all')}
            >
              {tr('All', 'Semua')}
            </button>
          </div>
          <button type="button" class="btn btn--secondary btn--sm" onclick={refreshTransactions}>
            <Icon name="refresh" size={14} />
            <span>{tr('Refresh', 'Segarkan')}</span>
          </button>
        </div>
      </div>

      {#if txErrorMsg}
        <Alert kind="error" text={txErrorMsg} />
      {:else if filteredTx.length === 0}
        <p class="t-body-sm muted">
          {txFilter === 'review'
            ? tr('No Direct QRIS transactions are awaiting verification.', 'Tidak ada transaksi QRIS Mandiri yang menunggu verifikasi.')
            : tr('No transactions recorded yet.', 'Belum ada transaksi tercatat.')}
        </p>
      {:else}
        <div class="table-wrap">
          <table class="table bp-table">
            <thead>
              <tr>
                <th>{tr('Order', 'Order')}</th>
                <th>{tr('Account', 'Akun')}</th>
                <th>{tr('Type', 'Jenis')}</th>
                <th>Provider</th>
                <th>{tr('Amount', 'Nominal')}</th>
                <th>{tr('Note', 'Catatan')}</th>
                <th>Status</th>
                <th>{tr('Time', 'Waktu')}</th>
                <th>{tr('Action', 'Aksi')}</th>
              </tr>
            </thead>
            <tbody>
              {#each filteredTx as tx (tx.id)}
                <tr>
                  <td class="mono">{tx.id}</td>
                  <td>{tx.username ? `@${tx.username}` : `#${tx.user_id}`}</td>
                  <td>
                    {tx.kind === 'donation'
                      ? tr('Donation', 'Donasi')
                      : tx.kind === 'byo_unlock'
                        ? tr('BYO R2 Lifetime', 'BYO R2 Seumur Hidup')
                        : `${tx.tier_slug || '-'} (${tx.billing_period || '-'})`}
                  </td>
                  <td>{tx.provider === 'qris_manual' ? tr('Direct QRIS', 'QRIS Mandiri') : 'Mayar V2'}</td>
                  <td>
                    <strong>{fmtIDR(tx.amount_idr)}</strong>
                    {#if tx.unique_code && tx.unique_code > 0}
                      <span class="bp-uniq">+{tx.unique_code}</span>
                    {/if}
                  </td>
                  <td class="bp-note">{tx.payer_note || '-'}</td>
                  <td>
                    <span class={`bp-status bp-status--${tx.status}`}>
                      {statusLabel(tx.status)}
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
                          {tr('Approve', 'Setujui')}
                        </button>
                        <button
                          type="button"
                          class="btn btn--secondary btn--sm"
                          onclick={() => {
                            rejectTarget = tx;
                            rejectReason = '';
                          }}
                        >
                          {tr('Reject', 'Tolak')}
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
                        {tr('Late Approve', 'Setujui Terlambat')}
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

    {#if dirty}
      <UnsavedChangesBar form="form-billing-settings" {changedCount} {saving} onDiscard={resetChanges} />
    {/if}
  {/if}

  <ConfirmDialog
    open={Boolean(approveTarget)}
    title={approveAllowExpired
      ? tr('Approve expired QRIS transaction?', 'Setujui transaksi QRIS yang sudah kedaluwarsa?')
      : tr('Approve Direct QRIS payment?', 'Setujui pembayaran QRIS Mandiri?')}
    message={approveAllowExpired
      ? tr('This order has passed its payment window. Proceed only if the exact transfer has actually settled in your account.', 'Order ini sudah melewati batas waktu. Lanjutkan hanya jika mutasi dana dengan nominal tepat benar-benar sudah masuk.')
      : tr('Verify that the exact amount has arrived in your bank or merchant statement before approving.', 'Pastikan dana dengan nominal tepat sudah masuk ke mutasi rekening/merchant Anda sebelum menyetujui.')}
    details={approveTarget
      ? [
          { label: tr('Order', 'Order'), value: approveTarget.id },
          { label: tr('Account', 'Akun'), value: approveTarget.username ? `@${approveTarget.username}` : `#${approveTarget.user_id}` },
          { label: tr('Amount', 'Nominal'), value: fmtIDR(approveTarget.amount_idr) },
          { label: tr('Note', 'Catatan'), value: approveTarget.payer_note || '-' },
        ]
      : []}
    confirmLabel={approveAllowExpired ? tr('Yes, Late Approve', 'Ya, Setujui Terlambat') : tr('Yes, Approve & Activate', 'Ya, Setujui & Aktifkan')}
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
    title={tr('Reject QRIS transaction?', 'Tolak transaksi QRIS?')}
    subtitle={rejectTarget ? `${rejectTarget.id} · ${fmtIDR(rejectTarget.amount_idr)}` : ''}
    onClose={() => {
      if (!rejectBusy) rejectTarget = null;
    }}
    size="sm"
  >
    <form class="modal__body bp-reject-form" onsubmit={confirmReject}>
      <label class="field">
        <span class="field__label field__label--sm">{tr('Reason (optional)', 'Alasan (opsional)')}</span>
        <input class="input" type="text" maxlength={300} bind:value={rejectReason} placeholder={tr('e.g., transfer not found', 'mis. mutasi tidak ditemukan')} />
      </label>
      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={rejectBusy} onclick={() => (rejectTarget = null)}>
          {tr('Cancel', 'Batal')}
        </button>
        <button type="submit" class="btn btn--primary" disabled={rejectBusy}>
          {rejectBusy ? tr('Processing...', 'Memproses...') : tr('Reject Transaction', 'Tolak Transaksi')}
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
  .bp-price-box { min-width: 170px; }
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
