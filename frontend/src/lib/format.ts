// Pemformatan angka/persen ala id-ID yang seragam dengan console/view.go.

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

export function pct(part: number, whole: number): number {
  if (whole <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((part * 100) / whole)));
}
