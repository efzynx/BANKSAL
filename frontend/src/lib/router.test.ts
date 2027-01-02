import { describe, expect, it } from 'vitest';
import { isSafeNext, LEGACY_APP_REDIRECTS, normalizeAppNext } from './router.svelte';

describe('isSafeNext', () => {
  it('accepts internal app paths with query strings', () => {
    expect(isSafeNext('/app/player')).toBe(true);
    expect(isSafeNext('/app/player?track=abc')).toBe(true);
    expect(isSafeNext('/app/plans')).toBe(true);
  });

  it('rejects external URLs, protocol-relative paths, backslashes, and auth loops', () => {
    expect(isSafeNext('https://evil.example/app/player')).toBe(false);
    expect(isSafeNext('//evil.example/app/player')).toBe(false);
    expect(isSafeNext('/\\evil.example')).toBe(false);
    expect(isSafeNext('/login', '/login')).toBe(false);
    expect(isSafeNext('/login?next=/app/player', '/login')).toBe(false);
    expect(isSafeNext('/register?add=1', '/register')).toBe(false);
    expect(isSafeNext('/masuk', '/masuk')).toBe(false);
    expect(isSafeNext('/daftar?add=1', '/daftar')).toBe(false);
    expect(isSafeNext('')).toBe(false);
  });
});

describe('LEGACY_APP_REDIRECTS', () => {
  it('maps every legacy Indonesian route to its canonical English route', () => {
    expect(LEGACY_APP_REDIRECTS['/masuk']).toBe('/login');
    expect(LEGACY_APP_REDIRECTS['/daftar']).toBe('/register');
    expect(LEGACY_APP_REDIRECTS['/app/koleksi']).toBe('/app/collections');
    expect(LEGACY_APP_REDIRECTS['/app/paket']).toBe('/app/plans');
    expect(LEGACY_APP_REDIRECTS['/app/saya']).toBe('/app/profile');
    expect(LEGACY_APP_REDIRECTS['/app/saya/profil']).toBe('/app/profile/account');
    expect(LEGACY_APP_REDIRECTS['/app/saya/key']).toBe('/app/profile/keys');
    expect(LEGACY_APP_REDIRECTS['/app/saya/pengaturan']).toBe('/app/settings');
    expect(LEGACY_APP_REDIRECTS['/app/admin/pengguna']).toBe('/app/admin/users');
    expect(LEGACY_APP_REDIRECTS['/app/admin/pengaturan']).toBe('/app/admin/settings');
  });
});

describe('normalizeAppNext', () => {
  it('maps legacy app paths to canonical English /app/* paths while preserving query strings and hashes', () => {
    expect(normalizeAppNext('/player?track=abc')).toBe('/app/player?track=abc');
    expect(normalizeAppNext('/saya')).toBe('/app/profile');
    expect(normalizeAppNext('/app/saya')).toBe('/app/profile');
    expect(normalizeAppNext('/app/saya/key')).toBe('/app/profile/keys');
    expect(normalizeAppNext('/app/koleksi?tab=favorites')).toBe('/app/collections?tab=favorites');
    expect(normalizeAppNext('/app/paket')).toBe('/app/plans');
    expect(normalizeAppNext('/app/admin/pengguna')).toBe('/app/admin/users');
    expect(normalizeAppNext('/app/admin/pengaturan')).toBe('/app/admin/settings');
    expect(normalizeAppNext('/admin/storage?tab=1#jobs')).toBe('/app/admin/storage?tab=1#jobs');
    expect(normalizeAppNext('/app')).toBe('/app/player');
    expect(normalizeAppNext('/app/vault')).toBe('/app/vault');
  });

  it('rejects non-app, auth, and external destinations', () => {
    expect(normalizeAppNext('/')).toBeNull();
    expect(normalizeAppNext('/pricing')).toBeNull();
    expect(normalizeAppNext('/login')).toBeNull();
    expect(normalizeAppNext('/register?add=1')).toBeNull();
    expect(normalizeAppNext('/masuk')).toBeNull();
    expect(normalizeAppNext('/daftar?add=1')).toBeNull();
    expect(normalizeAppNext('https://evil.example/app/player')).toBeNull();
    expect(normalizeAppNext('//evil.example/app/player')).toBeNull();
    expect(normalizeAppNext('')).toBeNull();
  });
});
