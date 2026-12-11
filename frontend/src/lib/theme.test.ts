import { describe, it, expect, beforeEach } from 'vitest';
import { initTheme, setThemePreference, toggleTheme, themeState } from './theme.svelte';

describe('theme dual-mode (dark-mode-toggle)', () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.head.innerHTML = '<meta name="color-scheme" content="light dark" /><meta name="theme-color" content="#0c0c0e" />';
    document.documentElement.removeAttribute('data-theme');
  });

  it('mempertahankan meta color-scheme dan mendukung toggle 2-status & 3-status', () => {
    initTheme();
    const meta = () => document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')?.content;

    expect(meta()).toBe('light dark');
    expect(themeState.preference).toBe('system');

    setThemePreference('light');
    expect(meta()).toBe('light');
    expect(themeState.resolved).toBe('light');
    expect(window.localStorage.getItem('color-scheme')).toBe('light');

    // Toggle dari light kembali ke dark (jika system default jsdom = dark, localStorage dibersihkan)
    toggleTheme();
    expect(themeState.resolved).toBe('dark');
    expect(meta()).toBe('light dark');
    expect(window.localStorage.getItem('color-scheme')).toBeNull();
  });
});
