<script lang="ts">
  import { tick } from 'svelte';
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import BrandLogo from './BrandLogo.svelte';
  import AccountPopover from './AccountPopover.svelte';
  import LangSwitcher from './LangSwitcher.svelte';
  import AnnouncementsHost from './AnnouncementsHost.svelte';
  import WelcomeGuide from './WelcomeGuide.svelte';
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
  import { tr } from '../lib/i18n.svelte';

  export type ShellNav = 'player' | 'saya' | 'admin';
  export type ShellActive =
    | 'player'
    | 'now'
    | 'koleksi'
    | 'vault'
    | 'offline'
    | 'paket'
    | 'saya'
    | 'saya_profil'
    | 'saya_key'
    | 'saya_pengaturan'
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
  let dockMoreOpen = $state(false);
  let openGuideTick = $state(0);
  let moreBtnEl = $state<HTMLButtonElement | null>(null);
  let moreSheetEl = $state<HTMLDivElement | null>(null);

  function closeDockMore(restoreFocus = false) {
    if (!dockMoreOpen) return;
    dockMoreOpen = false;
    if (restoreFocus) {
      queueMicrotask(() => moreBtnEl?.focus());
    }
  }

  async function toggleDockMore() {
    if (dockMoreOpen) {
      closeDockMore(true);
      return;
    }
    dockMoreOpen = true;
    await tick();
    moreSheetEl?.querySelector<HTMLAnchorElement>('a')?.focus();
  }

  let owner = $derived(isOwner());
  let runningJob = $derived(storageJob.active?.status === 'running' ? storageJob.active : null);
  let uploadProg = $derived(storageUpload.running ? storageUploadProgress() : null);
  let offlineCount = $derived(Object.keys(offlineState.items).length);
  let accountCount = $derived(session.accounts.length);
  let dockMoreActive = $derived(
    active === 'offline' ||
      active === 'paket' ||
      active === 'saya' ||
      active === 'saya_pengaturan' ||
      nav === 'admin',
  );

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
    dockMoreOpen = false;
  });

  $effect(() => {
    if (!dockMoreOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        closeDockMore(true);
      }
    };
    const mq = typeof window.matchMedia === 'function' ? window.matchMedia('(min-width: 900px)') : null;
    const onMq = (e: MediaQueryListEvent) => {
      if (e.matches) closeDockMore(false);
    };
    window.addEventListener('keydown', onKey);
    mq?.addEventListener('change', onMq);
    return () => {
      window.removeEventListener('keydown', onKey);
      mq?.removeEventListener('change', onMq);
    };
  });
</script>

<a class="skip-link" href="#main">{tr('Skip to content', 'Lewati ke konten')}</a>

<div class="spatial-app">
  <!-- Desktop Spatial Icon Rail (74px) -->
  <aside class="spatial-rail" aria-label={tr('Primary navigation', 'Navigasi utama')}>
    <a
      class="rail-brand"
      href="/app/player"
      title="BANKSAL · Private Music Library"
      aria-label={tr('BANKSAL, go to player', 'BANKSAL, ke beranda pemutar')}
      onclick={(e) => linkClick(e, '/app/player')}
    >
      <BrandLogo size={42} />
    </a>

    <nav class="rail-nav" aria-label={tr('Main menu', 'Menu utama')}>
      <a
        class="rail-btn"
        href="/app/player"
        title={tr('Browse Library', 'Jelajah Pustaka')}
        aria-label={tr('Browse Library', 'Jelajah Pustaka')}
        aria-current={active === 'player' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/player')}
      >
        <span class="rail-btn__icon">
          <Icon name="library_music" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">{tr('Browse', 'Jelajah')}</span>
      </a>
      <a
        class="rail-btn"
        href="/app/collections"
        title={tr('Playlists, Favorites & History', 'Playlist, Favorit & Riwayat')}
        aria-label={tr('Playlists, Favorites & History', 'Playlist, Favorit & Riwayat')}
        aria-current={active === 'koleksi' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/collections')}
      >
        <span class="rail-btn__icon">
          <Icon name="queue_music" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">{tr('Collections', 'Koleksi')}</span>
      </a>
      <a
        class="rail-btn"
        href="/app/vault"
        title={tr('Personal Vault, BYO R2 & OpenSubsonic', 'Vault Pribadi, BYO R2 & OpenSubsonic')}
        aria-label={tr('Personal Vault & BYO R2', 'Vault Pribadi & BYO R2')}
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
        title={tr('Offline PWA Library', 'Pustaka Offline PWA')}
        aria-label={tr('Offline PWA Library', 'Pustaka Offline PWA')}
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
        href="/app/plans"
        title={tr('Plans & Support', 'Paket & Donasi')}
        aria-label={tr('Plans & Support', 'Paket & Donasi')}
        aria-current={active === 'paket' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/plans')}
      >
        <span class="rail-btn__icon">
          <Icon name="verified_user" size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">{tr('Plans', 'Paket')}</span>
      </a>
      <a
        class="rail-btn"
        href="/app/profile"
        title={tr('Dashboard', 'Dashboard')}
        aria-label={tr('Dashboard', 'Dashboard')}
        aria-current={active === 'saya' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/profile')}
      >
        <span class="rail-btn__icon">
          <Icon name="monitoring" filled={active === 'saya'} size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">{tr('Dashboard', 'Dashboard')}</span>
      </a>
      <a
        class="rail-btn"
        href="/app/settings"
        title={tr('Settings', 'Pengaturan')}
        aria-label={tr('Settings', 'Pengaturan')}
        aria-current={active === 'saya_pengaturan' ? 'page' : undefined}
        onclick={(e) => linkClick(e, '/app/settings')}
      >
        <span class="rail-btn__icon">
          <Icon name="tune" filled={active === 'saya_pengaturan'} size={20} />
        </span>
        <span class="rail-btn__label" aria-hidden="true">{tr('Settings', 'Pengaturan')}</span>
      </a>

      {#if owner}
        <span class="rail-sep" aria-hidden="true"></span>
        <a
          class="rail-btn"
          href="/app/admin"
          title={tr('Admin Console', 'Panel Admin')}
          aria-label={tr('Admin Console', 'Panel Admin')}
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
        title={tr(`Vault quota used ${quotaPct}%`, `Kuota Vault terpakai ${quotaPct}%`)}
        aria-label={tr(`Vault quota used ${quotaPct}%`, `Kuota Vault terpakai ${quotaPct}%`)}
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

      <LangSwitcher compact />

      <button
        type="button"
        class="rail-btn"
        title={themeState.resolved === 'dark'
          ? tr('Switch to Light Retro Sage theme', 'Beralih ke tema Terang Retro Sage')
          : tr('Switch to Dark Hi-Fi theme', 'Beralih ke tema Gelap Hi-Fi')}
        aria-label={themeState.resolved === 'dark'
          ? tr('Switch to light theme', 'Beralih ke tema terang')
          : tr('Switch to dark theme', 'Beralih ke tema gelap')}
        onclick={toggleTheme}
      >
        <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={19} />
      </button>

      {#if session.user}
        <button
          type="button"
          class="rail-btn rail-acct-trigger"
          class:rail-btn--active={active === 'saya_profil' || active === 'saya_key' || accountMenuOpen}
          title={tr(
            `Account ${session.user.display || session.user.username}${accountCount > 1 ? ` (${accountCount} accounts)` : ''}`,
            `Akun ${session.user.display || session.user.username}${accountCount > 1 ? ` (${accountCount} akun)` : ''}`,
          )}
          aria-label={tr('Account menu and switch account', 'Menu akun dan beralih akun')}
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
        aria-label={tr('BANKSAL, go to player', 'BANKSAL, ke pemutar')}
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
            <span>{tr('Upload', 'Unggah')} {uploadProg.percent}% ({uploadProg.done}/{uploadProg.total})</span>
          </a>
        {/if}
        {#if owner && runningJob && active !== 'storage'}
          <a
            class="pill pill--job"
            href="/app/admin/storage"
            onclick={(e) => linkClick(e, '/app/admin/storage')}
          >
            <span>
              {runningJob.kind === 'organize' ? 'Auto-sync' : tr('Index', 'Indeks')} {runningJob.percent ?? 0}% ({runningJob.done}/{runningJob.total})
            </span>
          </a>
        {/if}

        {#if session.user}
          <button
            type="button"
            class="pill spatial-topbar__icon-btn"
            title={tr('Page guide', 'Panduan halaman')}
            aria-label={tr('Page guide', 'Panduan halaman')}
            onclick={() => (openGuideTick += 1)}
          >
            <Icon name="help" size={16} />
          </button>
          <AnnouncementsHost />
        {/if}

        <div class="spatial-topbar__mobile-only">
          <LangSwitcher />
        </div>

        <button
          type="button"
          class="pill spatial-topbar__icon-btn spatial-topbar__mobile-only"
          title={themeState.resolved === 'dark'
            ? tr('Switch to light theme', 'Beralih ke tema terang')
            : tr('Switch to dark theme', 'Beralih ke tema gelap')}
          aria-label={themeState.resolved === 'dark'
            ? tr('Switch to light theme', 'Ganti ke tema terang')
            : tr('Switch to dark theme', 'Ganti ke tema gelap')}
          onclick={toggleTheme}
        >
          <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={16} />
        </button>

        {#if session.user}
          <button
            type="button"
            class="pill spatial-topbar__icon-btn spatial-topbar__mobile-only rail-acct-trigger"
            title={tr('Account menu & switch account', 'Menu akun & beralih akun')}
            aria-label={tr('Account menu and switch account', 'Menu akun dan beralih akun')}
            aria-haspopup="menu"
            aria-expanded={accountMenuOpen && accountMenuPlacement === 'topbar'}
            onclick={() => toggleAccountMenu('topbar')}
          >
            {#if session.user.avatar_url}
              <img class="rail-avatar rail-avatar--sm" src={apiAssetUrl(session.user.avatar_url)} alt={tr('Profile avatar', 'Avatar profil')} />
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

<!-- Mobile Physical Keycap Dock (< 900px): 3 primary + More menu -->
{#if dockMoreOpen}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="dock-more-backdrop" onclick={() => closeDockMore(true)} onkeydown={() => {}}></div>
  <div bind:this={moreSheetEl} class="dock-more-sheet" role="dialog" aria-label={tr('More navigation', 'Navigasi lainnya')}>
    <a
      class="dock-more-item"
      href="/app/offline"
      aria-current={active === 'offline' ? 'page' : undefined}
      onclick={(e) => {
        dockMoreOpen = false;
        linkClick(e, '/app/offline');
      }}
    >
      <Icon name="offline_pin" size={18} />
      <span>Offline</span>
    </a>
    <a
      class="dock-more-item"
      href="/app/plans"
      aria-current={active === 'paket' ? 'page' : undefined}
      onclick={(e) => {
        dockMoreOpen = false;
        linkClick(e, '/app/plans');
      }}
    >
      <Icon name="verified_user" size={18} />
      <span>{tr('Plans', 'Paket')}</span>
    </a>
    <a
      class="dock-more-item"
      href="/app/profile"
      aria-current={active === 'saya' ? 'page' : undefined}
      onclick={(e) => {
        dockMoreOpen = false;
        linkClick(e, '/app/profile');
      }}
    >
      <Icon name="monitoring" filled={active === 'saya'} size={18} />
      <span>{tr('Dashboard', 'Dashboard')}</span>
    </a>
    <a
      class="dock-more-item"
      href="/app/settings"
      aria-current={active === 'saya_pengaturan' ? 'page' : undefined}
      onclick={(e) => {
        dockMoreOpen = false;
        linkClick(e, '/app/settings');
      }}
    >
      <Icon name="tune" filled={active === 'saya_pengaturan'} size={18} />
      <span>{tr('Settings', 'Pengaturan')}</span>
    </a>
    {#if owner}
      <a
        class="dock-more-item"
        href="/app/admin"
        aria-current={nav === 'admin' ? 'page' : undefined}
        onclick={(e) => {
          dockMoreOpen = false;
          linkClick(e, '/app/admin');
        }}
      >
        <Icon name="admin_panel_settings" size={18} />
        <span>Admin</span>
      </a>
    {/if}
  </div>
{/if}

<nav class="keycap-dock" aria-label={tr('Bottom navigation', 'Navigasi bawah')}>
  <a
    class="keycap-btn"
    href="/app/player"
    title={tr('Browse', 'Jelajah')}
    aria-label={tr('Browse', 'Jelajah')}
    aria-current={active === 'player' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/player')}
  >
    <Icon name="library_music" size={19} />
    <span>{tr('Browse', 'Jelajah')}</span>
  </a>
  <a
    class="keycap-btn"
    href="/app/collections"
    title={tr('Collections', 'Koleksi')}
    aria-label={tr('Collections', 'Koleksi')}
    aria-current={active === 'koleksi' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/collections')}
  >
    <Icon name="queue_music" size={19} />
    <span>{tr('Collections', 'Koleksi')}</span>
  </a>
  <a
    class="keycap-btn"
    href="/app/vault"
    title="Vault"
    aria-label="Vault"
    aria-current={active === 'vault' ? 'page' : undefined}
    onclick={(e) => linkClick(e, '/app/vault')}
  >
    <Icon name="cloud" size={19} />
    <span>Vault</span>
  </a>
  <button
    bind:this={moreBtnEl}
    type="button"
    class="keycap-btn"
    class:is-active={dockMoreActive || dockMoreOpen}
    title={tr('More', 'Lainnya')}
    aria-label={tr('More menu', 'Menu lainnya')}
    aria-expanded={dockMoreOpen}
    aria-haspopup="dialog"
    onclick={() => void toggleDockMore()}
  >
    <Icon name="more_vert" size={19} />
    <span>{tr('More', 'Lainnya')}</span>
  </button>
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

{#if session.user}
  <WelcomeGuide pageKey={active} {openGuideTick} />
{/if}
