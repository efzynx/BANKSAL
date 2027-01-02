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
  import { router, startRouter, navigate, normalizeAppNext, LEGACY_APP_REDIRECTS } from './lib/router.svelte';
  import { showToast } from './lib/toast.svelte';
  import { tr } from './lib/i18n.svelte';

  const PAGE_TITLES: Record<string, [string, string]> = {
    '/login': ['Sign In · BANKSAL', 'Masuk · BANKSAL'],
    '/register': ['Create Account · BANKSAL', 'Daftar · BANKSAL'],
    '/app': ['Lossless Library · BANKSAL', 'Pustaka Lossless · BANKSAL'],
    '/app/player': ['Lossless Library · BANKSAL', 'Pustaka Lossless · BANKSAL'],
    '/app/now': ['Now Playing · BANKSAL', 'Now Playing · BANKSAL'],
    '/app/collections': ['Collections · BANKSAL', 'Koleksi Pribadi · BANKSAL'],
    '/app/vault': ['Personal Vault & BYO R2 · BANKSAL', 'Vault Pribadi & BYO R2 · BANKSAL'],
    '/app/offline': ['Offline PWA Library · BANKSAL', 'Pustaka Offline PWA · BANKSAL'],
    '/app/plans': ['Plans & Support · BANKSAL', 'Paket & Donasi · BANKSAL'],
    '/app/profile': ['Dashboard · BANKSAL', 'Dashboard · BANKSAL'],
    '/app/profile/account': ['Profile & Security · BANKSAL', 'Profil & Keamanan · BANKSAL'],
    '/app/profile/keys': ['BitChord Addon Keys · BANKSAL', 'API Key Addon BitChord · BANKSAL'],
    '/app/settings': ['Settings · BANKSAL', 'Pengaturan · BANKSAL'],
    '/app/admin': ['Admin Overview · BANKSAL', 'Ringkasan Admin · BANKSAL'],
    '/app/admin/key': ['API Keys · BANKSAL', 'API Key · BANKSAL'],
    '/app/admin/users': ['Users · BANKSAL', 'Pengguna · BANKSAL'],
    '/app/admin/settings': ['Settings · BANKSAL', 'Pengaturan · BANKSAL'],
    '/app/admin/storage': ['Storage · BANKSAL', 'Penyimpanan · BANKSAL'],
  };

  onMount(() => {
    startRouter();
    initSessionApi(() => {
      resetStorageJobStore();
      resetStorageUploadStore();
      resetPlayer();
      showToast(tr('Your session has expired. Please sign in again to continue.', 'Sesi berakhir. Silakan masuk kembali untuk melanjutkan.'), 'warning');
      navigate('/login', { replace: true });
    });
    void loadSession().then((ok) => {
      if (ok && isOwner()) {
        void resumeStorageJob();
      }
    });
  });

  let isAddAccountRoute = $derived.by(() => {
    const sp = new URLSearchParams(router.search);
    return sp.get('add') === '1' && (router.pathname === '/login' || router.pathname === '/register');
  });

  // Sinkronkan judul dokumen & redirect guard sesi/peran.
  $effect(() => {
    const path = router.pathname;
    const legacyTarget = LEGACY_APP_REDIRECTS[path];
    if (legacyTarget && legacyTarget !== path) {
      const hash = typeof window !== 'undefined' ? window.location.hash : '';
      navigate(`${legacyTarget}${router.search || ''}${hash}`, { replace: true });
      return;
    }

    const titlePair = PAGE_TITLES[path];
    document.title = titlePair ? tr(titlePair[0], titlePair[1]) : 'BANKSAL';

    if (session.loading) return;

    if (path === '/app') {
      navigate(dashboardPath(), { replace: true });
      return;
    }

    if (!session.authenticated) {
      if (path !== '/login' && path !== '/register' && path !== '/app/plans') {
        const intended = `${path}${router.search || ''}`;
        navigate(`/login?next=${encodeURIComponent(intended)}`, { replace: true });
      }
      return;
    }

    if ((path === '/login' || path === '/register') && !isAddAccountRoute) {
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
{:else if path === '/app/plans'}
  {#key session.user?.id ?? 0}
    <PricingPage />
  {/key}
{:else if !session.authenticated || path === '/login' || path === '/register'}
  {#if path === '/register' && session.server.registration_open === true}
    <RegisterPage addAccountMode={isAddAccountRoute && session.authenticated} />
  {:else if path === '/register'}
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
    {:else if path === '/app/collections'}
      <CollectionsPage />
    {:else if path === '/app/vault'}
      <VaultPage />
    {:else if path === '/app/offline'}
      <OfflinePage />
    {:else if path === '/app/profile'}
      <UserDashboardPage />
    {:else if path === '/app/profile/account'}
      <SayaPage />
    {:else if path === '/app/profile/keys'}
      <SayaKeysPage />
    {:else if path === '/app/settings'}
      <UserSettingsPage />
    {:else if path === '/app/admin'}
      <AdminDashboardPage />
    {:else if path === '/app/admin/key'}
      <AdminKeysPage />
    {:else if path === '/app/admin/users'}
      <AdminUsersPage />
    {:else if path === '/app/admin/settings'}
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

{#if session.authenticated && path !== '/login' && path !== '/register'}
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
