import { describe, expect, it } from 'vitest';
import { isSafeNext } from './router.svelte';

describe('isSafeNext', () => {
  it('accepts internal app paths with query strings', () => {
    expect(isSafeNext('/app/player')).toBe(true);
    expect(isSafeNext('/app/player?track=abc')).toBe(true);
    expect(isSafeNext('/app/paket')).toBe(true);
  });

  it('rejects external URLs, protocol-relative paths, backslashes, and auth loops', () => {
    expect(isSafeNext('https://evil.example/app/player')).toBe(false);
    expect(isSafeNext('//evil.example/app/player')).toBe(false);
    expect(isSafeNext('/\\evil.example')).toBe(false);
    expect(isSafeNext('/masuk', '/masuk')).toBe(false);
    expect(isSafeNext('/masuk?next=/app/player', '/masuk')).toBe(false);
    expect(isSafeNext('/daftar?add=1', '/daftar')).toBe(false);
    expect(isSafeNext('')).toBe(false);
  });
});
