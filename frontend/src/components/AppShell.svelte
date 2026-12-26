<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import BrandLogo from './BrandLogo.svelte';
  import AccountPopover from './AccountPopover.svelte';
  import { session, isOwner } from '../lib/session.svelte';
  import { storageJob } from '../lib/storageJob.svelte';
  import {
    storageUpload,
    storageUploadProgress,
  } from '../lib/storageUpload.svelte';
  import { themeState, toggleTheme } from '../lib/theme.svelte';
  import { offlineState } from '../lib/offline.svelte';
  import { pct } from '../lib/format';
  import { apiAssetUrl } from '../lib/api';
  import { linkClick, router } from '../lib/router.svelte';

  export type ShellNav = 'player' | 'saya' | 'admin';
  export type ShellActive =
    | 'player'
    | 'now'
    | 'koleksi'
    | 'vault'
    | 'offline'
    | 'paket'
    | 'saya'
    | 'saya_key'
    | 'ringkasan'
    | 'keys'
    | 'pengguna'
    | 'storage'
    | 'pengaturan';

  interface Props {
    nav: ShellNav;
    active: ShellActive;
    children: Snippet;
  }

  let { nav, active, children }: Props = $props();
  let accountMenuOpen = $state(false);
  let accountMenuPlacement = $state<'rail' | 'topbar'>('rail');

  let owner = $derived(isOwner());
  let runningJob = $derived(storageJob.active?.status === 'running' ? storageJob.active : null);
  let uploadProg = $derived(storageUpload.running ? storageUploadProgress() : null);
  let offlineCount = $derived(Object.keys(offlineState.items).length);
  let accountCount = $derived(session.accounts.length);

  let quotaPct = $derived(
    pct(session.user?.storage_used_bytes ?? 0, session.user?.storage_quota_bytes ?? 1),
  );
  const RING_CIRC = 2 * Math.PI * 18;
  let ringOffset = $derived(RING_CIRC - (RING_CIRC * quotaPct) / 100);

  function toggleAccountMenu(placement: 'rail' | 'topbar') {
    if (accountMenuOpen && accountMenuPlacement === placement) {
      accountMenuOpen = false;
      return;
    }
    accountMenuPlacement = placement;
    accountMenuOpen = true;
  }

  $effect(() => {
    void router.pathname;
    accountMenuOpen = false;
  });
</script>

<a class="skip-link" href="#main">Lewati ke konten</a>

<div class="spatial-app">
  <!-- Desktop Spatial Icon Rail (74px) -->
  <aside class="spatial-rail" aria-label="Navigasi utama">
    <a
      class="rail-brand"
      href="/app/player"
      title="BANKSAL · Private Music Library"
      aria-label="BANKSAL, ke beranda pemutar"
      onclick={(e) => linkClick(e, '/app/player')}
    >
      <BrandLogo size={42} />
    </a>

    <nav class="rail-nav" aria-label="Menu utama">
      <a
        class="rail-btn"
        href="/app/player"
        title="Jelajah Pustaka"
        aria-label="Jelajah Pustaka"
        aria-current={active === 'player' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/player')}
      >
        <span class="rail-btn__icon">
          <Icon name="library_music" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">Jelajah</span>
      </a>
      <a
        class="rail-btn"
        href="/app/koleksi"
        title="Playlist, Favorit & Riwayat"
        aria-label="Playlist, Favorit & Riwayat"
        aria-current={active === 'koleksi' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/koleksi')}
      >
        <span class="rail-btn__icon">
          <Icon name="queue_music" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">Koleksi</span>
      </a>
      <a
        class="rail-btn"
        href="/app/vault"
        title="Vault Pribadi, BYO R2 & OpenSubsonic"
        aria-label="Vault Pribadi & BYO R2"
        aria-current={active === 'vault' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/vault')}
      >
        <span class="rail-btn__icon">
          <Icon name="cloud" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">Vault</span>
      </a>
      <a
        class="rail-btn"
        href="/app/offline"
        title="Pustaka Offline PWA"
        aria-label="Pustaka Offline PWA"
        aria-current={active === 'offline' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/offline')}
      >
        <span class="rail-btn__icon">
          <Icon name="offline_pin" size={20} />
          {#if offlineCount > 0}
            <span class="rail-btn__badge" aria-hidden="true"></span>
          {/if}
        </span>
        <span class="rail-btn__label" aria-hidden="true">Offline</span>
      </a>
      <a
        class="rail-btn"
        href="/app/paket"
        title="Paket & Donasi"
        aria-label="Paket & Donasi"
        aria-current={active === 'paket' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/paket')}
      >
        <span class="rail-btn__icon">
          <Icon name="verified_user" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">Paket</span>
      </a>

      {#if owner}
        <span class="rail-sep" aria-hidden="true"></span>
        <a
          class="rail-btn"
          href="/app/admin"
          title="Panel Admin"
          aria-label="Panel Admin"
          aria-current={nav === 'admin' ? 'page' : undefined}
          onclick={(e) => linkClick(e, '/app/admin')}
        >
          <span class="rail-btn__icon">
            <Icon name="admin_panel_settings" filled={nav === 'admin'} size={20} />
          </span>
          <span class="rail-btn__label" aria-hidden="true">Admin</span>
        </a>
      {/if}
    </nav>

    <div class="rail-foot">
      <a
        href="/app/vault"
        class="quota-ring"
        title={`Kuota Vault terpakai ${quotaPct}%`}
        aria-label={`Kuota Vault terpakai ${quotaPct}%`}
        onclick={(e) => linkClick(e, '/app/vault')}
      >
        <svg viewBox="0 0 42 42" width="42" height="42" aria-hidden="true">
          <circle class="quota-ring__track" cx="21" cy="21" r="18" />
          <circle
            class="quota-ring__fill"
            cx="21"
            cy="21"
            r="18"
            stroke-dasharray={RING_CIRC}
            stroke-dashoffset={ringOffset}
          />
        </svg>
        <span>{quotaPct}%</span>
      </a>

      <button
        type="button"
        class="rail-btn"
        title={themeState.resolved === 'dark' ? 'Beralih ke tema Terang Retro Sage' : 'Beralih ke tema Gelap Hi-Fi'}
        aria-label={themeState.resolved === 'dark' ? 'Beralih ke tema terang' : 'Beralih ke tema gelap'}
        onclick={toggleTheme}
      >
        <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={19} />
      </button>

      {#if session.user}
        <button
          type="button"
          class="rail-btn rail-acct-trigger"
          class:rail-btn--active={active === 'saya' || accountMenuOpen}
          title={`Akun ${session.user.display || session.user.username}${accountCount > 1 ? ` (${accountCount} akun)` : ''}`}
          aria-label="Menu akun dan beralih akun"
          aria-haspopup="menu"
          aria-expanded={accountMenuOpen && accountMenuPlacement === 'rail'}
          onclick={() => toggleAccountMenu('rail')}
        >
          {#if session.user.avatar_url}
            <img class="rail-avatar" src={apiAssetUrl(session.user.avatar_url)} alt={`Avatar ${session.user.display || session.user.username}`} />
          {:else}
            <Icon name="person" size={18} />
          {/if}
          {#if accountCount > 1}
            <span class="rail-acct-count" aria-hidden="true">{accountCount}</span>
          {/if}
        </button>
      {/if}
    </div>
  </aside>

  <div class="spatial-main">
    <header class="spatial-topbar">
      <a
        class="spatial-topbar__brand"
        href="/app/player"
        aria-label="BANKSAL, ke pemutar"
        onclick={(e) => linkClick(e, '/app/player')}
      >
        <span class="brand__mark"><BrandLogo size={28} /></span>
        <span>BANKSAL</span>
      </a>

      <div class="spatial-topbar__actions">
        {#if owner && uploadProg && active !== 'storage'}
          <a
            class="pill pill--job"
            href="/app/admin/storage"
            onclick={(e) => linkClick(e, '/app/admin/storage')}
          >
            <span>Unggah {uploadProg.percent}% ({uploadProg.done}/{uploadProg.total})</span>
          </a>
        {/if}
        {#if owner && runningJob && active !== 'storage'}
          <a
            class="pill pill--job"
            href="/app/admin/storage"
            onclick={(e) => linkClick(e, '/app/admin/storage')}
          >
            <span>
              {runningJob.kind === 'organize' ? 'Auto-sync' : 'Indeks'} {runningJob.percent ?? 0}% ({runningJob.done}/{runningJob.total})
            </span>
          </a>
        {/if}

        <button
          type="button"
          class="pill spatial-topbar__icon-btn spatial-topbar__mobile-only"
          title={themeState.resolved === 'dark' ? 'Beralih ke tema terang' : 'Beralih ke tema gelap'}
          aria-label={themeState.resolved === 'dark' ? 'Ganti ke tema terang' : 'Ganti ke tema gelap'}
          onclick={toggleTheme}
        >
          <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={16} />
        </button>

        <span
          class="spatial-topbar__ver spatial-topbar__mobile-only"
          title={session.healthy ? 'Server BANKSAL terhubung' : 'Server tidak terjangkau'}
        >
          v{session.server.version}
        </span>

        {#if session.user}
          <button
            type="button"
            class="pill spatial-topbar__icon-btn spatial-topbar__mobile-only rail-acct-trigger"
            title="Menu akun & beralih akun"
            aria-label="Menu akun dan beralih akun"
            aria-haspopup="menu"
            aria-expanded={accountMenuOpen && accountMenuPlacement === 'topbar'}
            onclick={() => toggleAccountMenu('topbar')}
          >
            {#if session.user.avatar_url}
              <img class="rail-avatar rail-avatar--sm" src={apiAssetUrl(session.user.avatar_url)} alt="Avatar profil" />
            {:else}
              <Icon name="person" size={16} />
            {/if}
            {#if accountCount > 1}
              <span class="rail-acct-count rail-acct-count--sm" aria-hidden="true">{accountCount}</span>
            {/if}
          </button>
        {/if}
      </div>
    </header>

    <main id="main" class="spatial-content">
      {@render children()}
    </main>
  </div>
</div>

<!-- Mobile Physical Keycap Dock (< 900px) -->
<nav class="keycap-dock" aria-label="Navigasi bawah">
  <a
    class="keycap-btn"
    href="/app/player"
    aria-current={active === 'player' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/player')}
  >
    <Icon name="library_music" size={18} />
    <span>Jelajah</span>
  </a>
  <a
    class="keycap-btn"
    href="/app/koleksi"
    aria-current={active === 'koleksi' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/koleksi')}
  >
    <Icon name="queue_music" size={18} />
    <span>Koleksi</span>
  </a>
  <a
    class="keycap-btn"
    href="/app/vault"
    aria-current={active === 'vault' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/vault')}
  >
    <Icon name="cloud" size={18} />
    <span>Vault</span>
  </a>
  <a
    class="keycap-btn"
    href="/app/offline"
    aria-current={active === 'offline' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/offline')}
  >
    <Icon name="offline_pin" size={18} />
    <span>Offline</span>
  </a>
  {#if owner}
    <a
      class="keycap-btn"
      href="/app/admin"
      aria-current={nav === 'admin' ? 'page' : undefined}
      onclick={(e) => linkClick(e, '/app/admin')}
    >
      <Icon name="admin_panel_settings" size={18} />
      <span>Admin</span>
    </a>
  {/if}
</nav>

<style>
  .rail-avatar {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    object-fit: cover;
    border: 1px solid var(--border, rgba(255, 255, 255, 0.16));
    display: block;
  }
  .rail-avatar--sm {
    width: 22px;
    height: 22px;
  }

  .rail-acct-trigger {
    position: relative;
  }

  .rail-acct-count {
    position: absolute;
    right: -2px;
    bottom: -2px;
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 999px;
    background: var(--accent);
    color: var(--on-primary);
    font-size: 9.5px;
    font-weight: 800;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 1.5px solid var(--surface);
  }

  .rail-acct-count--sm {
    min-width: 14px;
    height: 14px;
    font-size: 8.5px;
    right: -3px;
    bottom: -3px;
  }
</style>

<AccountPopover
  open={accountMenuOpen}
  placement={accountMenuPlacement}
  onClose={() => (accountMenuOpen = false)}
/>
