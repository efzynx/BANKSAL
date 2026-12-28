import jsQR from 'jsqr';
import { tr } from './i18n.svelte';

/**
 * Decode payload QRIS dari berkas gambar (PNG/JPG/WebP) langsung di browser.
 * Mencoba resolusi standar lalu fallback upscaled/grayscale agar foto atau
 * screenshot QRIS dengan kontras rendah tetap mudah terbaca.
 */
export async function decodeQRISImageFile(file: File): Promise<string> {
  if (!file.type.startsWith('image/')) {
    throw new Error(tr('Choose an image file (PNG, JPG, or WebP).', 'Pilih file gambar (PNG, JPG, atau WebP).'));
  }
  const objectUrl = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error(tr('QRIS image could not be read.', 'Gambar QRIS tidak dapat dibaca.')));
      el.src = objectUrl;
    });

    const attempts = [
      { maxDim: 1200, invert: false, contrast: false },
      { maxDim: 1800, invert: false, contrast: true },
      { maxDim: 900, invert: true, contrast: false },
    ];

    for (const att of attempts) {
      const decoded = tryDecodeAt(img, att.maxDim, att.contrast, att.invert);
      if (decoded) return decoded.trim();
    }
    throw new Error(
      tr(
        'No QR code found in the image. Make sure it is clear and uncropped, or paste the QRIS string directly.',
        'Kode QR tidak ditemukan pada gambar. Pastikan gambar jelas, tidak terpotong, atau tempel string QRIS langsung.',
      ),
    );
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
}

function tryDecodeAt(
  img: HTMLImageElement,
  maxDim: number,
  boostContrast: boolean,
  tryInvert: boolean,
): string | null {
  const natW = img.naturalWidth || img.width;
  const natH = img.naturalHeight || img.height;
  if (!natW || !natH) return null;

  const scale = Math.min(1, maxDim / Math.max(natW, natH));
  const w = Math.max(1, Math.round(natW * scale));
  const h = Math.max(1, Math.round(natH * scale));

  const canvas = document.createElement('canvas');
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  if (!ctx) return null;

  // Beri latar putih untuk PNG transparan agar finder pattern terbaca.
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, w, h);
  ctx.drawImage(img, 0, 0, w, h);

  const imageData = ctx.getImageData(0, 0, w, h);
  if (boostContrast) {
    const d = imageData.data;
    for (let i = 0; i < d.length; i += 4) {
      const lum = 0.299 * d[i] + 0.587 * d[i + 1] + 0.114 * d[i + 2];
      const v = lum < 150 ? 0 : 255;
      d[i] = v;
      d[i + 1] = v;
      d[i + 2] = v;
      d[i + 3] = 255;
    }
  }

  const res = jsQR(imageData.data, w, h, {
    inversionAttempts: tryInvert ? 'attemptBoth' : 'dontInvert',
  });
  return res?.data || null;
}
