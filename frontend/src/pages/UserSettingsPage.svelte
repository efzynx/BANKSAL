<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import { themeState, setThemePreference, setDepthAura, type ThemePreference } from '../lib/theme.svelte';
  import { i18n, setLang, tr } from '../lib/i18n.svelte';
  import { linkClick } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  function pickTheme(pref: ThemePreference) {
    setThemePreference(pref);
    showToast(tr('Appearance theme updated.', 'Tema tampilan diperbarui.'), 'info');
  }

  function pickAura(on: boolean) {
    setDepthAura(on);
    showToast(on ? tr('Player depth aura enabled.', 'Latar kedalaman pemutar diaktifkan.') : tr('Player depth aura disabled.', 'Latar kedalaman pemutar dinonaktifkan.'), 'info');
  }

  function pickLang(lang: 'en' | 'id') {
    setLang(lang);
    showToast(lang === 'en' ? 'Language set to English.' : 'Bahasa diatur ke Bahasa Indonesia.', 'info');
  }
</script>

<AppShell nav="saya" active="saya_pengaturan">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('Settings', 'Pengaturan')}</h1>
      <p class="t-body-lg muted">
        {tr('Customize appearance, player visual atmosphere, and interface language.', 'Atur tema tampilan, atmosfer visual pemutar, dan bahasa antarmuka.')}
      </p>
    </div>
  </div>

  <div class="portal-split">
    <section class="card" aria-labelledby="appearance-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="appearance-title">{tr('Appearance Theme', 'Tema Tampilan')}</h2>
          <p class="t-body-md muted">
            {tr('Choose Dark Matte Warm Hi-Fi Hardware, Light Retro Sage/Silver, or follow your system preference.', 'Pilih Dark Matte Warm Hi-Fi Hardware, Light Retro Sage/Silver, atau ikuti preferensi sistem.')}
          </p>
        </div>
      </div>

      <div class="uset-theme-grid" role="group" aria-label={tr('Appearance theme preference', 'Preferensi tema tampilan')}>
        <button
          type="button"
          class="tactile-segment__btn uset-theme-btn"
          aria-pressed={themeState.preference === 'system'}
          onclick={() => pickTheme('system')}
        >
          <span>{tr('System', 'Sistem')}</span>
        </button>
        <button
          type="button"
          class="tactile-segment__btn uset-theme-btn"
          aria-pressed={themeState.preference === 'dark'}
          onclick={() => pickTheme('dark')}
        >
          <Icon name="dark_mode" size={14} />
          <span>{tr('Dark', 'Gelap')}</span>
        </button>
        <button
          type="button"
          class="tactile-segment__btn uset-theme-btn"
          aria-pressed={themeState.preference === 'light'}
          onclick={() => pickTheme('light')}
        >
          <Icon name="light_mode" size={14} />
          <span>{tr('Light', 'Terang')}</span>
        </button>
      </div>

      <div class="uset-divider"></div>

      <div class="uset-row">
        <div>
          <p class="t-title-md">{tr('Player depth aura', 'Latar kedalaman pemutar')}</p>
          <p class="t-label-sm muted">{tr('Ambient artwork glow behind the Main Player.', 'Pendaran warna sampul lembut di belakang Main Player.')}</p>
        </div>
        <div class="tactile-segment" role="group" aria-label={tr('Player depth aura', 'Latar kedalaman pemutar')}>
          <button
            type="button"
            class="tactile-segment__btn"
            aria-pressed={themeState.depthAura}
            onclick={() => pickAura(true)}
          >
            <span>{tr('On', 'Aktif')}</span>
          </button>
          <button
            type="button"
            class="tactile-segment__btn"
            aria-pressed={!themeState.depthAura}
            onclick={() => pickAura(false)}
          >
            <span>{tr('Off', 'Nonaktif')}</span>
          </button>
        </div>
      </div>

      <div class="uset-divider"></div>

      <div class="uset-row">
        <div>
          <p class="t-title-md">{tr('Language', 'Bahasa')}</p>
          <p class="t-label-sm muted">{tr('Interface text and API response messages follow this choice.', 'Teks antarmuka dan pesan respons API mengikuti pilihan ini.')}</p>
        </div>
        <div class="tactile-segment" role="group" aria-label={tr('Language preference', 'Preferensi bahasa')}>
          <button
            type="button"
            class="tactile-segment__btn"
            aria-pressed={i18n.lang === 'en'}
            onclick={() => pickLang('en')}
          >
            <span>English</span>
          </button>
          <button
            type="button"
            class="tactile-segment__btn"
            aria-pressed={i18n.lang === 'id'}
            onclick={() => pickLang('id')}
          >
            <span>Indonesia</span>
          </button>
        </div>
      </div>
    </section>

    <section class="card" aria-labelledby="account-links-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="account-links-title">{tr('Account Shortcuts', 'Pintasan Akun')}</h2>
          <p class="t-body-md muted">{tr('Quick access to security, active devices, and addon keys.', 'Akses cepat ke keamanan, perangkat aktif, dan key addon.')}</p>
        </div>
      </div>

      <div class="stack gap-12">
        <a class="uset-link" href="/app/profile" onclick={(e) => linkClick(e, '/app/profile')}>
          <span class="icon-tile icon-tile--sm"><Icon name="monitoring" size={16} /></span>
          <span class="uset-link__text">
            <strong>{tr('Dashboard & Active Devices', 'Dashboard & Perangkat Aktif')}</strong>
            <span class="t-label-sm muted">{tr('Playtime, tier expiry, Vault quota, and active tokens.', 'Durasi putar, masa aktif tier, kuota Vault, dan token aktif.')}</span>
          </span>
        </a>
        <a class="uset-link" href="/app/profile/account" onclick={(e) => linkClick(e, '/app/profile/account')}>
          <span class="icon-tile icon-tile--sm"><Icon name="person" size={16} /></span>
          <span class="uset-link__text">
            <strong>{tr('Profile & Password', 'Profil & Kata Sandi')}</strong>
            <span class="t-label-sm muted">{tr('Avatar, username, email verification, and password.', 'Avatar, username, verifikasi email, dan kata sandi.')}</span>
          </span>
        </a>
        <a class="uset-link" href="/app/profile/keys" onclick={(e) => linkClick(e, '/app/profile/keys')}>
          <span class="icon-tile icon-tile--sm"><Icon name="vpn_key" size={16} /></span>
          <span class="uset-link__text">
            <strong>{tr('BitChord Addon Keys', 'API Key Addon BitChord')}</strong>
            <span class="t-label-sm muted">{tr('Manage keys exclusively for the BitChord addon.', 'Kelola key khusus untuk addon eksternal BitChord.')}</span>
          </span>
        </a>
        <a class="uset-link" href="/app/vault" onclick={(e) => linkClick(e, '/app/vault')}>
          <span class="icon-tile icon-tile--sm"><Icon name="cloud" size={16} /></span>
          <span class="uset-link__text">
            <strong>{tr('Personal Vault & OpenSubsonic', 'Vault Pribadi & OpenSubsonic')}</strong>
            <span class="t-label-sm muted">{tr('Private tracks, BYO R2, and OpenSubsonic App Password.', 'Lagu pribadi, BYO R2, dan App Password OpenSubsonic.')}</span>
          </span>
        </a>
      </div>
    </section>
  </div>
</AppShell>

<style>
  .uset-divider {
    height: 1px;
    background: var(--border);
    margin: 18px 0;
  }
  .uset-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }
  .uset-link {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 14px;
    border-radius: 14px;
    border: 1px solid var(--border);
    background: var(--inset-90);
    color: inherit;
    text-decoration: none;
    transition: border-color 150ms var(--ease), background 150ms var(--ease);
  }
  .uset-link:hover {
    border-color: var(--accent-45);
    background: var(--high);
  }
  .uset-theme-grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 4px;
    width: 100%;
    padding: 4px;
    border-radius: 14px;
    background: var(--lowest);
    box-shadow: var(--tactile-recess);
  }
  .uset-theme-btn {
    justify-content: center;
    min-width: 0;
    padding: 8px 6px;
    border-radius: 10px;
    font-size: 12.5px;
    white-space: nowrap;
  }
  .uset-link__text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
</style>
