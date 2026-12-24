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
  import SayaPage from './pages/SayaPage.svelte';
  import SayaKeysPage from './pages/SayaKeysPage.svelte';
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
  import { router, startRouter, navigate } from './lib/router.svelte';
  import { showToast } from './lib/toast.svelte';

  const PAGE_TITLES: Record<string, string> = {
    '/': 'Masuk · BANKSAL',
    '/masuk': 'Masuk · BANKSAL',
    '/daftar': 'Daftar · BANKSAL',
    '/player': 'Pustaka Lossless · BANKSAL',
    '/now': 'Now Playing · BANKSAL',
    '/koleksi': 'Koleksi Pribadi · BANKSAL',
    '/vault': 'Vault Pribadi & BYO R2 · BANKSAL',
    '/offline': 'Pustaka Offline PWA · BANKSAL',
    '/paket': 'Paket & Donasi · BANKSAL',
    '/saya': 'Ringkasan Saya · BANKSAL',
    '/saya/key': 'API Key Saya · BANKSAL',
    '/admin': 'Ringkasan Admin · BANKSAL',
    '/admin/key': 'API Key · BANKSAL',
    '/admin/pengguna': 'Pengguna · BANKSAL',
    '/admin/pengaturan': 'Pengaturan · BANKSAL',
    '/admin/storage': 'Penyimpanan · BANKSAL',
  };

  onMount(() => {
    startRouter();
    initSessionApi(() => {
      resetStorageJobStore();
      resetStorageUploadStore();
      resetPlayer();
      showToast('Sesi berakhir. Masuk lagi untuk melanjutkan.', 'warning');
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
    document.title = PAGE_TITLES[path] ?? 'BANKSAL';

    if (session.loading) return;

    if (!session.authenticated) {
      if (path !== '/masuk' && path !== '/daftar' && path !== '/' && path !== '/paket') {
        const intended = `${path}${router.search || ''}`;
        navigate(`/masuk?next=${encodeURIComponent(intended)}`, { replace: true });
      }
      return;
    }

    if ((path === '/' || path === '/masuk' || path === '/daftar') && !isAddAccountRoute) {
      const sp = new URLSearchParams(router.search);
      const next = sp.get('next') ?? '';
      const safeNext = next.startsWith('/') && !next.startsWith('//') ? next : dashboardPath();
      navigate(safeNext, { replace: true });
    }
  });

  let path = $derived(router.pathname);
  let adminRoute = $derived(path === '/admin' || path.startsWith('/admin/'));
</script>

{#if session.loading}
  <main class="auth" id="main">
    <div class="loading-shell">Memeriksa sesi...</div>
  </main>
{:else if path === '/paket'}
  {#key session.user?.id ?? 0}
    <PricingPage />
  {/key}
{:else if !session.authenticated || path === '/' || path === '/masuk' || path === '/daftar'}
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
            <h1 class="t-display-lg">Akses ditolak</h1>
            <p class="t-body-lg muted">Halaman ini hanya untuk operator.</p>
          </div>
          <button type="button" class="btn btn--secondary" onclick={() => navigate('/player')}>
            Kembali ke pemutar
          </button>
        </div>
        <Alert kind="error" text="Halaman ini hanya untuk operator." />
      </AppShell>
    {:else if path === '/player'}
      <PlayerPage />
    {:else if path === '/now'}
      <NowPlayingPage />
    {:else if path === '/koleksi'}
      <CollectionsPage />
    {:else if path === '/vault'}
      <VaultPage />
    {:else if path === '/offline'}
      <OfflinePage />
    {:else if path === '/saya'}
      <SayaPage />
    {:else if path === '/saya/key'}
      <SayaKeysPage />
    {:else if path === '/admin'}
      <AdminDashboardPage />
    {:else if path === '/admin/key'}
      <AdminKeysPage />
    {:else if path === '/admin/pengguna'}
      <AdminUsersPage />
    {:else if path === '/admin/pengaturan'}
      <AdminSettingsPage />
    {:else if path === '/admin/storage'}
      <AdminStoragePage />
    {:else}
      <AppShell nav="player" active="player">
        <div class="page-head">
          <div class="page-head__text">
            <h1 class="t-display-lg">Halaman tidak ditemukan</h1>
            <p class="t-body-lg muted">Alamat ini bukan bagian dari BANKSAL.</p>
          </div>
          <button type="button" class="btn btn--secondary" onclick={() => navigate('/player')}>
            Kembali ke pemutar
          </button>
        </div>
      </AppShell>
    {/if}
  {/key}
{/if}

{#if session.authenticated && path !== '/masuk'}
  {#key session.user?.id ?? 0}
    {#if path !== '/now'}
      <PlayerBar />
    {/if}
    <NowPlayingOverlay />
    <LyricsSheet />
    <QueueDrawer />
  {/key}
{/if}

<ToastHost />
