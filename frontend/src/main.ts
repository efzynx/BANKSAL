import { mount } from 'svelte';
import './styles/app.css';
import './styles/player.css';
import { initTheme } from './lib/theme.svelte';
import { initAppLang } from './lib/i18n.svelte';
import App from './App.svelte';

initTheme();
initAppLang();

if (
  import.meta.env.PROD &&
  typeof navigator !== 'undefined' &&
  'serviceWorker' in navigator
) {
  window.addEventListener('load', () => {
    void navigator.serviceWorker.register('/sw.js').catch(() => {});
  });
}

const target = document.getElementById('app');
if (!target) {
  throw new Error('Elemen #app tidak ditemukan');
}

mount(App, { target });
