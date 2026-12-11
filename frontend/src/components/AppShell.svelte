<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import { session, isOwner, dashboardPath, signOut } from '../lib/session.svelte';
  import { storageJob, resetStorageJobStore } from '../lib/storageJob.svelte';
  import {
    storageUpload,
    storageUploadProgress,
    resetStorageUploadStore,
  } from '../lib/storageUpload.svelte';
  import { linkClick, navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  interface Props {
    nav: 'saya' | 'admin';
    active: 'saya' | 'saya_key' | 'ringkasan' | 'keys' | 'pengguna' | 'storage' | 'pengaturan';
    children: Snippet;
  }

  let { nav, active, children }: Props = $props();
  let loggingOut = $state(false);

  let owner = $derived(isOwner());
  let home = $derived(dashboardPath());
  let runningJob = $derived(storageJob.active?.status === 'running' ? storageJob.active : null);
  let uploadProg = $derived(storageUpload.running ? storageUploadProgress() : null);

  async function handleLogout() {
    if (loggingOut) return;
    loggingOut = true;
    try {
      resetStorageJobStore();
      resetStorageUploadStore();
      await signOut();
      showToast('Sesi diakhiri.', 'info');
      navigate('/masuk', { replace: true });
    } finally {
      loggingOut = false;
    }
  }
</script>

<a class="skip-link" href="#main">Lewati ke konten</a>

<div class="shell">
  <header class="header wrap">
    <a class="brand" href={home} aria-label="BANKSAL, ke beranda" onclick={(e) => linkClick(e, home)}>
      <span class="brand__mark"><Icon name="graphic_eq" filled size={18} /></span>
      <span class="brand__name">BANKSAL</span>
    </a>

    <nav class="nav" aria-label="Navigasi utama">
      {#if session.user}
        <a
          class="nav__item"
          href="/saya"
          aria-current={nav === 'saya' ? 'page' : undefined}
          onclick={(e) => linkClick(e, '/saya')}
        >
          <Icon name="graphic_eq" filled={nav === 'saya'} size={15} />
          <span>Saya</span>
        </a>
      {/if}
      {#if owner}
        <a
          class="nav__item"
          href="/admin"
          aria-current={nav === 'admin' ? 'page' : undefined}
          onclick={(e) => linkClick(e, '/admin')}
        >
          <Icon name="admin_panel_settings" filled={nav === 'admin'} size={15} />
          <span>Admin Panel</span>
        </a>
      {/if}
    </nav>

    <div class="header__right">
      {#if owner && uploadProg && active !== 'storage'}
        <a
          class="pill pill--job"
          href="/admin/storage"
          title="Unggah audio berjalan di latar belakang — klik untuk melihat progres"
          onclick={(e) => linkClick(e, '/admin/storage')}
        >
          <span class="pill__dot"></span>
          <span>Unggah {uploadProg.percent}% ({uploadProg.done}/{uploadProg.total})</span>
        </a>
      {/if}
      {#if owner && runningJob && active !== 'storage'}
        <a
          class="pill pill--job"
          href="/admin/storage"
          title="Job penyimpanan berjalan di latar belakang — klik untuk melihat progres"
          onclick={(e) => linkClick(e, '/admin/storage')}
        >
          <span class="pill__dot"></span>
          <span>
            {runningJob.kind === 'organize' ? 'Auto-sync' : 'Indeks'} {runningJob.percent ?? 0}% ({runningJob.done}/{runningJob.total})
          </span>
        </a>
      {/if}
      <span class="pill" title={session.healthy ? 'API terjangkau' : 'API tidak terjangkau'}>
        <span
          class="pill__dot"
          style={session.healthy ? undefined : 'background:var(--error)'}
        ></span>
        <span>Addon API v{session.server.version}</span>
      </span>
      {#if session.user}
        <button
          type="button"
          class="pill pill--icon"
          disabled={loggingOut}
          onclick={handleLogout}
        >
          <Icon name="logout" size={13} />
          <span>Keluar</span>
        </button>
      {/if}
    </div>
  </header>

  <header class="header header--mobile wrap">
    <a class="brand" href={home} aria-label="BANKSAL, ke beranda" onclick={(e) => linkClick(e, home)}>
      <span class="brand__mark"><Icon name="graphic_eq" filled size={16} /></span>
      <span class="brand__name">BANKSAL</span>
    </a>
    <div class="header__right">
      {#if owner && uploadProg && active !== 'storage'}
        <a
          class="pill pill--job"
          href="/admin/storage"
          title="Unggah audio berjalan di latar belakang — klik untuk melihat progres"
          onclick={(e) => linkClick(e, '/admin/storage')}
        >
          <span class="pill__dot"></span>
          <span>Unggah {uploadProg.percent}% ({uploadProg.done}/{uploadProg.total})</span>
        </a>
      {/if}
      {#if owner && runningJob && active !== 'storage'}
        <a
          class="pill pill--job"
          href="/admin/storage"
          title="Job penyimpanan berjalan di latar belakang — klik untuk melihat progres"
          onclick={(e) => linkClick(e, '/admin/storage')}
        >
          <span class="pill__dot"></span>
          <span>
            {runningJob.kind === 'organize' ? 'Auto-sync' : 'Indeks'} {runningJob.percent ?? 0}% ({runningJob.done}/{runningJob.total})
          </span>
        </a>
      {/if}
      <span class="pill" title={session.healthy ? 'API terjangkau' : 'API tidak terjangkau'}>
        <span
          class="pill__dot pill__dot--sm"
          style={session.healthy ? undefined : 'background:var(--error)'}
        ></span>
        <span>API v{session.server.version}</span>
      </span>
      {#if session.user}
        <button
          type="button"
          class="pill pill--icon"
          aria-label="Keluar"
          disabled={loggingOut}
          onclick={handleLogout}
        >
          <Icon name="logout" size={13} />
        </button>
      {/if}
    </div>
  </header>

  <main class="main wrap" id="main">
    {@render children()}
  </main>

  <footer class="footer wrap">
    <div class="rule"></div>
    <div class="footer__row">
      <span>BANKSAL · BitChord Desktop Console</span>
      <span>
        <span class="footer__dot" aria-hidden="true"></span>
        {session.uptime ? `Aktif ${session.uptime}` : `Mode ${session.server.library_mode}`}
      </span>
    </div>
  </footer>
</div>

<nav class="dock" aria-label="Navigasi bawah">
  {#if session.user}
    <a
      class="dock__item"
      href="/saya"
      aria-current={nav === 'saya' ? 'page' : undefined}
      onclick={(e) => linkClick(e, '/saya')}
    >
      <Icon name="graphic_eq" filled={nav === 'saya'} size={15} />
      <span>Saya</span>
    </a>
  {/if}
  {#if owner}
    <a
      class="dock__item"
      href="/admin"
      aria-current={nav === 'admin' ? 'page' : undefined}
      onclick={(e) => linkClick(e, '/admin')}
    >
      <Icon name="admin_panel_settings" filled={nav === 'admin'} size={15} />
      <span>Admin</span>
    </a>
  {/if}
</nav>
