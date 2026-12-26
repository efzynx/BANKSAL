import { describe, expect, it } from 'vitest';
import { isSafeNext, normalizeAppNext } from './router.svelte';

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

describe('normalizeAppNext', () => {
  it('maps legacy app paths to /app/* while preserving query strings and hashes', () => {
    expect(normalizeAppNext('/player?track=abc')).toBe('/app/player?track=abc');
    expect(normalizeAppNext('/saya')).toBe('/app/saya');
    expect(normalizeAppNext('/admin/storage?tab=1#jobs')).toBe('/app/admin/storage?tab=1#jobs');
    expect(normalizeAppNext('/app')).toBe('/app/player');
    expect(normalizeAppNext('/app/vault')).toBe('/app/vault');
  });

  it('rejects non-app, auth, and external destinations', () => {
    expect(normalizeAppNext('/')).toBeNull();
    expect(normalizeAppNext('/pricing')).toBeNull();
    expect(normalizeAppNext('/masuk')).toBeNull();
    expect(normalizeAppNext('/daftar?add=1')).toBeNull();
    expect(normalizeAppNext('https://evil.example/app/player')).toBeNull();
    expect(normalizeAppNext('//evil.example/app/player')).toBeNull();
    expect(normalizeAppNext('')).toBeNull();
  });
});
