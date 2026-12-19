<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import TierBadge from '../components/TierBadge.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { api, apiAssetUrl, ApiError, type ApiKey, type ApiUserUsage } from '../lib/api';
  import { session, signOut, updateSessionUser } from '../lib/session.svelte';
  import { linkClick, navigate } from '../lib/router.svelte';
  import { rp, gb } from '../lib/format';
  import { showToast } from '../lib/toast.svelte';

  let loading = $state(true);
  let errorMsg = $state('');
  let keys = $state<ApiKey[]>([]);
  let usage = $state<ApiUserUsage>({
    tracks_today: 0,
    bytes_today: 0,
    key_count: 0,
    active_count: 0,
  });

  // Profil akun
  let profileInit = false;
  let profileName = $state('');
  let profileBio = $state('');
  let profileEmail = $state('');
  let savingProfile = $state(false);
  let avatarBusy = $state(false);
  let currentPassword = $state('');
  let newPassword = $state('');
  let confirmPassword = $state('');
  let savingPassword = $state(false);
  let avatarSrc = $derived(session.user?.avatar_url ? apiAssetUrl(session.user.avatar_url) : '');

  $effect(() => {
    if (!profileInit && session.user) {
      profileName = session.user.display ?? '';
      profileBio = session.user.bio ?? '';
      profileEmail = session.user.email ?? '';
      profileInit = true;
    }
  });

  async function saveProfile(event: SubmitEvent) {
    event.preventDefault();
    if (savingProfile) return;
    savingProfile = true;
    try {
      const res = await api.updateProfile({
        display_name: profileName.trim(),
        bio: profileBio.trim(),
        email: profileEmail.trim(),
      });
      updateSessionUser(res.user);
      showToast('Profil disimpan.', 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan profil.', 'error');
    } finally {
      savingProfile = false;
    }
  }

  async function uploadAvatar(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    if (file.size > 1024 * 1024) {
      showToast('Ukuran avatar maksimal 1 MB.', 'warning');
      return;
    }
    avatarBusy = true;
    try {
      const res = await api.uploadAvatar(file);
      updateSessionUser(res.user);
      showToast('Avatar diperbarui.', 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengunggah avatar.', 'error');
    } finally {
      avatarBusy = false;
    }
  }

  async function removeAvatar() {
    avatarBusy = true;
    try {
      const res = await api.deleteAvatar();
      updateSessionUser(res.user);
      showToast('Avatar dihapus.', 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus avatar.', 'error');
    } finally {
      avatarBusy = false;
    }
  }

  async function changePassword(event: SubmitEvent) {
    event.preventDefault();
    if (savingPassword) return;
    if (!currentPassword || !newPassword) {
      showToast('Kata sandi saat ini dan baru wajib diisi.', 'warning');
      return;
    }
    if (newPassword.length < 8) {
      showToast('Kata sandi baru minimal 8 karakter.', 'warning');
      return;
    }
    if (newPassword !== confirmPassword) {
      showToast('Konfirmasi kata sandi baru tidak cocok.', 'warning');
      return;
    }
    savingPassword = true;
    try {
      await api.changePassword({ current_password: currentPassword, new_password: newPassword });
      currentPassword = '';
      newPassword = '';
      confirmPassword = '';
      showToast('Kata sandi berhasil diganti.', 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengganti kata sandi.', 'error');
    } finally {
      savingPassword = false;
    }
  }

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const data = await api.listKeys({ scope: 'mine' });
      keys = data.keys;
      usage = data.usage ?? {
        tracks_today: 0,
        bytes_today: 0,
        key_count: data.keys.length,
        active_count: data.keys.filter((k) => k.status === 'aktif').length,
      };
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : 'Gagal memuat ringkasan akun.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });

  async function handleLogout() {
    await signOut();
    navigate('/masuk', { replace: true });
  }
</script>

<AppShell nav="saya" active="saya">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Halo, {session.user?.display || session.user?.username} <TierBadge tier={session.user?.tier} /></h1>
      <p class="t-body-lg muted">
        Key dan pemakaian hari ini untuk akun
        <span class="cell-key">{session.user?.username}</span>.
      </p>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <button type="button" class="btn btn--secondary" onclick={handleLogout}>
        <Icon name="logout" size={15} />
        <span>Keluar</span>
      </button>
      <a
        class="btn btn--primary"
        href="/saya/key"
        onclick={(e) => linkClick(e, '/saya/key')}
      >
        <Icon name="add" size={15} />
        <span>Buat key</span>
      </a>
    </div>
  </div>

  <Subnav kind="member" active="saya" />

  <div class="portal-split" style="margin-bottom:16px;">
    <section class="card" aria-labelledby="profil-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="profil-title">Profil akun</h2>
          <p class="t-body-md muted">Foto, nama tampilan, bio, dan email.</p>
        </div>
      </div>
      <div style="display:flex;gap:16px;align-items:center;flex-wrap:wrap;margin-bottom:14px;">
        <div style="width:64px;height:64px;border-radius:50%;overflow:hidden;background:var(--surface-low);display:flex;align-items:center;justify-content:center;font-weight:700;font-size:1.4rem;">
          {#if avatarSrc}
            <img src={avatarSrc} alt="Avatar" style="width:100%;height:100%;object-fit:cover;" />
          {:else}
            {(session.user?.display || session.user?.username || 'U').slice(0, 1).toUpperCase()}
          {/if}
        </div>
        <div style="display:flex;gap:8px;flex-wrap:wrap;">
          <label class="btn btn--secondary btn--sm">
            <Icon name="upload" size={14} />
            <span>{avatarBusy ? 'Memproses...' : 'Ganti avatar'}</span>
            <input type="file" accept="image/jpeg,image/png,image/webp" style="display:none" disabled={avatarBusy} onchange={uploadAvatar} />
          </label>
          {#if session.user?.avatar_url}
            <button type="button" class="btn btn--ghost btn--sm" disabled={avatarBusy} onclick={removeAvatar}>
              Hapus avatar
            </button>
          {/if}
        </div>
      </div>
      <form class="auth__form" onsubmit={saveProfile} novalidate>
        <div class="field">
          <label class="field__label" for="profile-display">Nama tampilan</label>
          <div class="input-wrap">
            <input class="input" id="profile-display" type="text" bind:value={profileName} maxlength="60" required />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="profile-email">Email</label>
          <div class="input-wrap">
            <input class="input" id="profile-email" type="email" bind:value={profileEmail} maxlength="160" />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="profile-bio">Bio</label>
          <div class="input-wrap">
            <input class="input" id="profile-bio" type="text" bind:value={profileBio} maxlength="240" />
          </div>
        </div>
        <button type="submit" class="btn btn--primary btn--sm" disabled={savingProfile}>
          <span>{savingProfile ? 'Menyimpan...' : 'Simpan profil'}</span>
        </button>
      </form>
    </section>

    <section class="card" aria-labelledby="password-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="password-title">Ganti kata sandi</h2>
          <p class="t-body-md muted">Wajib memasukkan kata sandi saat ini.</p>
        </div>
      </div>
      <form class="auth__form" onsubmit={changePassword} novalidate>
        <div class="field">
          <label class="field__label" for="pw-current">Kata sandi saat ini</label>
          <div class="input-wrap">
            <input class="input" id="pw-current" type="password" bind:value={currentPassword} autocomplete="current-password" required />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="pw-new">Kata sandi baru</label>
          <div class="input-wrap">
            <input class="input" id="pw-new" type="password" bind:value={newPassword} autocomplete="new-password" required />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="pw-confirm">Ulangi kata sandi baru</label>
          <div class="input-wrap">
            <input class="input" id="pw-confirm" type="password" bind:value={confirmPassword} autocomplete="new-password" required />
          </div>
        </div>
        <button type="submit" class="btn btn--primary btn--sm" disabled={savingPassword}>
          <span>{savingPassword ? 'Memproses...' : 'Ganti kata sandi'}</span>
        </button>
      </form>
    </section>
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">Memuat ringkasan akun...</div>
  {:else}
    <div class="kpi-row kpi-row--4">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Key aktif</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(usage.active_count)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Total key</span>
          <span class="icon-tile icon-tile--sm"><Icon name="key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(usage.key_count)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Track hari ini</span>
          <span class="icon-tile icon-tile--sm"><Icon name="graphic_eq" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(usage.tracks_today)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Data hari ini</span>
          <span class="icon-tile icon-tile--sm"><Icon name="bar_chart" size={16} /></span>
        </div>
        <span class="kpi__value">{gb(usage.bytes_today)} GB</span>
      </div>
    </div>

    <section class="card" class:card--flush={keys.length > 0} aria-labelledby="saya-key-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="saya-key-title">Key saya</h2>
          <p class="t-body-md muted">
            {rp(usage.active_count)} aktif dari {rp(usage.key_count)} key · pemakaian dihitung per akun, reset 00.00 WIB.
          </p>
        </div>
        <a
          class="btn btn--secondary btn--sm"
          href="/saya/key"
          onclick={(e) => linkClick(e, '/saya/key')}
        >
          Kelola
        </a>
      </div>

      {#if keys.length > 0}
        <table class="keys-table">
          <caption>Key milik {session.user?.display}</caption>
          <thead>
            <tr>
              <th scope="col">Nama Addon</th>
              <th scope="col">Key</th>
              <th scope="col">Status</th>
              <th scope="col">Kedaluwarsa</th>
              <th scope="col">Aksi</th>
            </tr>
          </thead>
          <tbody>
            {#each keys as k (k.id)}
              <tr>
                <td><span class="cell-name">{k.name}</span></td>
                <td><span class="cell-key">{k.masked}</span></td>
                <td><Badge label={k.status_label} tone={k.tone} /></td>
                <td><span class="t-body-md">{k.expires_label}</span></td>
                <td>
                  <a
                    class="t-label-sm accent-ink"
                    href="/saya/key"
                    onclick={(e) => linkClick(e, '/saya/key')}
                  >
                    Kelola
                  </a>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>

        <ul class="keys-cards">
          {#each keys as k (k.id)}
            <li class="key-card">
              <div class="key-card__head">
                <span class="key-card__name">{k.name}</span>
                <Badge label={k.status_label} tone={k.tone} small />
              </div>
              <span class="key-card__key">{k.masked}</span>
              <div class="key-card__foot">
                <span class="key-card__meta">
                  <span class="t-label-sm muted">Berlaku sampai {k.expires_label}</span>
                  <span class="t-label-sm muted">{k.quota_text}</span>
                </span>
                <span class="key-card__actions">
                  <a
                    class="btn btn--secondary btn--sm"
                    href="/saya/key"
                    onclick={(e) => linkClick(e, '/saya/key')}
                  >
                    Kelola
                  </a>
                </span>
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <EmptyState
          icon="inbox"
          title="Belum ada key"
          text="Buat key pertama untuk memasang addon di pemutar eksternal. Kode key tampil sekali saat dibuat."
          actionLabel="Buat key"
          actionIcon="add"
          onAction={() => navigate('/saya/key')}
        />
      {/if}
    </section>
  {/if}
</AppShell>
