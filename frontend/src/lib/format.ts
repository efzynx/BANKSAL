// Pemformatan angka, ukuran berkas, durasi audio, dan spesifikasi lossless ala id-ID.

export function rp(value: number): string {
  const n = Math.trunc(value);
  const neg = n < 0;
  const digits = Math.abs(n).toString();
  let out = '';
  for (let i = 0; i < digits.length; i++) {
    if (i > 0 && (digits.length - i) % 3 === 0) out += '.';
    out += digits[i];
  }
  return neg ? `-${out}` : out;
}

export function rk(n: number): string {
  if (n < 1000) return rp(n);
  return `${(n / 1000).toFixed(1)}k`;
}

export function gb(bytes: number): string {
  const val = bytes / (1024 * 1024 * 1024);
  if (Number.isInteger(val)) return String(val);
  return val.toFixed(1).replace('.', ',');
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  const str = idx === 0 ? String(Math.round(val)) : val.toFixed(val >= 100 ? 0 : 1).replace('.', ',');
  return `${str} ${units[idx]}`;
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '00:00';
  const total = Math.floor(seconds);
  const hrs = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const mm = String(mins).padStart(2, '0');
  const ss = String(secs).padStart(2, '0');
  if (hrs > 0) return `${hrs}:${mm}:${ss}`;
  return `${mm}:${ss}`;
}

export function formatAudioBadge(track: {
  codec?: string;
  bit_depth?: number;
  sample_rate?: number;
}): string {
  const codec = (track.codec || 'FLAC').toUpperCase();
  if (track.bit_depth && track.sample_rate) {
    const khz = Number.isInteger(track.sample_rate / 1000)
      ? `${track.sample_rate / 1000}`
      : (track.sample_rate / 1000).toFixed(1);
    return `${track.bit_depth}/${khz}`;
  }
  return codec;
}

export function formatAudioSpecs(track: {
  codec?: string;
  bit_depth?: number;
  sample_rate?: number;
  bitrate?: number;
}): string {
  const parts: string[] = [(track.codec || 'FLAC').toUpperCase()];
  if (track.bit_depth && track.sample_rate) {
    const khz = Number.isInteger(track.sample_rate / 1000)
      ? `${track.sample_rate / 1000}`
      : (track.sample_rate / 1000).toFixed(1);
    parts.push(`${track.bit_depth}-BIT / ${khz} KHZ`);
  } else if (track.sample_rate) {
    parts.push(`${(track.sample_rate / 1000).toFixed(1)} KHZ`);
  }
  if (track.bitrate && track.bitrate > 0) {
    const kbps = track.bitrate > 10000 ? Math.round(track.bitrate / 1000) : Math.round(track.bitrate);
    parts.push(`${rp(kbps)} KBPS`);
  }
  return parts.join(' · ');
}

export function pct(part: number, whole: number): number {
  if (whole <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((part * 100) / whole)));
}
