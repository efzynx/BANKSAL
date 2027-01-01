<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import ToggleSwitch from '../components/ToggleSwitch.svelte';
  import {
    api,
    ApiError,
    type ApiTierDef,
    type ApiUserDetail,
    type UserTier,
  } from '../lib/api';
  import { showToast } from '../lib/toast.svelte';
  import { formatBytes, gb, rp } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';

  let loading = $state(true);
  let errorMsg = $state('');
  let users = $state<ApiUserDetail[]>([]);
  let summary = $state({ count: 0, active: 0, owners: 0, members: 0 });

  // Modal buat akun
  let createOpen = $state(false);
  let username = $state('');
  let display = $state('');
  let role = $state<'member' | 'owner'>('member');
  let password = $state('');
  let createError = $state('');
  let creating = $state(false);

  let tiers = $state<ApiTierDef[]>([]);
  let templatesLoaded = $state(false);
  let templatesError = $state('');

  // Modal tier pengguna (otomatis mengikuti template tier dinamis di Pengaturan)
  let quotaUser = $state<ApiUserDetail | null>(null);
  let quotaTier = $state<UserTier>('free');
  let quotaBYOEnabled = $state(false);
  let quotaBYOTouched = $state(false);
  let quotaSaving = $state(false);
  let quotaError = $state('');
  let selectedTier = $derived(tiers.find((t) => t.slug === quotaTier) ?? tiers[0] ?? null);

  // Modal reset password
  let resetUser = $state<ApiUserDetail | null>(null);
  let newPassword = $state('');
  let resetError = $state('');
  let resetBusy = $state(false);

  // Konfirmasi nonaktifkan / hapus permanen akun
  let disableTarget = $state<ApiUserDetail | null>(null);
  let disableBusy = $state(false);
  let deleteTarget = $state<ApiUserDetail | null>(null);
  let deleteBusy = $state(false);

  function openCreateModal() {
    username = '';
    display = '';
    role = 'member';
    password = '';
    createError = '';
    createOpen = true;
  }

  function openQuotaModal(u: ApiUserDetail) {
    quotaUser = u;
    quotaTier = u.tier ?? 'free';
    quotaBYOEnabled = Boolean(u.byo_active);
    quotaBYOTouched = false;
    quotaError = '';
  }

  function handleQuotaTierChange() {
    const curTier = tiers.find((t) => t.slug === quotaUser?.tier);
    const wasManuallyRevoked = Boolean(curTier?.byo_enabled && !quotaUser?.byo_active);
    if (!quotaBYOTouched && !quotaUser?.byo_purchased && quotaUser?.byo_source !== 'manual' && !wasManuallyRevoked) {
      const next = tiers.find((t) => t.slug === quotaTier);
      quotaBYOEnabled = Boolean(next?.byo_enabled);
    }
  }

  function openResetModal(u: ApiUserDetail) {
    resetUser = u;
    newPassword = '';
    resetError = '';
  }

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const [res, settingsRes] = await Promise.all([
        api.listUsers(),
        api.getSettings().catch(() => null),
      ]);
      users = res.users;
      summary = res.summary;
      if (settingsRes?.tiers && settingsRes.tiers.length > 0) {
        tiers = settingsRes.tiers;
        templatesLoaded = true;
        templatesError = '';
      } else {
        templatesLoaded = false;
        templatesError = tr('Failed to load tier list from the server. Reload before changing tiers.', 'Gagal memuat daftar tier dari server. Muat ulang sebelum mengubah tier.');
      }
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : tr('Failed to load users.', 'Gagal memuat daftar pengguna.');
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });

  async function handleQuotaSave(event: SubmitEvent) {
    event.preventDefault();
    if (!quotaUser || quotaSaving || !templatesLoaded) return;
    quotaSaving = true;
    quotaError = '';
    try {
      const payload: { tier: UserTier; byo_storage_enabled?: boolean } = {
        tier: quotaTier,
      };
      if (quotaBYOTouched) {
        payload.byo_storage_enabled = quotaBYOEnabled;
      }
      await api.patchUserQuota(quotaUser.id, payload);
      quotaUser = null;
      showToast(tr('User tier and access updated.', 'Tier dan akses pengguna berhasil diperbarui.'), 'success');
      await load();
    } catch (err) {
      quotaError = err instanceof ApiError ? err.detail || err.message : tr('Failed to update tier.', 'Gagal memperbarui tier.');
    } finally {
      quotaSaving = false;
    }
  }

  async function handleCreate(event: SubmitEvent) {
    event.preventDefault();
    if (creating) return;

    const u = username.trim();
    if (!u) {
      createError = tr('Username is required.', 'Username wajib diisi.');
      return;
    }
    if (/\s/.test(u)) {
      createError = tr('Username cannot contain spaces.', 'Username tidak boleh mengandung spasi.');
      return;
    }
    if ([...password].length < 8) {
      createError = tr('Password must be at least 8 characters.', 'Kata sandi minimal 8 karakter.');
      return;
    }

    creating = true;
    createError = '';
    try {
      await api.createUser({
        username: u,
        display: display.trim() || undefined,
        role,
        password,
      });
      createOpen = false;
      password = '';
      showToast(tr('New account created.', 'Akun baru dibuat.'), 'success');
      await load();
    } catch (err) {
      createError = err instanceof ApiError ? err.detail || err.message : tr('Failed to create account.', 'Gagal membuat akun.');
    } finally {
      creating = false;
    }
  }

  async function handleResetSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (!resetUser || resetBusy) return;
    if ([...newPassword].length < 8) {
      resetError = tr('New password must be at least 8 characters.', 'Kata sandi baru minimal 8 karakter.');
      return;
    }
    resetBusy = true;
    resetError = '';
    try {
      await api.patchUser(resetUser.id, { password: newPassword });
      newPassword = '';
      resetUser = null;
      showToast(tr('Password updated. The user will need to sign in again.', 'Kata sandi diperbarui. Akun itu diminta masuk lagi.'), 'success');
      await load();
    } catch (err) {
      resetError = err instanceof ApiError ? err.detail || err.message : tr('Failed to reset password.', 'Gagal mereset kata sandi.');
    } finally {
      resetBusy = false;
    }
  }

  async function confirmDisable() {
    if (!disableTarget || disableBusy) return;
    disableBusy = true;
    try {
      await api.patchUser(disableTarget.id, { disabled: true });
      disableTarget = null;
      showToast(tr('Account disabled and active sessions terminated.', 'Akun dinonaktifkan dan sesinya diakhiri.'), 'success');
      await load();
    } catch (err) {
      disableTarget = null;
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to disable account.', 'Gagal menonaktifkan akun.');
    } finally {
      disableBusy = false;
    }
  }

  async function confirmDelete() {
    if (!deleteTarget || deleteBusy) return;
    deleteBusy = true;
    try {
      const res = await api.deleteUser(deleteTarget.id);
      deleteTarget = null;
      if (res.cleanup_incomplete) {
        const count = res.failed_blob_paths?.length ?? 0;
        if (res.cleanup_retryable === false) {
          errorMsg =
            count > 0
              ? tr(
                  `Account deleted, but ${count} Vault files could not be removed automatically by the storage backend. Remove the physical files manually if needed.`,
                  `Akun dihapus, namun ${count} berkas Vault tidak dapat dihapus otomatis oleh backend penyimpanan saat ini. Hapus berkas fisik secara manual bila diperlukan.`,
                )
              : tr(
                  'Account deleted, but automatic Vault file cleanup is not supported by the current storage backend.',
                  'Akun dihapus, namun pembersihan otomatis berkas Vault tidak didukung oleh backend penyimpanan saat ini.',
                );
          showToast(tr('Account deleted. File cleanup requires manual action.', 'Akun dihapus. Pembersihan berkas memerlukan tindakan manual.'), 'error');
        } else {
          errorMsg =
            count > 0
              ? tr(
                  `Account deleted, but ${count} Vault files failed to delete and have been queued for automatic cleanup.`,
                  `Akun dihapus, namun ${count} berkas Vault gagal dihapus sekarang dan telah dimasukkan ke antrean pembersihan ulang otomatis.`,
                )
              : tr(
                  'Account deleted, but Vault file cleanup is incomplete and has been rescheduled automatically.',
                  'Akun dihapus, namun pembersihan berkas Vault belum tuntas dan telah dijadwalkan ulang otomatis.',
                );
          showToast(tr('Account deleted. Vault file cleanup rescheduled.', 'Akun dihapus. Pembersihan berkas Vault dijadwalkan ulang.'), 'error');
        }
      } else {
        showToast(tr('Account permanently deleted along with its private data.', 'Akun dihapus permanen beserta data pribadinya.'), 'success');
      }
      await load();
    } catch (err) {
      deleteTarget = null;
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to delete account.', 'Gagal menghapus akun.');
    } finally {
      deleteBusy = false;
    }
  }
</script>

<AppShell nav="admin" active="pengguna">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('Users', 'Pengguna')}</h1>
    </div>
    <button type="button" class="btn btn--primary" onclick={openCreateModal}>
      <Icon name="add" size={15} />
      <span>{tr('Create account', 'Buat akun')}</span>
    </button>
  </div>

  <Subnav kind="admin" active="pengguna" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">{tr('Loading users...', 'Memuat daftar pengguna...')}</div>
  {:else}
    <div class="kpi-row kpi-row--4">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Accounts', 'Akun')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="verified_user" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(summary.count)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Active', 'Aktif')}</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="check_circle" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(summary.active)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Owner</span>
          <span class="icon-tile icon-tile--sm"><Icon name="admin_panel_settings" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(summary.owners)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Member</span>
          <span class="icon-tile icon-tile--sm"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(summary.members)}</span>
      </div>
    </div>

    <section class="card card--flush" aria-labelledby="daftar-user-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="daftar-user-title">{tr('Accounts & Vault quotas', 'Akun & kuota Vault')}</h2>
        </div>
      </div>

      <table class="keys-table">
        <caption>{tr('Console accounts', 'Daftar akun konsol')}</caption>
        <thead>
          <tr>
            <th scope="col">{tr('Account', 'Akun')}</th>
            <th scope="col">Role</th>
            <th scope="col">{tr('Tier & Vault', 'Tier & Vault')}</th>
            <th scope="col">BYO R2</th>
            <th scope="col">Status</th>
            <th scope="col">Keys</th>
            <th scope="col">{tr('Actions', 'Aksi')}</th>
          </tr>
        </thead>
        <tbody>
          {#each users as u (u.id)}
            <tr>
              <td>
                <div class="cell-name">{u.display}</div>
                <div class="cell-key">
                  {u.username}{#if u.is_self}<span class="t-label-sm muted"> {tr('(you)', '(kamu)')}</span>{/if}
                </div>
              </td>
              <td>
                <span class="t-body-md" class:accent-ink={u.role === 'owner'}>{u.role_text}</span>
              </td>
              <td>
                <span class="t-body-md nowrap" style="display:inline-flex;align-items:center;gap:6px;">
                  {#if u.role === 'owner'}
                    <span class="tier-chip tier-chip--gold">Owner</span>
                    {formatBytes(u.storage_used_bytes ?? 0)} / {tr('Unlimited', 'Tanpa batas')}
                  {:else}
                    <span class={`tier-chip tier-chip--${u.tier_color ?? 'neutral'}`}>{u.tier_name ?? (u.tier ?? 'free').toUpperCase()}</span>
                    {formatBytes(u.storage_used_bytes ?? 0)} / {u.quota_unlimited ? tr('Unlimited', 'Tanpa batas') : `${gb(u.storage_quota_bytes ?? 1073741824)} GB`}
                  {/if}
                </span>
              </td>
              <td>
                {#if u.role === 'owner'}
                  <Badge label={tr('Enabled (Owner)', 'Aktif (Owner)')} tone="success" small />
                {:else}
                  <Badge label={u.byo_active ? tr('Enabled', 'Aktif') : tr('Locked', 'Terkunci')} tone={u.byo_active ? 'success' : 'neutral'} small />
                {/if}
              </td>
              <td>
                {#if u.disabled}
                  <Badge label={tr('Disabled', 'Nonaktif')} tone="error" />
                {:else}
                  <Badge label={tr('Active', 'Aktif')} tone="success" />
                {/if}
              </td>
              <td><span class="t-body-md nowrap">{rp(u.active_keys)} / {rp(u.key_count)}</span></td>
              <td>
                <div class="cell-actions">
                  <button
                    type="button"
                    class="btn btn--secondary btn--sm"
                    onclick={() => openQuotaModal(u)}
                    title={tr('Configure tier, Vault quota & BYO R2', 'Atur tier, kuota Vault & BYO R2')}
                  >
                    <Icon name="tune" size={14} />
                    <span>{tr('Manage', 'Atur')}</span>
                  </button>
                  {#if !u.is_self}
                    <button
                      type="button"
                      class="icon-btn icon-btn--sm"
                      onclick={() => openResetModal(u)}
                      aria-label={tr(`Reset password for ${u.username}`, `Reset password ${u.username}`)}
                      title={tr('Reset password', 'Reset password')}
                    >
                      <Icon name="key" size={14} />
                    </button>
                    {#if !u.disabled}
                      <button
                        type="button"
                        class="icon-btn icon-btn--sm icon-btn--danger-hover"
                        onclick={() => (disableTarget = u)}
                        aria-label={tr(`Disable ${u.username}`, `Nonaktifkan ${u.username}`)}
                        title={tr('Disable account', 'Nonaktifkan akun')}
                      >
                        <Icon name="shield_lock" size={14} />
                      </button>
                    {/if}
                    <button
                      type="button"
                      class="icon-btn icon-btn--sm icon-btn--danger-hover"
                      onclick={() => (deleteTarget = u)}
                      aria-label={tr(`Permanently delete ${u.username}`, `Hapus permanen ${u.username}`)}
                      title={tr('Delete account permanently', 'Hapus akun permanen')}
                    >
                      <Icon name="delete_forever" size={14} />
                    </button>
                  {/if}
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>

      <ul class="keys-cards">
        {#each users as u (u.id)}
          <li class="key-card">
            <div class="key-card__head">
              <span class="key-card__name">{u.display}</span>
              <span class="t-label-sm" class:accent-ink={u.role === 'owner'} class:muted={u.role !== 'owner'}>
                {u.role_text}
              </span>
            </div>
            <span class="key-card__key">{u.username}{u.is_self ? tr(' · your account', ' · akun kamu') : ''}</span>
            <div class="key-card__foot">
              <span class="key-card__meta">
                <span class="t-label-sm muted" style="display:inline-flex;align-items:center;gap:6px;flex-wrap:wrap;">
                  {#if u.role === 'owner'}
                    <span class="tier-chip tier-chip--gold">Owner</span>
                    {formatBytes(u.storage_used_bytes ?? 0)} / {tr('Unlimited', 'Tanpa batas')}
                  {:else}
                    <span class={`tier-chip tier-chip--${u.tier_color ?? 'neutral'}`}>{u.tier_name ?? (u.tier ?? 'free').toUpperCase()}</span>
                    {formatBytes(u.storage_used_bytes ?? 0)} / {u.quota_unlimited ? tr('Unlimited', 'Tanpa batas') : `${gb(u.storage_quota_bytes ?? 1073741824)} GB`}
                  {/if}
                </span>
                <span class="t-label-sm muted">
                  {rp(u.active_keys)} / {rp(u.key_count)} {tr('active keys', 'key aktif')} · BYO {u.role === 'owner' ? tr('Enabled (Owner)', 'Aktif (Owner)') : u.byo_active ? tr('Enabled', 'Aktif') : tr('Locked', 'Terkunci')}
                </span>
              </span>
              {#if u.disabled}
                <Badge label={tr('Disabled', 'Nonaktif')} tone="error" small />
              {:else}
                <Badge label={tr('Active', 'Aktif')} tone="success" small />
              {/if}
            </div>
            <div class="key-card__actions">
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                onclick={() => openQuotaModal(u)}
              >
                <Icon name="tune" size={14} />
                <span>{tr('Manage', 'Atur')}</span>
              </button>
              {#if !u.is_self}
                <button
                  type="button"
                  class="icon-btn icon-btn--sm"
                  onclick={() => openResetModal(u)}
                  aria-label={tr(`Reset password for ${u.username}`, `Reset password ${u.username}`)}
                  title={tr('Reset password', 'Reset password')}
                >
                  <Icon name="key" size={14} />
                </button>
                {#if !u.disabled}
                  <button
                    type="button"
                    class="icon-btn icon-btn--sm icon-btn--danger-hover"
                    onclick={() => (disableTarget = u)}
                    aria-label={tr(`Disable ${u.username}`, `Nonaktifkan ${u.username}`)}
                    title={tr('Disable account', 'Nonaktifkan akun')}
                  >
                    <Icon name="shield_lock" size={14} />
                  </button>
                {/if}
                <button
                  type="button"
                  class="icon-btn icon-btn--sm icon-btn--danger-hover"
                  onclick={() => (deleteTarget = u)}
                  aria-label={tr(`Permanently delete ${u.username}`, `Hapus permanen ${u.username}`)}
                  title={tr('Delete account permanently', 'Hapus akun permanen')}
                >
                  <Icon name="delete_forever" size={14} />
                </button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  <ModalDialog
    open={createOpen}
    title={tr('Create account', 'Buat akun')}
    subtitle={tr('Username is used to sign in and can be changed later by the account owner.', 'Username dipakai untuk masuk dan dapat diubah nanti oleh pemilik akun.')}
    icon="add"
    size="md"
    lightDismiss={!creating}
    onClose={() => {
      if (!creating) createOpen = false;
    }}
  >
    <form class="modal__body" onsubmit={handleCreate} novalidate>
      {#if createError}
        <Alert kind="error" text={createError} />
      {/if}

      <div class="field__row">
        <div class="field">
          <label class="field__label" for="user-username">Username</label>
          <input
            class="input"
            id="user-username"
            type="text"
            bind:value={username}
            autocomplete="off"
            autocapitalize="none"
            spellcheck={false}
            maxlength={32}
            required
          />
          <span class="field__hint">{tr('Lowercase letters, no spaces. Example: alex.', 'Huruf kecil, tanpa spasi. Contoh: bunda.')}</span>
        </div>
        <div class="field">
          <label class="field__label" for="user-display">{tr('Display Name', 'Nama tampilan')}</label>
          <input
            class="input"
            id="user-display"
            type="text"
            bind:value={display}
            autocomplete="off"
            maxlength={60}
            placeholder={tr('Optional', 'Opsional')}
          />
          <span class="field__hint">{tr('Leave blank to use the username.', 'Kosongkan untuk memakai username.')}</span>
        </div>
      </div>

      <div class="field__row">
        <div class="field">
          <label class="field__label" for="user-role">Role</label>
          <div class="select-wrap">
            <select class="select" id="user-role" bind:value={role}>
              <option value="member">{tr('Member — own keys only', 'Member — hanya key sendiri')}</option>
              <option value="owner">{tr('Owner — full admin access', 'Owner — semua panel')}</option>
            </select>
            <Icon name="expand_more" size={15} />
          </div>
          <span class="field__hint">{tr('Owners can create accounts and manage server settings.', 'Owner bisa membuat akun dan mengatur setelan.')}</span>
        </div>
        <div class="field">
          <label class="field__label" for="user-password">Password</label>
          <input
            class="input"
            id="user-password"
            type="password"
            bind:value={password}
            autocomplete="new-password"
            minlength={8}
            required
          />
          <span class="field__hint">{tr('At least 8 characters.', 'Minimal 8 karakter.')}</span>
        </div>
      </div>

      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={creating} onclick={() => (createOpen = false)}>
          {tr('Cancel', 'Batal')}
        </button>
        <button type="submit" class="btn btn--primary" disabled={creating}>
          <Icon name="check" size={15} />
          <span>{creating ? tr('Creating...', 'Membuat...') : tr('Create Account', 'Buat akun')}</span>
        </button>
      </div>
    </form>
  </ModalDialog>

  <ModalDialog
    open={Boolean(quotaUser)}
    title={quotaUser?.role === 'owner' ? tr('Owner Access', 'Hak Akses Owner') : tr('Change User Tier', 'Ubah Tier Pengguna')}
    subtitle={quotaUser ? `${quotaUser.display} (@${quotaUser.username})` : ''}
    icon="tune"
    size="md"
    lightDismiss={!quotaSaving}
    onClose={() => {
      if (!quotaSaving) quotaUser = null;
    }}
  >
    {#if quotaUser?.role === 'owner'}
      <div class="modal__body">
        <Alert
          kind="info"
          text={tr('Owner accounts bypass Vault quota and tier limits automatically and always have BYO Cloudflare R2 enabled.', 'Akun dengan role Owner otomatis bebas dari batas kuota Vault maupun template tier, dan selalu memiliki akses BYO Cloudflare R2 aktif.')}
        />
        <div class="modal__footer">
          <button type="button" class="btn btn--primary" onclick={() => (quotaUser = null)}>
            {tr('Close', 'Tutup')}
          </button>
        </div>
      </div>
    {:else}
      <form class="modal__body" onsubmit={handleQuotaSave} novalidate>
        {#if quotaError}
          <Alert kind="error" text={quotaError} />
        {/if}

        <div class="field">
          <label class="field__label" for="quota-tier">Tier</label>
          <div class="select-wrap">
            <select class="select" id="quota-tier" bind:value={quotaTier} onchange={handleQuotaTierChange}>
              {#each tiers as t (t.slug)}
                <option value={t.slug}>{t.name}{t.is_default ? ' (Default)' : ''}</option>
              {/each}
            </select>
            <Icon name="expand_more" size={15} />
          </div>
          <span class="field__hint">
            {tr('All quotas, stream/download permissions, and BYO R2 access automatically follow the tier definition in Settings.', 'Seluruh batas kuota, izin stream/download, dan BYO R2 mengikuti definisi tier di Pengaturan secara otomatis.')}
          </span>
        </div>

        <div class="field">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:12px;">
            <div>
              <span class="field__label" style="margin-bottom:2px;">{tr('BYO R2 Access Override', 'Akses BYO R2')}</span>
              <p class="field__hint" style="margin:0;">
                {#if quotaUser?.byo_purchased}
                  {tr('Unlocked permanently via one-time purchase. Turning off revokes access manually.', 'Dibuka permanen lewat pembelian sekali bayar. Mematikan toggle akan mencabut akses secara manual.')}
                {:else}
                  {tr('Grant or revoke BYO R2 independently of the user tier.', 'Aktifkan atau cabut akses BYO R2 secara terpisah dari tier pengguna.')}
                {/if}
              </p>
            </div>
            <ToggleSwitch
              id="quota-byo-toggle"
              bind:checked={quotaBYOEnabled}
              ariaLabel={tr('BYO R2 access', 'Akses BYO R2')}
              stateText={quotaBYOEnabled ? tr('Active', 'Aktif') : tr('Off', 'Mati')}
              onchange={() => {
                quotaBYOTouched = true;
              }}
            />
          </div>
        </div>

        {#if !templatesLoaded || !selectedTier}
          <Alert kind="error" text={templatesError || tr('Tier list could not be loaded from the server.', 'Daftar tier belum berhasil dimuat dari server.')} />
        {:else}
          <div class="card" style="padding:12px 14px;display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px 16px;">
            <div class="t-label-sm muted">{tr('Vault quota:', 'Kuota Vault:')} <strong style="color:var(--ink);">{selectedTier.vault_unlimited ? 'Unlimited' : `${selectedTier.vault_quota_gb} GB`}</strong></div>
            <div class="t-label-sm muted">BYO R2: <strong style="color:var(--ink);">{selectedTier.byo_enabled ? tr('Enabled', 'Aktif') : tr('Locked', 'Terkunci')}</strong></div>
            <div class="t-label-sm muted">Stream: <strong style="color:var(--ink);">{selectedTier.can_stream ? tr('Allowed', 'Diizinkan') : tr('Blocked', 'Diblokir')}</strong></div>
            <div class="t-label-sm muted">Download: <strong style="color:var(--ink);">{selectedTier.can_download ? tr('Allowed', 'Diizinkan') : tr('Blocked', 'Diblokir')}</strong></div>
            <div class="t-label-sm muted">{tr('Bypass quota:', 'Bypass kuota:')} <strong style="color:var(--ink);">{selectedTier.exempt_stream_quota ? tr('Yes', 'Ya') : tr('No', 'Tidak')}</strong></div>
            <div class="t-label-sm muted">{tr('New key lifetime:', 'Umur key baru:')} <strong style="color:var(--ink);">{selectedTier.key_days} {tr('days', 'hari')}</strong></div>
            <div class="t-label-sm muted">{tr('Tracks / day:', 'Track / hari:')} <strong style="color:var(--ink);">{selectedTier.daily_tracks_unlimited ? 'Unlimited' : selectedTier.daily_tracks > 0 ? selectedTier.daily_tracks : tr('Global default', 'Ikut global')}</strong></div>
            <div class="t-label-sm muted">{tr('Data / day:', 'Data / hari:')} <strong style="color:var(--ink);">{selectedTier.daily_mb_unlimited ? 'Unlimited' : selectedTier.daily_mb > 0 ? `${selectedTier.daily_mb} MB` : tr('Global default', 'Ikut global')}</strong></div>
            <div class="t-label-sm muted">{tr('Concurrent streams:', 'Stream bersamaan:')} <strong style="color:var(--ink);">{selectedTier.slots_unlimited ? 'Unlimited' : selectedTier.slots > 0 ? selectedTier.slots : tr('Global default', 'Ikut global')}</strong></div>
          </div>
        {/if}

        <div class="modal__footer">
          {#if !templatesLoaded}
            <button type="button" class="btn btn--secondary" disabled={loading} onclick={() => void load()}>
              <Icon name="refresh" size={15} />
              <span>{tr('Reload', 'Muat ulang')}</span>
            </button>
          {/if}
          <button type="button" class="btn btn--secondary" disabled={quotaSaving} onclick={() => (quotaUser = null)}>
            {tr('Cancel', 'Batal')}
          </button>
          <button type="submit" class="btn btn--primary" disabled={quotaSaving || !templatesLoaded}>
            <Icon name="check" size={15} />
            <span>{quotaSaving ? tr('Saving...', 'Menyimpan...') : tr('Save Tier', 'Simpan Tier')}</span>
          </button>
        </div>
      </form>
    {/if}
  </ModalDialog>

  <ModalDialog
    open={Boolean(resetUser)}
    title={tr('Reset password', 'Reset password')}
    subtitle={resetUser ? tr(`Active sessions for @${resetUser.username} will end immediately.`, `Sesi aktif @${resetUser.username} akan langsung diakhiri.`) : ''}
    icon="key"
    iconTone="error"
    size="sm"
    lightDismiss={!resetBusy}
    onClose={() => {
      if (!resetBusy) resetUser = null;
    }}
  >
    <form class="modal__body" onsubmit={handleResetSubmit} novalidate>
      {#if resetError}
        <Alert kind="error" text={resetError} />
      {/if}

      <div class="field">
        <label class="field__label" for="reset-password-input">{tr('New password', 'Password baru')}</label>
        <input
          class="input"
          id="reset-password-input"
          type="password"
          bind:value={newPassword}
          autocomplete="new-password"
          minlength={8}
          required
        />
        <span class="field__hint">{tr('At least 8 characters. The previous password will stop working immediately.', 'Minimal 8 karakter. Kata sandi lama tidak berlaku lagi.')}</span>
      </div>

      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={resetBusy} onclick={() => (resetUser = null)}>
          {tr('Cancel', 'Batal')}
        </button>
        <button type="submit" class="btn btn--destructive" disabled={resetBusy}>
          <Icon name="warning" size={15} />
          <span>{resetBusy ? tr('Saving...', 'Menyimpan...') : tr('Reset Password', 'Ya, reset password')}</span>
        </button>
      </div>
    </form>
  </ModalDialog>

  <ConfirmDialog
    open={Boolean(disableTarget)}
    title={tr('Disable this account?', 'Nonaktifkan akun ini?')}
    message={tr('Active sessions for this account will end immediately and sign-in will be blocked.', 'Sesi aktif akun ini akan segera diakhiri dan akun tidak bisa masuk lagi.')}
    details={disableTarget
      ? [
          { label: 'Username', value: disableTarget.username },
          { label: tr('Name', 'Nama'), value: disableTarget.display },
        ]
      : []}
    confirmLabel={tr('Disable account', 'Ya, nonaktifkan')}
    busy={disableBusy}
    onConfirm={confirmDisable}
    onCancel={() => {
      if (!disableBusy) disableTarget = null;
    }}
  />

  <ConfirmDialog
    open={Boolean(deleteTarget)}
    title={tr('Permanently delete account?', 'Hapus akun permanen?')}
    message={tr('This action cannot be undone. The account, its private Vault tracks, playlists, favorites, history, tokens, and API keys will be permanently removed.', 'Tindakan ini tidak bisa dibatalkan. Akun, lagu Vault pribadi, playlist, favorit, riwayat, token API, dan key miliknya akan dihapus atau dicabut permanen.')}
    details={deleteTarget
      ? [
          { label: 'Username', value: deleteTarget.username },
          { label: tr('Name', 'Nama'), value: deleteTarget.display },
        ]
      : []}
    confirmLabel={tr('Delete permanently', 'Ya, hapus permanen')}
    busy={deleteBusy}
    onConfirm={confirmDelete}
    onCancel={() => {
      if (!deleteBusy) deleteTarget = null;
    }}
  />
</AppShell>
