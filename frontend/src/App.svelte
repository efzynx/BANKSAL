<script lang="ts">
  import { onMount } from 'svelte';
  import ToastHost from './components/ToastHost.svelte';
  import Alert from './components/Alert.svelte';
  import AppShell from './components/AppShell.svelte';
  import PlayerBar from './components/PlayerBar.svelte';
  import NowPlayingOverlay from './components/NowPlayingOverlay.svelte';
  import LyricsSheet from './components/LyricsSheet.svelte';
  import QueueDrawer from './components/QueueDrawer.svelte';
  import LoginPage from './pages/LoginPage.svelte';
  import RegisterPage from './pages/RegisterPage.svelte';
  import PlayerPage from './pages/PlayerPage.svelte';
  import NowPlayingPage from './pages/NowPlayingPage.svelte';
  import CollectionsPage from './pages/CollectionsPage.svelte';
  import VaultPage from './pages/VaultPage.svelte';
  import OfflinePage from './pages/OfflinePage.svelte';
  import PricingPage from './pages/PricingPage.svelte';
  import UserDashboardPage from './pages/UserDashboardPage.svelte';
  import SayaPage from './pages/SayaPage.svelte';
  import SayaKeysPage from './pages/SayaKeysPage.svelte';
  import UserSettingsPage from './pages/UserSettingsPage.svelte';
  import AdminDashboardPage from './pages/AdminDashboardPage.svelte';
  import AdminKeysPage from './pages/AdminKeysPage.svelte';
  import AdminUsersPage from './pages/AdminUsersPage.svelte';
  import AdminSettingsPage from './pages/AdminSettingsPage.svelte';
  import AdminStoragePage from './pages/AdminStoragePage.svelte';
  import {
    session,
    loadSession,
    initSessionApi,
    isOwner,
    dashboardPath,
  } from './lib/session.svelte';
  import { resumeStorageJob, resetStorageJobStore } from './lib/storageJob.svelte';
  import { resetStorageUploadStore } from './lib/storageUpload.svelte';
  import { resetPlayer } from './lib/player.svelte';
  import { router, startRouter, navigate, normalizeAppNext } from './lib/router.svelte';
  import { showToast } from './lib/toast.svelte';
  import { tr } from './lib/i18n.svelte';

  const PAGE_TITLES: Record<string, [string, string]> = {
    '/masuk': ['Sign In · BANKSAL', 'Masuk · BANKSAL'],
    '/daftar': ['Create Account · BANKSAL', 'Daftar · BANKSAL'],
    '/app': ['Lossless Library · BANKSAL', 'Pustaka Lossless · BANKSAL'],
    '/app/player': ['Lossless Library · BANKSAL', 'Pustaka Lossless · BANKSAL'],
    '/app/now': ['Now Playing · BANKSAL', 'Now Playing · BANKSAL'],
    '/app/koleksi': ['Collections · BANKSAL', 'Koleksi Pribadi · BANKSAL'],
    '/app/vault': ['Personal Vault & BYO R2 · BANKSAL', 'Vault Pribadi & BYO R2 · BANKSAL'],
    '/app/offline': ['Offline PWA Library · BANKSAL', 'Pustaka Offline PWA · BANKSAL'],
    '/app/paket': ['Plans & Support · BANKSAL', 'Paket & Donasi · BANKSAL'],
    '/app/saya': ['Dashboard · BANKSAL', 'Dashboard · BANKSAL'],
    '/app/saya/profil': ['Profile & Security · BANKSAL', 'Profil & Keamanan · BANKSAL'],
    '/app/saya/key': ['BitChord Addon Keys · BANKSAL', 'API Key Addon BitChord · BANKSAL'],
    '/app/saya/pengaturan': ['Settings · BANKSAL', 'Pengaturan · BANKSAL'],
    '/app/admin': ['Admin Overview · BANKSAL', 'Ringkasan Admin · BANKSAL'],
    '/app/admin/key': ['API Keys · BANKSAL', 'API Key · BANKSAL'],
    '/app/admin/pengguna': ['Users · BANKSAL', 'Pengguna · BANKSAL'],
    '/app/admin/pengaturan': ['Settings · BANKSAL', 'Pengaturan · BANKSAL'],
    '/app/admin/storage': ['Storage · BANKSAL', 'Penyimpanan · BANKSAL'],
  };

  onMount(() => {
    startRouter();
    initSessionApi(() => {
      resetStorageJobStore();
      resetStorageUploadStore();
      resetPlayer();
      showToast(tr('Your session has expired. Please sign in again to continue.', 'Sesi berakhir. Silakan masuk kembali untuk melanjutkan.'), 'warning');
      navigate('/masuk', { replace: true });
    });
    void loadSession().then((ok) => {
      if (ok && isOwner()) {
        void resumeStorageJob();
      }
    });
  });

  let isAddAccountRoute = $derived.by(() => {
    const sp = new URLSearchParams(router.search);
    return sp.get('add') === '1' && (router.pathname === '/masuk' || router.pathname === '/daftar');
  });

  // Sinkronkan judul dokumen & redirect guard sesi/peran.
  $effect(() => {
    const path = router.pathname;
    const titlePair = PAGE_TITLES[path];
    document.title = titlePair ? tr(titlePair[0], titlePair[1]) : 'BANKSAL';

    if (session.loading) return;

    if (path === '/app') {
      navigate(dashboardPath(), { replace: true });
      return;
    }

    if (!session.authenticated) {
      if (path !== '/masuk' && path !== '/daftar' && path !== '/app/paket') {
        const intended = `${path}${router.search || ''}`;
        navigate(`/masuk?next=${encodeURIComponent(intended)}`, { replace: true });
      }
      return;
    }

    if ((path === '/masuk' || path === '/daftar') && !isAddAccountRoute) {
      const sp = new URLSearchParams(router.search);
      const safeNext = normalizeAppNext(sp.get('next')) ?? dashboardPath();
      const target =
        !isOwner() && (safeNext === '/app/admin' || safeNext.startsWith('/app/admin/'))
          ? dashboardPath()
          : safeNext;
      navigate(target, { replace: true });
    }
  });

  let path = $derived(router.pathname);
  let adminRoute = $derived(path === '/app/admin' || path.startsWith('/app/admin/'));
</script>

{#if session.loading}
  <main class="auth" id="main">
    <div class="loading-shell">{tr('Checking session...', 'Memeriksa sesi...')}</div>
  </main>
{:else if path === '/app/paket'}
  {#key session.user?.id ?? 0}
    <PricingPage />
  {/key}
{:else if !session.authenticated || path === '/masuk' || path === '/daftar'}
  {#if path === '/daftar' && session.server.registration_open === true}
    <RegisterPage addAccountMode={isAddAccountRoute && session.authenticated} />
  {:else if path === '/daftar'}
    <LoginPage closedRegistrationNotice={true} addAccountMode={isAddAccountRoute && session.authenticated} />
  {:else}
    <LoginPage addAccountMode={isAddAccountRoute && session.authenticated} />
  {/if}
{:else}
  {#key session.user?.id ?? 0}
    {#if adminRoute && !isOwner()}
      <AppShell nav="player" active="player">
        <div class="page-head">
          <div class="page-head__text">
            <h1 class="t-display-lg">{tr('Access denied', 'Akses ditolak')}</h1>
            <p class="t-body-lg muted">{tr('This page is restricted to server operators.', 'Halaman ini hanya tersedia untuk operator.')}</p>
          </div>
          <button type="button" class="btn btn--secondary" onclick={() => navigate('/app/player')}>
            {tr('Back to player', 'Kembali ke pemutar')}
          </button>
        </div>
        <Alert kind="error" text={tr('This page is restricted to server operators.', 'Halaman ini hanya tersedia untuk operator.')} />
      </AppShell>
    {:else if path === '/app/player'}
      <PlayerPage />
    {:else if path === '/app/now'}
      <NowPlayingPage />
    {:else if path === '/app/koleksi'}
      <CollectionsPage />
    {:else if path === '/app/vault'}
      <VaultPage />
    {:else if path === '/app/offline'}
      <OfflinePage />
    {:else if path === '/app/saya'}
      <UserDashboardPage />
    {:else if path === '/app/saya/profil'}
      <SayaPage />
    {:else if path === '/app/saya/key'}
      <SayaKeysPage />
    {:else if path === '/app/saya/pengaturan'}
      <UserSettingsPage />
    {:else if path === '/app/admin'}
      <AdminDashboardPage />
    {:else if path === '/app/admin/key'}
      <AdminKeysPage />
    {:else if path === '/app/admin/pengguna'}
      <AdminUsersPage />
    {:else if path === '/app/admin/pengaturan'}
      <AdminSettingsPage />
    {:else if path === '/app/admin/storage'}
      <AdminStoragePage />
    {:else}
      <AppShell nav="player" active="player">
        <div class="page-head">
          <div class="page-head__text">
            <h1 class="t-display-lg">{tr('Page not found', 'Halaman tidak ditemukan')}</h1>
            <p class="t-body-lg muted">{tr('This route does not exist in BANKSAL.', 'Alamat ini bukan bagian dari BANKSAL.')}</p>
          </div>
          <button type="button" class="btn btn--secondary" onclick={() => navigate('/app/player')}>
            {tr('Back to player', 'Kembali ke pemutar')}
          </button>
        </div>
      </AppShell>
    {/if}
  {/key}
{/if}

{#if session.authenticated && path !== '/masuk' && path !== '/daftar'}
  {#key session.user?.id ?? 0}
    {#if path !== '/app/now'}
      <PlayerBar />
    {/if}
    <NowPlayingOverlay />
    <LyricsSheet />
    <QueueDrawer />
  {/key}
{/if}

<ToastHost />
