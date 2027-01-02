<script lang="ts">
  import Icon from './Icon.svelte';
  import ModalDialog from './ModalDialog.svelte';
  import { tr } from '../lib/i18n.svelte';

  const WELCOME_KEY = 'banksal_web_welcome_done_v1';
  const GUIDE_KEY_PREFIX = 'banksal_web_guide_v1_';

  interface Props {
    pageKey: string;
    openGuideTick?: number;
  }

  let { pageKey, openGuideTick = 0 }: Props = $props();
  let welcomeOpen = $state(false);
  let welcomeStep = $state(0);
  let guideOpen = $state(false);

  const GUIDES: Record<string, { enTitle: string; idTitle: string; enBody: string; idBody: string }> = {
    player: {
      enTitle: 'Browse Library',
      idTitle: 'Jelajah Pustaka',
      enBody: 'Search and play Global catalog tracks, filter albums or artists, and jump into playlists or Personal Vault.',
      idBody: 'Cari dan putar katalog Global, filter album atau artis, serta buka playlist maupun Personal Vault.',
    },
    koleksi: {
      enTitle: 'Collections',
      idTitle: 'Koleksi',
      enBody: 'Manage playlists, favorites, and listening history across your linked players.',
      idBody: 'Kelola playlist, favorit, dan riwayat putar yang tersinkron dengan pemutar Anda.',
    },
    vault: {
      enTitle: 'Personal Vault',
      idTitle: 'Personal Vault',
      enBody: 'Upload private lossless files, edit metadata, set visibility, and track your storage quota or BYO R2.',
      idBody: 'Unggah file lossless pribadi, sunting metadata, atur visibilitas, serta pantau kuota atau BYO R2.',
    },
    saya_key: {
      enTitle: 'API Keys & Clients',
      idTitle: 'API Keys & Klien',
      enBody: 'bks_live_* keys are for addon manifests only. banksal-player signs in automatically, while OpenSubsonic apps use your Vault App Password.',
      idBody: 'Key bks_live_* hanya untuk manifest addon. banksal-player login otomatis, sedangkan aplikasi OpenSubsonic memakai App Password di Vault.',
    },
    pengaturan: {
      enTitle: 'Admin Settings, Updates & Broadcasts',
      idTitle: 'Pengaturan Admin, Pembaruan & Pengumuman',
      enBody: 'Manage quotas, tiers, billing, strict Stable/Beta server updates (with automatic DB backup), and broadcast announcements to all users.',
      idBody: 'Atur kuota, tier, billing, pembaruan server Stable/Beta (dengan backup DB otomatis), serta kirim pengumuman ke semua pengguna.',
    },
  };

  $effect(() => {
    if (pageKey !== 'player') return;
    try {
      if (!localStorage.getItem(WELCOME_KEY) && !document.querySelector('dialog[open]')) {
        welcomeOpen = true;
      }
    } catch {
      /* ignore storage restrictions */
    }
  });

  $effect(() => {
    if (openGuideTick > 0) {
      guideOpen = true;
    }
  });

  function finishWelcome(startGuide: boolean) {
    welcomeOpen = false;
    try {
      localStorage.setItem(WELCOME_KEY, '1');
    } catch {
      /* ignore */
    }
    if (startGuide) {
      guideOpen = true;
    }
  }

  function closeGuide() {
    guideOpen = false;
    try {
      localStorage.setItem(GUIDE_KEY_PREFIX + pageKey, '1');
    } catch {
      /* ignore */
    }
  }

  let currentGuide = $derived(
    GUIDES[pageKey] ?? {
      enTitle: 'Quick Guide',
      idTitle: 'Panduan Singkat',
      enBody: 'Use the left navigation rail to move between Library, Collections, Vault, Profile, and Settings. Click ? anytime for page help.',
      idBody: 'Gunakan menu samping untuk berpindah antara Pustaka, Koleksi, Vault, Profil, dan Pengaturan. Klik ? kapan saja untuk panduan halaman.',
    },
  );
</script>

{#if welcomeOpen}
  <ModalDialog
    open={welcomeOpen}
    icon="help"
    size="md"
    title={welcomeStep === 0
      ? tr('Welcome to BANKSAL', 'Selamat Datang di BANKSAL')
      : welcomeStep === 1
        ? tr('Your Library & Vault', 'Pustaka & Vault Anda')
        : tr('Guides & Notices', 'Panduan & Pengumuman')}
    onClose={() => finishWelcome(false)}
  >
    <div style="display:flex;flex-direction:column;gap:14px;">
      <p class="t-body muted">
        {#if welcomeStep === 0}
          {tr(
            'Stream lossless audio, manage your private Personal Vault, and keep every device in sync.',
            'Streaming audio lossless, kelola Personal Vault pribadi, dan sinkronkan seluruh perangkat Anda.',
          )}
        {:else if welcomeStep === 1}
          {tr(
            'Use Browse for Global catalog, Vault for private FLAC/ALAC uploads, and API Keys to connect external clients safely.',
            'Gunakan Jelajah untuk katalog Global, Vault untuk unggah FLAC/ALAC pribadi, serta API Keys untuk menghubungkan klien eksternal secara aman.',
          )}
        {:else}
          {tr(
            'Click the ? icon for quick page guides and the bell icon for important announcements such as server maintenance or migration notices.',
            'Klik ikon ? untuk panduan halaman dan ikon lonceng untuk pengumuman penting seperti jadwal maintenance atau migrasi server.',
          )}
        {/if}
      </p>
      <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;">
        <span class="t-label-sm muted">{welcomeStep + 1} / 3</span>
        <div style="display:flex;gap:8px;">
          <button type="button" class="btn btn--secondary" onclick={() => finishWelcome(false)}>
            {tr('Skip', 'Lewati')}
          </button>
          {#if welcomeStep < 2}
            <button type="button" class="btn btn--primary" onclick={() => (welcomeStep += 1)}>
              {tr('Next', 'Lanjut')}
            </button>
          {:else}
            <button type="button" class="btn btn--primary" onclick={() => finishWelcome(true)}>
              {tr('Start Guide', 'Mulai Panduan')}
            </button>
          {/if}
        </div>
      </div>
    </div>
  </ModalDialog>
{/if}

{#if guideOpen}
  <ModalDialog open={guideOpen} icon="help" size="sm" title={tr(currentGuide.enTitle, currentGuide.idTitle)} onClose={closeGuide}>
    <div style="display:flex;flex-direction:column;gap:14px;">
      <p class="t-body muted">{tr(currentGuide.enBody, currentGuide.idBody)}</p>
      <div style="display:flex;justify-content:flex-end;gap:8px;">
        <button type="button" class="btn btn--primary" onclick={closeGuide}>
          <Icon name="check" size={14} />
          <span>{tr('Got it', 'Mengerti')}</span>
        </button>
      </div>
    </div>
  </ModalDialog>
{/if}
