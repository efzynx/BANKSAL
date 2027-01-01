<script lang="ts">
  import { untrack } from 'svelte';
  import QRCode from 'qrcode';
  import ModalDialog from './ModalDialog.svelte';
  import Alert from './Alert.svelte';
  import Icon from './Icon.svelte';
  import {
    api,
    ApiError,
    type ApiBillingChannel,
    type ApiBillingOrder,
  } from '../lib/api';
  import { session, loadSession } from '../lib/session.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { downloadQRISPaymentCard, printBillingReceipt } from '../lib/billingReceipt';
  import { dateLocale, tr } from '../lib/i18n.svelte';

  export interface CheckoutTarget {
    kind: 'subscription' | 'byo_unlock' | 'donation';
    title: string;
    tier_slug?: string;
    billing_period?: 'monthly' | 'yearly' | 'once';
    amount_idr: number;
  }

  interface Props {
    open: boolean;
    target: CheckoutTarget | null;
    initialOrder?: ApiBillingOrder | null;
    channels: ApiBillingChannel[];
    onClose: () => void;
    onSettled?: (order: ApiBillingOrder) => void;
    onUpdated?: (order: ApiBillingOrder) => void;
  }

  let { open, target, initialOrder = null, channels, onClose, onSettled, onUpdated }: Props = $props();

  let selectedChannel = $state('');
  let mobile = $state('');
  let email = $state('');
  let cashtag = $state('');
  let payerNote = $state('');
  let confirmingManual = $state(false);
  let cancellingOrder = $state(false);
  let confirmCancelOpen = $state(false);
  let downloadingQr = $state(false);
  let submitting = $state(false);
  let errorMsg = $state('');
  let order = $state<ApiBillingOrder | null>(null);
  let generatedQrDataUrl = $state('');
  let nowMs = $state(Date.now());

  let isManualChannel = $derived(selectedChannel === 'qris_manual');
  let isManualOrder = $derived(order?.provider === 'qris_manual' || order?.channel_code === 'qris_manual');

  const ALLOWED_SCHEMES = new Set([
    'https:',
    'gopay:',
    'dana:',
    'linkaja:',
    'shopeepay:',
    'ovo:',
    'jeniuspay:',
  ]);

  function safeUrl(raw?: string): string {
    if (!raw) return '';
    try {
      const u = new URL(raw);
      return ALLOWED_SCHEMES.has(u.protocol.toLowerCase()) ? raw : '';
    } catch {
      return '';
    }
  }

  function fmtIDR(v: number): string {
    return new Intl.NumberFormat('id-ID', {
      style: 'currency',
      currency: 'IDR',
      maximumFractionDigits: 0,
    }).format(v);
  }

  function fmtDate(epochSec?: number): string {
    if (!epochSec) return '-';
    return new Date(epochSec * 1000).toLocaleDateString(dateLocale(), {
      day: '2-digit',
      month: 'short',
      year: 'numeric',
    });
  }

  let effectiveExpiryMs = $derived(
    order?.instrument_expires_at && order.instrument_expires_at > 0
      ? order.instrument_expires_at
      : order?.invoice_expires_at ?? 0,
  );

  let countdownText = $derived.by(() => {
    if (!effectiveExpiryMs || order?.status !== 'pending') return '';
    const diff = Math.max(0, Math.floor((effectiveExpiryMs - nowMs) / 1000));
    const h = Math.floor(diff / 3600);
    const m = Math.floor((diff % 3600) / 60);
    const s = diff % 60;
    const pad = (n: number) => String(n).padStart(2, '0');
    return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
  });

  // Generate QR image dari qr_string saat provider tidak memberi qr_image_url
  // (berlaku untuk QRIS maupun instrumen e-wallet berbasis QR).
  $effect(() => {
    const inst = order?.instrument;
    const raw = inst?.qr_string ?? '';
    const hasImg = Boolean(safeUrl(inst?.qr_image_url));
    if (!raw || hasImg) {
      generatedQrDataUrl = '';
      return;
    }
    let cancelled = false;
    void QRCode.toDataURL(raw, { width: 240, margin: 2, errorCorrectionLevel: 'M' })
      .then((url) => {
        if (!cancelled) generatedQrDataUrl = url;
      })
      .catch(() => {
        if (!cancelled) generatedQrDataUrl = '';
      });
    return () => {
      cancelled = true;
    };
  });

  let wasOpen = false;
  let initializedOrderId = '';

  // Inisialisasi state order hanya saat modal baru dibuka atau berpindah ke order lain,
  // supaya refresh daftar channel / session tidak menimpa status terbaru hasil polling.
  $effect(() => {
    const isOpen = open;
    const initOrd = initialOrder;
    const initKey = initOrd?.id ?? '';
    if (isOpen && (!wasOpen || initKey !== initializedOrderId)) {
      wasOpen = true;
      initializedOrderId = initKey;
      untrack(() => {
        errorMsg = '';
        confirmingManual = false;
        cancellingOrder = false;
        confirmCancelOpen = false;
        order = initOrd ? { ...initOrd } : null;
        payerNote = initOrd?.payer_note ?? '';
        if (!email && session.user?.email) {
          email = session.user.email;
        }
        nowMs = Date.now();
      });
    } else if (!isOpen && wasOpen) {
      wasOpen = false;
      initializedOrderId = '';
    }
  });

  // Jaga agar kanal terpilih selalu valid saat daftar kanal dimuat ulang.
  $effect(() => {
    if (channels.length > 0 && !channels.some((c) => c.code === selectedChannel)) {
      selectedChannel = channels[0].code;
    }
  });

  // Timer countdown & polling server hemat rate-limit.
  // - Mayar pending: 15s (2 mnt pertama), lalu 60s.
  // - QRIS Mandiri awaiting_verification: cek setiap 30s hingga disetujui/ditolak admin.
  $effect(() => {
    if (!open || !order) return;
    if (order.status !== 'pending' && order.status !== 'awaiting_verification') return;
    const currentId = order.id;
    const createdAtMs = order.created_at * 1000;
    const tick = setInterval(() => {
      nowMs = Date.now();
    }, 1000);

    let timer: ReturnType<typeof setTimeout> | null = null;
    let cancelled = false;

    const schedulePoll = () => {
      if (cancelled) return;
      const isAwaiting = order?.status === 'awaiting_verification';
      const ageSec = (Date.now() - createdAtMs) / 1000;
      const delayMs = isAwaiting ? 30_000 : ageSec < 120 ? 15_000 : 60_000;
      timer = setTimeout(async () => {
        if (cancelled) return;
        try {
          const res = await api.getBillingOrder(currentId);
          if (cancelled) return;
          order = res.order;
          onUpdated?.(res.order);
          if (res.order.status === 'paid') {
            await loadSession();
            showToast(tr('Payment verified successfully.', 'Pembayaran berhasil diverifikasi.'), 'success');
            onSettled?.(res.order);
            return;
          }
          if (
            res.order.status === 'expired' ||
            res.order.status === 'failed' ||
            res.order.status === 'cancelled'
          ) {
            return;
          }
        } catch {
          // biarkan retry di siklus berikutnya
        }
        schedulePoll();
      }, delayMs);
    };

    schedulePoll();
    return () => {
      cancelled = true;
      clearInterval(tick);
      if (timer) clearTimeout(timer);
    };
  });

  async function submitCheckout(e: SubmitEvent) {
    e.preventDefault();
    if (!target || submitting) return;
    if (!selectedChannel) {
      errorMsg = tr('Select a payment method first.', 'Pilih salah satu metode pembayaran terlebih dahulu.');
      return;
    }
    if (!isManualChannel && !mobile.trim()) {
      errorMsg = tr('Phone number is required to create a transaction.', 'Nomor telepon wajib diisi untuk membuat transaksi.');
      return;
    }
    if (selectedChannel === 'ewallet/jenius' && !cashtag.trim()) {
      errorMsg = tr('Cashtag is required for Jenius Pay.', 'Cashtag wajib diisi untuk Jenius Pay.');
      return;
    }
    submitting = true;
    errorMsg = '';
    try {
      const res = await api.createBillingCheckout({
        kind: target.kind,
        tier_slug: target.tier_slug,
        billing_period: target.billing_period,
        amount_idr: target.amount_idr,
        channel_code: selectedChannel,
        mobile: mobile.trim() || undefined,
        email: email.trim() || undefined,
        cashtag: selectedChannel === 'ewallet/jenius' ? cashtag.trim() : undefined,
      });
      order = res.order;
      payerNote = res.order.payer_note ?? '';
      onUpdated?.(res.order);
      nowMs = Date.now();
    } catch (err) {
      errorMsg =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to start payment checkout.', 'Gagal memulai checkout pembayaran.');
      if (err instanceof ApiError && err.activeOrder) {
        order = err.activeOrder;
        payerNote = err.activeOrder.payer_note ?? '';
        onUpdated?.(err.activeOrder);
      }
    } finally {
      submitting = false;
    }
  }

  async function confirmManualPaid() {
    if (!order || confirmingManual) return;
    confirmingManual = true;
    errorMsg = '';
    try {
      const res = await api.confirmBillingOrder(order.id, payerNote.trim());
      order = res.order;
      onUpdated?.(res.order);
      showToast(tr('Confirmation submitted. Waiting for admin verification.', 'Konfirmasi dikirim. Menunggu verifikasi admin.'), 'success');
    } catch (err) {
      errorMsg =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to submit payment confirmation.', 'Gagal mengirim konfirmasi pembayaran.');
    } finally {
      confirmingManual = false;
    }
  }

  async function confirmCancelOrder() {
    if (!order || cancellingOrder) return;
    cancellingOrder = true;
    errorMsg = '';
    try {
      const res = await api.cancelBillingOrder(order.id);
      order = res.order;
      confirmCancelOpen = false;
      onUpdated?.(res.order);
      showToast(tr('Transaction cancelled. You can create a new order.', 'Transaksi dibatalkan. Anda dapat membuat pesanan baru.'), 'info');
    } catch (err) {
      errorMsg =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to cancel transaction.', 'Gagal membatalkan transaksi.');
    } finally {
      cancellingOrder = false;
    }
  }

  async function handleDownloadQR() {
    if (!order || downloadingQr) return;
    downloadingQr = true;
    try {
      await downloadQRISPaymentCard(order, safeUrl(order.instrument?.qr_image_url) || undefined);
      showToast(tr('QRIS image downloaded.', 'Gambar QRIS berhasil diunduh.'), 'success');
    } catch (err) {
      showToast(err instanceof Error ? err.message : tr('Failed to download QRIS image.', 'Gagal mengunduh gambar QRIS.'), 'error');
    } finally {
      downloadingQr = false;
    }
  }

  function printReceipt() {
    if (!order) return;
    printBillingReceipt(order, session.user);
  }

  async function copyText(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text);
      showToast(tr(`${label} copied.`, `${label} disalin.`), 'success');
    } catch {
      showToast(tr(`Failed to copy ${label}.`, `Gagal menyalin ${label}.`), 'error');
    }
  }

  async function refreshStatusNow() {
    if (!order) return;
    try {
      const res = await api.getBillingOrder(order.id);
      order = res.order;
      onUpdated?.(res.order);
      if (res.order.status === 'paid') {
        await loadSession();
        showToast(tr('Payment verified successfully.', 'Pembayaran berhasil diverifikasi.'), 'success');
        onSettled?.(res.order);
      } else {
        showToast(tr(`Current status: ${res.order.status}`, `Status saat ini: ${res.order.status}`), 'info');
      }
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to check status.', 'Gagal cek status.'), 'error');
    }
  }
</script>

<ModalDialog
  {open}
  title={order?.status === 'paid'
    ? tr('Payment Receipt', 'Bukti Pembayaran')
    : order?.status === 'awaiting_verification'
      ? tr('Awaiting Verification', 'Menunggu Verifikasi')
      : target?.title || tr('Payment Checkout', 'Checkout Pembayaran')}
  subtitle={order ? tr(`Order ${order.id}`, `Pesanan ${order.id}`) : tr('Choose an available payment method.', 'Pilih metode pembayaran yang tersedia.')}
  icon={order?.status === 'paid' ? 'check_circle' : 'verified_user'}
  size="md"
  lightDismiss={!submitting && !confirmingManual}
  onClose={onClose}
>
  <div class="modal__body">
    {#if !target && !order}
      <p class="muted">{tr('No plan selected.', 'Tidak ada paket yang dipilih.')}</p>
    {:else if order?.status === 'paid'}
      <div class="co-success">
        <div class="co-success__icon"><Icon name="check_circle" size={40} /></div>
        <h3 class="t-title-lg">{tr('Thank you. Your payment is verified.', 'Terima kasih! Pembayaran terverifikasi.')}</h3>
        <div class="co-summary co-receipt">
          <div><span class="muted">{tr('Amount', 'Nominal')}</span><strong>{fmtIDR(order.amount_idr)}</strong></div>
          <div><span class="muted">{tr('Transaction ID', 'ID Transaksi')}</span><code class="mono co-id-val">{order.mayar_transaction_id || order.id}</code></div>
          <div><span class="muted">{tr('Method', 'Metode')}</span><strong>{isManualOrder ? tr('Direct QRIS', 'QRIS Mandiri') : order.channel_code.toUpperCase()}</strong></div>
          <div><span class="muted">{tr('Date', 'Tanggal')}</span><strong>{fmtDate(order.updated_at || order.created_at)}</strong></div>
          {#if order.kind === 'subscription'}
            <div><span class="muted">{tr('Active From', 'Aktif Mulai')}</span><strong>{fmtDate(order.period_start)}</strong></div>
            <div><span class="muted">{tr('Expires', 'Berakhir')}</span><strong>{fmtDate(order.period_end)}</strong></div>
          {:else if order.kind === 'byo_unlock'}
            <div><span class="muted">{tr('Add-On', 'Add-On')}</span><strong>{tr('BYO R2 Storage', 'BYO R2 Storage')}</strong></div>
            <div><span class="muted">{tr('Access', 'Akses')}</span><strong>{tr('Lifetime (No Expiry)', 'Seumur Hidup (Permanen)')}</strong></div>
          {:else}
            <div><span class="muted">{tr('Type', 'Jenis')}</span><strong>{tr('Voluntary Supporter', 'Donatur Sukarela')}</strong></div>
          {/if}
        </div>
        <p class="t-body-sm muted">
          {order.kind === 'subscription'
            ? tr('Your account tier, Vault quota, and feature access have been updated automatically.', 'Tier akun, kuota Vault, dan akses fitur Anda sudah diperbarui secara otomatis.')
            : order.kind === 'byo_unlock'
              ? tr('BYO R2 lifetime access is now active on your account. Connect your Cloudflare R2 bucket in Vault → BYO R2.', 'Akses BYO R2 seumur hidup sudah aktif di akun Anda. Hubungkan bucket Cloudflare R2 Anda di menu Vault → BYO R2.')
              : tr('Your voluntary donation has been recorded. Thank you for supporting BANKSAL.', 'Donasi sukarela Anda sudah tercatat. Terima kasih telah mendukung BANKSAL.')}
        </p>
        <div class="modal__footer">
          <button type="button" class="btn btn--secondary" onclick={printReceipt}>
            {tr('Print Receipt', 'Cetak Struk')}
          </button>
          <button type="button" class="btn btn--primary" onclick={onClose}>
            {tr('Done', 'Selesai')}
          </button>
        </div>
      </div>
    {:else if order?.status === 'awaiting_verification'}
      <div class="co-pending">
        <Alert
          kind="info"
          text={tr('We received your payment confirmation. An admin will review the transfer and activate your order shortly.', 'Konfirmasi pembayaran Anda sudah kami terima. Admin akan memeriksa mutasi dan mengaktifkan pesanan Anda segera.')}
        />
        <div class="co-summary">
          <div><span class="muted">{tr('Amount Paid', 'Nominal Dibayar')}</span><strong>{fmtIDR(order.amount_idr)}</strong></div>
          <div><span class="muted">{tr('Method', 'Metode')}</span><strong>{tr('Direct QRIS', 'QRIS Mandiri')}</strong></div>
          {#if order.unique_code && order.unique_code > 0}
            <div><span class="muted">{tr('Base Price', 'Harga Dasar')}</span><span>{fmtIDR(order.base_amount_idr || order.amount_idr - order.unique_code)}</span></div>
            <div><span class="muted">{tr('Unique Code', 'Kode Unik')}</span><strong class="mono">+{order.unique_code}</strong></div>
          {/if}
          {#if order.payer_note}
            <div style="grid-column: 1 / -1;"><span class="muted">{tr('Sender Note', 'Catatan Pengirim')}</span><span>{order.payer_note}</span></div>
          {/if}
        </div>
        <div class="modal__footer">
          <button type="button" class="btn btn--secondary" onclick={onClose}>{tr('Close', 'Tutup')}</button>
          <button type="button" class="btn btn--primary" onclick={refreshStatusNow}>
            <Icon name="refresh" size={14} />
            <span>{tr('Check Status', 'Cek Status')}</span>
          </button>
        </div>
      </div>
    {:else if order}
      <div class="co-pending">
        {#if errorMsg}
          <Alert kind="error" text={errorMsg} />
        {/if}

        <div class="co-summary">
          <div>
            <span class="muted">{tr('Exact Total Due', 'Total Bayar Tepat')}</span>
            <strong class="co-total-highlight">{fmtIDR(order.amount_idr)}</strong>
          </div>
          <div>
            <span class="muted">{tr('Method', 'Metode')}</span>
            <strong>{isManualOrder ? tr('Direct QRIS', 'QRIS Mandiri') : order.channel_code.toUpperCase()}</strong>
          </div>
          {#if isManualOrder && order.unique_code && order.unique_code > 0}
            <div>
              <span class="muted">{tr('Base Amount', 'Nominal Dasar')}</span>
              <span>{fmtIDR(order.base_amount_idr || order.amount_idr - order.unique_code)}</span>
            </div>
            <div>
              <span class="muted">{tr('Unique Code', 'Kode Unik')}</span>
              <strong class="mono">+{order.unique_code}</strong>
            </div>
          {/if}
          {#if countdownText}
            <div><span class="muted">{tr('Time Limit', 'Batas Waktu')}</span><strong class="mono">{countdownText}</strong></div>
          {/if}
          {#if isManualOrder && order.instrument?.merchant_name}
            <div>
              <span class="muted">{tr('Merchant', 'Merchant')}</span>
              <strong>{order.instrument.merchant_name}{order.instrument.merchant_city ? ` · ${order.instrument.merchant_city}` : ''}</strong>
            </div>
          {/if}
        </div>

        {#if order.status === 'creating'}
          <Alert
            kind="info"
            text={tr('Your transaction is being created with the payment provider. Please wait a moment and click Check Status.', 'Transaksi Anda sedang dibuat di provider pembayaran. Mohon tunggu sebentar lalu tekan Cek Status.')}
          />
        {:else if order.status === 'expired' || order.status === 'failed' || order.status === 'cancelled'}
          <Alert
            kind="error"
            text={tr(
              `Transaction ${order.status}${order.last_error ? `: ${order.last_error}` : ''}. Please close this dialog and create a new transaction.`,
              `Transaksi ${order.status === 'cancelled' ? 'dibatalkan' : order.status}${order.last_error ? `: ${order.last_error}` : ''}. Silakan tutup dan buat transaksi baru.`,
            )}
          />
        {:else if order.instrument}
          {#if order.instrument.kind === 'qris'}
            <div class="co-instrument">
              {#if isManualOrder && order.unique_code && order.unique_code > 0}
                <div class="co-code-row">
                  <span class="t-body-sm muted">{tr('Transfer the exact amount of', 'Transfer tepat')} <strong>{fmtIDR(order.amount_idr)}</strong> {tr('for faster verification.', 'agar mudah diverifikasi.')}</span>
                </div>
              {/if}
              {#if safeUrl(order.instrument.qr_image_url)}
                <img class="co-qr" src={safeUrl(order.instrument.qr_image_url)} alt={tr('Payment QRIS code', 'Kode QRIS pembayaran')} />
              {:else if generatedQrDataUrl}
                <img class="co-qr" src={generatedQrDataUrl} alt={tr('Payment QRIS code', 'Kode QRIS pembayaran')} />
              {/if}
              <div class="co-qr-actions">
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  disabled={downloadingQr || (!order.instrument.qr_string && !safeUrl(order.instrument.qr_image_url))}
                  onclick={handleDownloadQR}
                >
                  <Icon name="download" size={14} />
                  <span>{downloadingQr ? tr('Preparing...', 'Menyiapkan...') : tr('Download QRIS', 'Unduh QRIS')}</span>
                </button>
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  onclick={() => copyText(String(order!.amount_idr), tr('Amount', 'Nominal'))}
                >
                  {tr('Copy Amount', 'Salin Nominal')}
                </button>
              </div>
            </div>
            {#if isManualOrder}
              <label class="field">
                <span class="field__label field__label--sm">{tr('Note / Sender Name (optional)', 'Catatan / Nama Pengirim (opsional)')}</span>
                <input class="input" type="text" maxlength={200} bind:value={payerNote} placeholder={tr('e.g., Sender name or bank', 'mis. a/n Budi dari BCA')} />
              </label>
            {/if}
          {:else if order.instrument.kind === 'va' && order.instrument.va_number}
            <div class="co-instrument">
              <span class="t-label-sm muted">{tr('Virtual Account', 'Virtual Account')} {order.instrument.bank_code}</span>
              <div class="co-code-row">
                <strong class="mono co-va">{order.instrument.va_number}</strong>
                <button type="button" class="btn btn--secondary btn--sm" onclick={() => copyText(order!.instrument!.va_number!, tr('VA number', 'Nomor VA'))}>
                  {tr('Copy', 'Salin')}
                </button>
              </div>
            </div>
          {:else if order.instrument.kind === 'retail' && order.instrument.payment_code}
            <div class="co-instrument">
              <span class="t-label-sm muted">{tr('Retail Payment Code', 'Kode Pembayaran Gerai')}</span>
              <div class="co-code-row">
                <strong class="mono co-va">{order.instrument.payment_code}</strong>
                <button type="button" class="btn btn--secondary btn--sm" onclick={() => copyText(order!.instrument!.payment_code!, tr('Payment code', 'Kode Pembayaran'))}>
                  {tr('Copy', 'Salin')}
                </button>
              </div>
            </div>
          {:else if order.instrument.kind === 'ewallet'}
            <div class="co-instrument">
              {#if safeUrl(order.instrument.action_url)}
                <a class="btn btn--primary btn--block" href={safeUrl(order.instrument.action_url)} target="_blank" rel="noopener noreferrer">
                  {tr('Open E-Wallet App', 'Buka Aplikasi E-Wallet')}
                </a>
              {/if}
              {#if order.instrument.qr_string}
                {#if generatedQrDataUrl}
                  <img class="co-qr" src={generatedQrDataUrl} alt={tr('E-wallet payment QR code', 'Kode QR pembayaran e-wallet')} />
                {/if}
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  disabled={downloadingQr}
                  onclick={handleDownloadQR}
                >
                  <Icon name="download" size={14} />
                  <span>{downloadingQr ? tr('Preparing...', 'Menyiapkan...') : tr('Download QR', 'Unduh QR')}</span>
                </button>
              {/if}
            </div>
          {/if}
        {:else}
          <Alert
            kind="info"
            text={tr('Direct payment details are unavailable for this channel. Use the official payment link below.', 'Instrumen pembayaran langsung tidak tersedia dari provider untuk kanal ini. Gunakan tautan pembayaran resmi di bawah.')}
          />
        {/if}

        {#if safeUrl(order.payment_link)}
          <a class="btn btn--secondary btn--block" href={safeUrl(order.payment_link)} target="_blank" rel="noopener noreferrer">
            {tr('Open Payment Page', 'Buka Halaman Pembayaran')}
          </a>
        {/if}

        {#if isManualOrder && order.status === 'pending' && confirmCancelOpen}
          <div class="co-cancel-box">
            <span class="t-body-sm">{tr('Cancel this transaction so you can place a new order? Do not transfer funds after cancelling it.', 'Batalkan transaksi ini agar Anda bisa membuat pesanan lain? Jangan melakukan transfer setelah membatalkan transaksi ini.')}</span>
            <div class="co-qr-actions">
              <button type="button" class="btn btn--secondary btn--sm" disabled={cancellingOrder} onclick={() => (confirmCancelOpen = false)}>
                {tr('Back', 'Kembali')}
              </button>
              <button type="button" class="btn btn--danger btn--sm" disabled={cancellingOrder} onclick={confirmCancelOrder}>
                {cancellingOrder ? tr('Cancelling...', 'Membatalkan...') : tr('Yes, Cancel', 'Ya, Batalkan')}
              </button>
            </div>
          </div>
        {/if}

        <div class="modal__footer co-footer-wrap">
          {#if isManualOrder && order.status === 'pending' && !confirmCancelOpen}
            <button type="button" class="btn btn--secondary" onclick={() => (confirmCancelOpen = true)}>
              {tr('Cancel Transaction', 'Batalkan Transaksi')}
            </button>
          {/if}
          <button type="button" class="btn btn--secondary" onclick={onClose}>{tr('Close', 'Tutup')}</button>
          {#if isManualOrder && order.status === 'pending'}
            <button type="button" class="btn btn--primary" disabled={confirmingManual || cancellingOrder} onclick={confirmManualPaid}>
              <Icon name="check" size={14} />
              <span>{confirmingManual ? tr('Submitting...', 'Mengirim...') : tr('I Have Paid', 'Saya Sudah Bayar')}</span>
            </button>
          {:else}
            <button type="button" class="btn btn--primary" onclick={refreshStatusNow}>
              <Icon name="refresh" size={14} />
              <span>{tr('Check Status', 'Cek Status')}</span>
            </button>
          {/if}
        </div>
      </div>
    {:else if target}
      <form class="co-form" onsubmit={submitCheckout}>
        {#if errorMsg}
          <Alert kind="error" text={errorMsg} />
        {/if}

        <div class="co-summary">
          <div><span class="muted">{tr('Purchase', 'Pembelian')}</span><strong>{target.title}</strong></div>
          <div><span class="muted">{tr('Total', 'Total')}</span><strong>{fmtIDR(target.amount_idr)}</strong></div>
        </div>

        <div class="field">
          <span class="field__label field__label--sm">{tr('Payment Method', 'Metode Pembayaran')}</span>
          {#if channels.length === 0}
            <Alert kind="warning" text={tr('No payment methods are currently active.', 'Belum ada metode pembayaran aktif saat ini.')} />
          {:else}
            <div class="co-channels">
              {#each channels as ch (ch.code)}
                <button
                  type="button"
                  class="co-channel-btn"
                  class:is-active={selectedChannel === ch.code}
                  onclick={() => (selectedChannel = ch.code)}
                >
                  <span>{ch.name || ch.code}</span>
                </button>
              {/each}
            </div>
          {/if}
        </div>

        {#if isManualChannel}
          <p class="t-body-sm muted">
            {tr('A dynamic QRIS code will be generated with the exact amount (plus a unique code if enabled) and verified manually by an admin after you confirm payment.', 'QRIS dinamis akan dibuat otomatis dengan nominal tepat (plus kode unik bila aktif) dan diverifikasi manual oleh admin setelah Anda mengonfirmasi pembayaran.')}
          </p>
        {:else}
          <label class="field">
            <span class="field__label field__label--sm">{tr('WhatsApp / Phone Number (required)', 'Nomor WhatsApp / HP (wajib)')}</span>
            <input class="input" type="tel" bind:value={mobile} placeholder="081234567890" required />
          </label>
        {/if}

        <label class="field">
          <span class="field__label field__label--sm">{tr('Receipt Email', 'Email Struk')} {isManualChannel ? tr('(optional)', '(opsional)') : ''}</span>
          <input class="input" type="email" bind:value={email} placeholder={tr('name@email.com', 'nama@email.com')} required={!isManualChannel} />
        </label>

        {#if selectedChannel === 'ewallet/jenius'}
          <label class="field">
            <span class="field__label field__label--sm">{tr('Jenius Cashtag', 'Cashtag Jenius')}</span>
            <input class="input" type="text" bind:value={cashtag} placeholder="$username" required />
          </label>
        {/if}

        <div class="modal__footer">
          <button type="button" class="btn btn--secondary" disabled={submitting} onclick={onClose}>
            {tr('Cancel', 'Batal')}
          </button>
          <button type="submit" class="btn btn--primary" disabled={submitting || channels.length === 0}>
            {submitting ? tr('Creating transaction...', 'Membuat transaksi...') : tr('Proceed to Payment', 'Lanjut Bayar')}
          </button>
        </div>
      </form>
    {/if}
  </div>
</ModalDialog>

<style>
  .co-form, .co-pending, .co-success { display: flex; flex-direction: column; gap: 14px; }
  .co-summary {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
    padding: 12px 14px;
    border: 1px solid var(--border, rgba(255,255,255,0.12));
    border-radius: 12px;
    background: var(--surface-2, rgba(255,255,255,0.03));
  }
  .co-summary > div {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 0.9rem;
    min-width: 0;
  }
  .co-summary strong,
  .co-summary span,
  .co-summary code {
    overflow-wrap: anywhere;
    word-break: break-word;
  }
  .co-id-val {
    font-size: 0.78rem;
    word-break: break-all;
    line-height: 1.35;
  }
  .co-qr-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    justify-content: center;
  }
  .co-cancel-box {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border-radius: 10px;
    border: 1px solid rgba(248, 113, 113, 0.35);
    background: rgba(248, 113, 113, 0.08);
    text-align: center;
  }
  .co-footer-wrap {
    flex-wrap: wrap;
  }
  .co-channels { display: flex; flex-wrap: wrap; gap: 8px; }
  .co-channel-btn {
    padding: 8px 12px;
    border-radius: 10px;
    border: 1px solid var(--border, rgba(255,255,255,0.14));
    background: var(--surface-2, transparent);
    color: var(--ink, inherit);
    cursor: pointer;
    font-size: 0.85rem;
  }
  .co-channel-btn.is-active {
    border-color: var(--accent, #e4b467);
    background: color-mix(in srgb, var(--accent, #e4b467) 16%, transparent);
    font-weight: 600;
  }
  .co-instrument {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    padding: 14px;
    border-radius: 12px;
    border: 1px solid var(--border, rgba(255,255,255,0.14));
  }
  .co-qr { width: 220px; height: 220px; background: #fff; padding: 8px; border-radius: 10px; object-fit: contain; }
  .co-code-row { display: flex; align-items: center; gap: 10px; width: 100%; justify-content: space-between; }
  .co-va { font-size: 1.15rem; letter-spacing: 0.06em; }
  .co-total-highlight { color: var(--accent, #e4b467); font-size: 1.05rem; }
  .co-success { align-items: center; text-align: center; }
  .co-receipt { width: 100%; text-align: left; }
  .co-success__icon { color: #34d399; }
</style>
