<script lang="ts">
  import Icon from './Icon.svelte';
  import LangSwitcher from './LangSwitcher.svelte';
  import { apiAssetUrl, ApiError, type ApiSessionAccount } from '../lib/api';
  import { tr } from '../lib/i18n.svelte';
  import {
    session,
    switchAccount,
    removeSessionAccount,
    signOut,
    applySessionPayload,
  } from '../lib/session.svelte';
  import { resetStorageJobStore, resumeStorageJob } from '../lib/storageJob.svelte';
  import { resetStorageUploadStore } from '../lib/storageUpload.svelte';
  import { resetPlayer } from '../lib/player.svelte';
  import { navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
    placement?: 'rail' | 'topbar';
  }

  let { open, onClose, placement = 'rail' }: Props = $props();
  let busyId = $state<number | 'logout' | null>(null);

  let activeAccount = $derived(session.accounts.find((a) => a.active) ?? null);
  let otherAccounts = $derived(session.accounts.filter((a) => !a.active));
  let totalAccounts = $derived(session.accounts.length);
  let canAddMore = $derived(totalAccounts < 5);

  function initialsOf(acct: { display?: string; username: string }): string {
    const src = (acct.display || acct.username || 'B').trim();
    return src.slice(0, 2).toUpperCase();
  }

  function tierLabel(acct: ApiSessionAccount): string {
    return (acct.tier_name || acct.tier || 'FREE').toUpperCase();
  }

  function tierColorClass(color?: string): string {
    const c = (color || 'neutral').toLowerCase();
    return `tier-chip tier-chip--${c}`;
  }

  function resetAccountScopedStores() {
    resetStorageJobStore();
    resetStorageUploadStore();
    resetPlayer();
  }

  function goProfile() {
    onClose();
    navigate('/app/saya/profil');
  }

  function goDashboard() {
    onClose();
    navigate('/app/saya');
  }

  function goSettings() {
    onClose();
    navigate('/app/saya/pengaturan');
  }

  function goAddAccount() {
    onClose();
    const back = `${window.location.pathname}${window.location.search || ''}`;
    navigate(`/masuk?add=1&next=${encodeURIComponent(back)}`);
  }

  async function handleSwitch(acct: ApiSessionAccount) {
    if (busyId !== null || acct.active) return;
    busyId = acct.id;
    try {
      const res = await switchAccount(acct.id);
      resetAccountScopedStores();
      onClose();
      showToast(tr(`Switched to @${res.user?.username || acct.username}.`, `Beralih ke @${res.user?.username || acct.username}.`), 'success');
      if (res.user?.role === 'owner') {
        void resumeStorageJob();
      }
      const curPath = window.location.pathname;
      if ((res.user?.role !== 'owner' && curPath.startsWith('/app/admin')) || curPath === '/app/now') {
        navigate('/app/player', { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError && err.session) {
        applySessionPayload(err.session);
      }
      showToast(
        err instanceof ApiError ? err.detail || err.message : tr('Failed to switch account.', 'Gagal beralih akun.'),
        'error',
      );
    } finally {
      busyId = null;
    }
  }

  async function handleRemoveOne(acct: ApiSessionAccount, event?: MouseEvent) {
    event?.stopPropagation();
    if (busyId !== null) return;
    busyId = acct.id;
    try {
      const wasActive = acct.active;
      const res = await removeSessionAccount(acct.id);
      if (!res.authenticated) {
        resetAccountScopedStores();
        onClose();
        showToast(tr('Signed out.', 'Sesi diakhiri.'), 'info');
        navigate('/masuk', { replace: true });
        return;
      }
      if (wasActive) {
        resetAccountScopedStores();
        onClose();
        showToast(
          tr(
            `Signed out of @${acct.username}. Switched to @${res.user?.username}.`,
            `Keluar dari @${acct.username}. Beralih ke @${res.user?.username}.`,
          ),
          'info',
        );
        if (res.user?.role === 'owner') {
          void resumeStorageJob();
        }
        const curPath = window.location.pathname;
        if ((res.user?.role !== 'owner' && curPath.startsWith('/app/admin')) || curPath === '/app/now') {
          navigate('/app/player', { replace: true });
        }
      } else {
        showToast(tr(`@${acct.username} removed from session.`, `@${acct.username} dikeluarkan dari sesi.`), 'info');
      }
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : tr('Failed to remove account.', 'Gagal mengeluarkan akun.'),
        'error',
      );
    } finally {
      busyId = null;
    }
  }

  async function handleLogoutAll() {
    if (busyId !== null) return;
    busyId = 'logout';
    try {
      resetAccountScopedStores();
      await signOut();
      onClose();
      showToast(tr('All sessions signed out.', 'Semua sesi diakhiri.'), 'info');
      navigate('/masuk', { replace: true });
    } finally {
      busyId = null;
    }
  }

  $effect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });
</script>

{#if open && session.user}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="acct-pop-backdrop" onclick={onClose} onkeydown={() => {}}></div>

  <div
    class="acct-pop"
    class:acct-pop--topbar={placement === 'topbar'}
    role="dialog"
    aria-label={tr('Account menu and account switching', 'Menu akun dan perpindahan akun')}
  >
    <div class="acct-pop__head">
      <span class="acct-pop__title">{tr('Accounts', 'Kelola Akun')}</span>
      <div style="display:flex;align-items:center;gap:6px;">
        <LangSwitcher />
        <button type="button" class="acct-pop__close" aria-label={tr('Close account menu', 'Tutup menu akun')} onclick={onClose}>
          <Icon name="close" size={13} />
        </button>
      </div>
    </div>

    {#if activeAccount || session.user}
      {@const cur = activeAccount}
      <button
        type="button"
        class="acct-card acct-card--active"
        title={tr('Open Profile & API Keys', 'Buka Profil & API Key')}
        onclick={goProfile}
      >
        <span class="acct-avatar acct-avatar--active">
          {#if session.user.avatar_url}
            <img src={apiAssetUrl(session.user.avatar_url)} alt={`Avatar ${session.user.display || session.user.username}`} />
          {:else}
            <span>{initialsOf(session.user)}</span>
          {/if}
        </span>
        <span class="acct-meta">
          <span class="acct-name">{session.user.display || session.user.username}</span>
          <span class="acct-handle">@{session.user.username}</span>
          <span class="acct-badges">
            {#if session.user.role === 'owner'}
              <span class="tier-chip tier-chip--emerald acct-chip">OWNER</span>
            {/if}
            <span class={`${tierColorClass(cur?.tier_color || session.user.tier_color)} acct-chip`}>
              {cur ? tierLabel(cur) : (session.user.tier_name || session.user.tier || 'FREE').toUpperCase()}
            </span>
          </span>
        </span>
        <span class="acct-active-dot" title={tr('Active account', 'Akun aktif')} aria-hidden="true"></span>
      </button>
    {/if}

    {#if otherAccounts.length > 0}
      <div class="acct-section-label">{tr(`Switch Account (${otherAccounts.length})`, `Beralih Akun (${otherAccounts.length})`)}</div>
      <div class="acct-list">
        {#each otherAccounts as acct (acct.id)}
          <div class="acct-row">
            <button
              type="button"
              class="acct-card acct-card--switch"
              disabled={busyId !== null}
              onclick={() => void handleSwitch(acct)}
            >
              <span class="acct-avatar">
                {#if acct.avatar_url}
                  <img src={apiAssetUrl(acct.avatar_url)} alt={`Avatar ${acct.display || acct.username}`} />
                {:else}
                  <span>{initialsOf(acct)}</span>
                {/if}
              </span>
              <span class="acct-meta">
                <span class="acct-name">{acct.display || acct.username}</span>
                <span class="acct-handle">@{acct.username}</span>
                <span class="acct-badges">
                  {#if acct.role === 'owner'}
                    <span class="tier-chip tier-chip--emerald acct-chip">OWNER</span>
                  {/if}
                  <span class={`${tierColorClass(acct.tier_color)} acct-chip`}>{tierLabel(acct)}</span>
                </span>
              </span>
            </button>
            <button
              type="button"
              class="acct-remove-btn"
              title={tr(`Sign out @${acct.username}`, `Keluarkan @${acct.username}`)}
              aria-label={tr(`Remove @${acct.username} from session`, `Keluarkan akun @${acct.username} dari sesi`)}
              disabled={busyId !== null}
              onclick={(e) => void handleRemoveOne(acct, e)}
            >
              <Icon name="logout" size={14} />
            </button>
          </div>
        {/each}
      </div>
    {/if}

    <div class="acct-actions">
      <button
        type="button"
        class="btn btn--primary btn--block acct-cta"
        disabled={busyId !== null || !canAddMore}
        onclick={goAddAccount}
        title={canAddMore ? tr('Sign in to another account without signing out', 'Masuk ke akun lain tanpa keluar') : tr('Maximum 5 accounts per session', 'Maksimal 5 akun per sesi')}
      >
        <Icon name="person_add" size={15} />
        <span>{canAddMore ? tr('Add Account', 'Tambah Akun') : tr('5-Account Limit Reached', 'Batas 5 Akun Tercapai')}</span>
      </button>
      <button
        type="button"
        class="btn btn--secondary btn--block acct-cta"
        disabled={busyId !== null}
        onclick={goDashboard}
      >
        <Icon name="monitoring" size={15} />
        <span>{tr('Dashboard', 'Dashboard')}</span>
      </button>
      <button
        type="button"
        class="btn btn--secondary btn--block acct-cta"
        disabled={busyId !== null}
        onclick={goSettings}
      >
        <Icon name="tune" size={15} />
        <span>{tr('Settings', 'Pengaturan')}</span>
      </button>
    </div>

    <div class="acct-foot">
      {#if totalAccounts > 1 && activeAccount}
        <button
          type="button"
          class="acct-logout-btn"
          disabled={busyId !== null}
          onclick={() => void handleRemoveOne(activeAccount!)}
        >
          <Icon name="logout" size={14} />
          <span>{tr(`Sign out @${activeAccount.username}`, `Keluar dari @${activeAccount.username}`)}</span>
        </button>
        <button
          type="button"
          class="acct-logout-all"
          disabled={busyId !== null}
          onclick={() => void handleLogoutAll()}
        >
          {tr(`Sign out all (${totalAccounts})`, `Keluar semua (${totalAccounts})`)}
        </button>
      {:else}
        <button
          type="button"
          class="acct-logout-btn"
          disabled={busyId !== null}
          onclick={() => void handleLogoutAll()}
        >
          <Icon name="logout" size={14} />
          <span>{busyId === 'logout' ? tr('Signing out...', 'Mengakhiri sesi...') : tr('Sign Out', 'Keluar')}</span>
        </button>
      {/if}
    </div>
  </div>
{/if}

<style>
  .acct-pop-backdrop {
    position: fixed;
    inset: 0;
    z-index: 65;
    background: transparent;
  }

  .acct-pop {
    position: fixed;
    left: 84px;
    bottom: 16px;
    z-index: 70;
    width: 288px;
    max-width: calc(100vw - 24px);
    padding: 14px;
    border-radius: 18px;
    background: var(--glass-strong, #18171d);
    border: 1px solid var(--border-solid, rgba(255, 255, 255, 0.14));
    box-shadow: 0 22px 48px rgba(0, 0, 0, 0.45), 0 0 0 1px rgba(255, 255, 255, 0.04) inset;
    backdrop-filter: blur(18px);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .acct-pop--topbar {
    left: auto;
    bottom: auto;
    right: 12px;
    top: 62px;
  }

  .acct-pop__head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .acct-pop__title {
    font-size: 13px;
    font-weight: 700;
    color: var(--ink);
  }

  .acct-pop__close {
    width: 24px;
    height: 24px;
    border-radius: 999px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--soft);
  }
  .acct-pop__close:hover {
    background: var(--high);
    color: var(--ink);
  }

  .acct-section-label {
    font-size: 10.5px;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--soft);
    padding: 2px 2px 0;
  }

  .acct-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: 204px;
    overflow-y: auto;
    padding-right: 2px;
  }

  .acct-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .acct-card {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 10px;
    border-radius: 12px;
    border: 1px solid var(--border-soft);
    background: var(--low);
    text-align: left;
    transition: border-color 140ms var(--ease), background 140ms var(--ease);
  }

  .acct-card:hover:not(:disabled) {
    border-color: var(--accent-45);
    background: var(--high);
  }

  .acct-card--active {
    background: var(--lowest);
    border-color: var(--accent-45);
  }

  .acct-avatar {
    width: 36px;
    height: 36px;
    flex: 0 0 36px;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: var(--base);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
    font-size: 12px;
    font-weight: 700;
    color: var(--ink);
  }

  .acct-avatar--active {
    border-color: var(--accent-55);
  }

  .acct-avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .acct-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .acct-name {
    font-size: 12.5px;
    font-weight: 700;
    color: var(--ink);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .acct-handle {
    font-size: 11px;
    color: var(--soft);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .acct-badges {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-top: 3px;
    flex-wrap: wrap;
  }

  .acct-chip {
    font-size: 9.5px;
    padding: 1px 6px;
    line-height: 1.4;
  }

  .acct-active-dot {
    width: 8px;
    height: 8px;
    flex: 0 0 8px;
    border-radius: 999px;
    background: var(--vault);
    box-shadow: 0 0 8px color-mix(in srgb, var(--vault) 65%, transparent);
  }

  .acct-remove-btn {
    width: 30px;
    height: 30px;
    flex: 0 0 30px;
    border-radius: 9px;
    border: 1px solid transparent;
    color: var(--soft);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .acct-remove-btn:hover:not(:disabled) {
    color: var(--error);
    border-color: var(--error-30);
    background: color-mix(in srgb, var(--error) 10%, transparent);
  }

  .acct-actions {
    padding-top: 8px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .acct-cta {
    height: 36px;
    font-size: 12.5px;
    justify-content: center;
    gap: 7px;
  }

  .acct-foot {
    padding-top: 6px;
    border-top: 1px solid var(--border-soft);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
  }

  .acct-logout-btn {
    width: 100%;
    height: 32px;
    border-radius: 10px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    font-size: 12px;
    font-weight: 600;
    color: var(--error);
  }
  .acct-logout-btn:hover:not(:disabled) {
    background: color-mix(in srgb, var(--error) 12%, transparent);
  }

  .acct-logout-all {
    font-size: 11px;
    color: var(--soft);
    padding: 2px 8px;
    border-radius: 6px;
  }
  .acct-logout-all:hover:not(:disabled) {
    color: var(--error);
    text-decoration: underline;
  }
</style>
