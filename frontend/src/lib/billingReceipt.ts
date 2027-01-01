import QRCode from 'qrcode';
import type { ApiBillingOrder, ApiUser } from './api';
import { dateLocale, i18n, tr } from './i18n.svelte';

function escapeHtml(raw: string): string {
  return raw
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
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

function fmtDateTime(epochSec?: number): string {
  if (!epochSec) return '-';
  return new Date(epochSec * 1000).toLocaleString(dateLocale(), {
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function methodLabel(order: ApiBillingOrder): string {
  if (order.provider === 'qris_manual' || order.channel_code === 'qris_manual') {
    return tr('Direct QRIS', 'QRIS Mandiri');
  }
  return order.channel_code ? order.channel_code.toUpperCase() : tr('Payment', 'Pembayaran');
}

function itemLabel(order: ApiBillingOrder): string {
  if (order.kind === 'donation') return tr('BANKSAL Voluntary Supporter', 'Donatur Sukarela BANKSAL');
  if (order.kind === 'byo_unlock') return tr('BYO R2 Storage · One-Time Lifetime Unlock', 'BYO R2 Storage · Akses Seumur Hidup (Sekali Bayar)');
  const tier = (order.tier_slug || '-').toUpperCase();
  const period =
    order.billing_period === 'yearly'
      ? tr('Yearly (365 days)', 'Tahunan (365 hari)')
      : order.billing_period === 'monthly'
        ? tr('Monthly (30 days)', 'Bulanan (30 hari)')
        : order.billing_period || '-';
  return tr(`Tier ${tier} Subscription · ${period}`, `Langganan Tier ${tier} · ${period}`);
}

/**
 * Mencetak struk resmi BANKSAL 1 halaman menggunakan iframe tersembunyi sehingga
 * tidak ikut mencetak sidebar, modal gelap, atau tombol navigasi halaman.
 */
export function printBillingReceipt(order: ApiBillingOrder, user: ApiUser | null): void {
  const baseAmt = order.base_amount_idr && order.base_amount_idr > 0 ? order.base_amount_idr : order.amount_idr;
  const uniqueCode = order.unique_code ?? 0;
  const buyerDisplay = user ? user.display || user.username : tr('BANKSAL User', 'Pengguna BANKSAL');
  const buyerHandle = user ? `@${user.username} · ID ${user.id}` : '-';
  const txRef = order.mayar_transaction_id || order.id;

  const html = `<!doctype html>
<html lang="${i18n.lang}">
<head>
<meta charset="utf-8" />
<title>${escapeHtml(tr('BANKSAL Receipt', 'Struk BANKSAL'))} - ${escapeHtml(order.id)}</title>
<style>
  @page { size: auto; margin: 14mm; }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    font-family: ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
    background: #ffffff;
    color: #171512;
    display: flex;
    justify-content: center;
    padding: 8px;
  }
  .receipt {
    width: 100%;
    max-width: 420px;
    border: 1.5px solid #231f1a;
    border-radius: 16px;
    overflow: hidden;
    background: #ffffff;
  }
  .r-head {
    background: #171411;
    color: #f6f1e8;
    padding: 20px 22px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
  }
  .r-brand {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .r-mark {
    width: 34px;
    height: 34px;
    border-radius: 9px;
    background: #e4b467;
    color: #171411;
    font-weight: 900;
    font-size: 16px;
    display: flex;
    align-items: center;
    justify-content: center;
    letter-spacing: -0.04em;
  }
  .r-wordmark {
    font-size: 18px;
    font-weight: 800;
    letter-spacing: 0.08em;
  }
  .r-sub {
    font-size: 11px;
    color: #c9bfa9;
    margin-top: 2px;
  }
  .r-stamp {
    padding: 5px 11px;
    border-radius: 999px;
    border: 1.5px solid #34d399;
    color: #34d399;
    font-size: 11px;
    font-weight: 800;
    letter-spacing: 0.09em;
    text-transform: uppercase;
  }
  .r-body { padding: 20px 22px; }
  .r-total-box {
    background: #faf6ee;
    border: 1px solid #e6d7bd;
    border-radius: 12px;
    padding: 14px 16px;
    margin-bottom: 16px;
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .r-total-label { font-size: 12px; color: #6a604e; font-weight: 600; }
  .r-total-val { font-size: 22px; font-weight: 800; color: #171411; letter-spacing: -0.02em; }
  .r-divider {
    border: 0;
    border-top: 1.5px dashed #d6cfc2;
    margin: 14px 0;
  }
  .r-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 14px;
    margin: 9px 0;
    font-size: 12.5px;
    line-height: 1.4;
  }
  .r-key { color: #6b6458; flex: 0 0 auto; }
  .r-val {
    color: #171411;
    font-weight: 600;
    text-align: right;
    overflow-wrap: anywhere;
    word-break: break-word;
    min-width: 0;
  }
  .mono {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 11.5px;
  }
  .r-foot {
    background: #f6f3ed;
    padding: 14px 22px;
    text-align: center;
    font-size: 11px;
    color: #6b6458;
    border-top: 1px solid #e6dfd3;
  }
  .r-foot strong { color: #171411; }
  @media print {
    body { padding: 0; }
    .receipt { max-width: 420px; -webkit-print-color-adjust: exact; print-color-adjust: exact; }
  }
</style>
</head>
<body>
  <article class="receipt">
    <header class="r-head">
      <div class="r-brand">
        <div class="r-mark">B</div>
        <div>
          <div class="r-wordmark">BANKSAL</div>
          <div class="r-sub">${escapeHtml(tr('Official Payment Receipt', 'Bukti Pembayaran Resmi'))}</div>
        </div>
      </div>
      <span class="r-stamp">${escapeHtml(tr('PAID', 'LUNAS'))}</span>
    </header>
    <div class="r-body">
      <div class="r-total-box">
        <span class="r-total-label">${escapeHtml(tr('Total Paid', 'Total Dibayar'))}</span>
        <span class="r-total-val">${escapeHtml(fmtIDR(order.amount_idr))}</span>
      </div>
      <div class="r-row"><span class="r-key">Order ID</span><span class="r-val mono">${escapeHtml(order.id)}</span></div>
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Transaction ID', 'ID Transaksi'))}</span><span class="r-val mono">${escapeHtml(txRef)}</span></div>
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Verified At', 'Waktu Verifikasi'))}</span><span class="r-val">${escapeHtml(fmtDateTime(order.reviewed_at || order.updated_at || order.created_at))}</span></div>
      <hr class="r-divider" />
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Buyer', 'Pembeli'))}</span><span class="r-val">${escapeHtml(buyerDisplay)}</span></div>
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Account', 'Akun'))}</span><span class="r-val mono">${escapeHtml(buyerHandle)}</span></div>
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Item', 'Layanan'))}</span><span class="r-val">${escapeHtml(itemLabel(order))}</span></div>
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Method', 'Metode'))}</span><span class="r-val">${escapeHtml(methodLabel(order))}</span></div>
      ${
        order.kind === 'subscription'
          ? `<div class="r-row"><span class="r-key">${escapeHtml(tr('Active Period', 'Masa Aktif'))}</span><span class="r-val">${escapeHtml(fmtDate(order.period_start))} – ${escapeHtml(fmtDate(order.period_end))}</span></div>`
          : order.kind === 'byo_unlock'
            ? `<div class="r-row"><span class="r-key">${escapeHtml(tr('Access Duration', 'Masa Berlaku'))}</span><span class="r-val">${escapeHtml(tr('Lifetime (No Expiry)', 'Seumur Hidup (Permanen)'))}</span></div>`
            : ''
      }
      <hr class="r-divider" />
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Base Amount', 'Nominal Dasar'))}</span><span class="r-val">${escapeHtml(fmtIDR(baseAmt))}</span></div>
      ${
        uniqueCode > 0
          ? `<div class="r-row"><span class="r-key">${escapeHtml(tr('Unique Code', 'Kode Unik'))}</span><span class="r-val mono">+${escapeHtml(String(uniqueCode))}</span></div>`
          : ''
      }
      <div class="r-row"><span class="r-key">${escapeHtml(tr('Final Total', 'Total Akhir'))}</span><span class="r-val">${escapeHtml(fmtIDR(order.amount_idr))}</span></div>
    </div>
    <footer class="r-foot">
      ${tr('Thank you for supporting', 'Terima kasih telah mendukung')} <strong>BANKSAL</strong>.<br />
      ${escapeHtml(tr('Keep this receipt as your valid payment reference.', 'Simpan struk ini sebagai referensi pembayaran sah Anda.'))}
    </footer>
  </article>
</body>
</html>`;

  const iframe = document.createElement('iframe');
  iframe.style.position = 'fixed';
  iframe.style.right = '0';
  iframe.style.bottom = '0';
  iframe.style.width = '0';
  iframe.style.height = '0';
  iframe.style.border = '0';
  iframe.setAttribute('aria-hidden', 'true');
  document.body.appendChild(iframe);

  const doc = iframe.contentDocument || iframe.contentWindow?.document;
  if (!doc || !iframe.contentWindow) {
    iframe.remove();
    window.print();
    return;
  }
  doc.open();
  doc.write(html);
  doc.close();

  let printed = false;
  let fallbackTimer: ReturnType<typeof setTimeout> | undefined;
  const cleanup = () => {
    setTimeout(() => iframe.remove(), 500);
  };
  const doPrint = () => {
    if (printed) return;
    printed = true;
    if (fallbackTimer !== undefined) {
      clearTimeout(fallbackTimer);
      fallbackTimer = undefined;
    }
    try {
      iframe.contentWindow?.focus();
      iframe.contentWindow?.print();
    } finally {
      cleanup();
    }
  };
  iframe.onload = doPrint;
  // Fallback apabila onload tidak terpanggil pada browser tertentu.
  fallbackTimer = setTimeout(doPrint, 250);
}

/**
 * Menghasilkan kartu PNG QRIS siap simpan & pindai (latar putih bersih)
 * berisi nama merchant, kode QR tajam, nominal tepat, Order ID, dan batas waktu.
 */
export async function downloadQRISPaymentCard(
  order: ApiBillingOrder,
  fallbackImageUrl?: string,
): Promise<void> {
  const width = 720;
  const height = 960;
  const canvas = document.createElement('canvas');
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error(tr('Canvas is not supported by this browser.', 'Canvas tidak didukung browser.'));

  // Latar putih bersih agar semua aplikasi bank/e-wallet mudah memindai dari galeri.
  ctx.fillStyle = '#FFFFFF';
  ctx.fillRect(0, 0, width, height);

  // Header gelap khas BANKSAL.
  ctx.fillStyle = '#171411';
  ctx.fillRect(0, 0, width, 128);
  ctx.fillStyle = '#E4B467';
  ctx.font = '800 30px system-ui, -apple-system, sans-serif';
  ctx.textAlign = 'center';
  ctx.fillText('BANKSAL · QRIS', width / 2, 56);

  const merchantName = order.instrument?.merchant_name || 'Merchant QRIS';
  const merchantCity = order.instrument?.merchant_city || '';
  const merchantLine = merchantCity ? `${merchantName} · ${merchantCity}` : merchantName;
  ctx.fillStyle = '#F6F1E8';
  ctx.font = '600 22px system-ui, -apple-system, sans-serif';
  ctx.fillText(merchantLine.slice(0, 44), width / 2, 96);

  // Kotak QR Code tajam (500×500 dengan margin putih lebar).
  const qrSize = 500;
  const qrX = (width - qrSize) / 2;
  const qrY = 166;
  ctx.strokeStyle = '#E5DEC9';
  ctx.lineWidth = 3;
  ctx.strokeRect(qrX - 12, qrY - 12, qrSize + 24, qrSize + 24);

  const qrRaw = order.instrument?.qr_string ?? '';
  if (qrRaw) {
    const qrCanvas = document.createElement('canvas');
    await QRCode.toCanvas(qrCanvas, qrRaw, {
      width: qrSize,
      margin: 2,
      errorCorrectionLevel: 'M',
      color: { dark: '#000000', light: '#FFFFFF' },
    });
    ctx.drawImage(qrCanvas, qrX, qrY, qrSize, qrSize);
  } else if (fallbackImageUrl) {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.crossOrigin = 'anonymous';
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error(tr('Failed to load QRIS image.', 'Gagal memuat gambar QRIS.')));
      el.src = fallbackImageUrl;
    });
    ctx.drawImage(img, qrX, qrY, qrSize, qrSize);
  } else {
    throw new Error(tr('QRIS data is unavailable.', 'Data QRIS tidak tersedia.'));
  }

  // Nominal tepat & rincian.
  ctx.fillStyle = '#6B6458';
  ctx.font = '600 20px system-ui, -apple-system, sans-serif';
  ctx.fillText(tr('EXACT TOTAL DUE', 'TOTAL BAYAR TEPAT'), width / 2, 728);

  ctx.fillStyle = '#171411';
  ctx.font = '800 54px system-ui, -apple-system, sans-serif';
  ctx.fillText(fmtIDR(order.amount_idr), width / 2, 790);

  if (order.unique_code && order.unique_code > 0) {
    ctx.fillStyle = '#B45309';
    ctx.font = '600 18px system-ui, -apple-system, sans-serif';
    ctx.fillText(
      tr(
        `Includes unique code +${order.unique_code} (pay the exact amount)`,
        `Termasuk kode unik +${order.unique_code} (bayar sesuai nominal tepat)`,
      ),
      width / 2,
      826,
    );
  }

  // Garis pemisah & footer order.
  ctx.strokeStyle = '#DDD6C7';
  ctx.lineWidth = 2;
  ctx.beginPath();
  ctx.moveTo(64, 858);
  ctx.lineTo(width - 64, 858);
  ctx.stroke();

  ctx.fillStyle = '#554E42';
  ctx.font = '600 17px ui-monospace, SFMono-Regular, monospace';
  ctx.fillText(`Order: ${order.id}`, width / 2, 892);

  const expMs =
    order.instrument_expires_at && order.instrument_expires_at > 0
      ? order.instrument_expires_at
      : order.invoice_expires_at ?? 0;
  if (expMs > 0) {
    ctx.fillStyle = '#756C5E';
    ctx.font = '500 16px system-ui, -apple-system, sans-serif';
    ctx.fillText(
      tr(
        `Time limit: ${fmtDateTime(Math.floor(expMs / 1000))}`,
        `Batas waktu: ${fmtDateTime(Math.floor(expMs / 1000))}`,
      ),
      width / 2,
      922,
    );
  }

  const dataUrl = canvas.toDataURL('image/png');
  const a = document.createElement('a');
  a.href = dataUrl;
  a.download = `banksal-qris-${order.id}.png`;
  document.body.appendChild(a);
  a.click();
  a.remove();
}
