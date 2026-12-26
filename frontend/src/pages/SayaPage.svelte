<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import TierBadge from '../components/TierBadge.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { api, apiAssetUrl, ApiError, type ApiKey, type ApiUserUsage } from '../lib/api';
  import { session, signOut, updateSessionUser, setSessionCsrf } from '../lib/session.svelte';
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
  let profileUsername = $state('');
  let profileUsernamePassword = $state('');
  let usernameCheckState = $state<'idle' | 'checking' | 'available' | 'taken' | 'invalid' | 'unchanged' | 'error'>('idle');
  let usernameCheckReason = $state('');
  let usernameCheckTimer: ReturnType<typeof setTimeout> | null = null;
  let usernameCheckGen = 0;
  let savingUsername = $state(false);
  let profileName = $state('');
  let profileBio = $state('');
  let profileEmail = $state('');
  let profileEmailPassword = $state('');
  let emailOtpCode = $state('');
  let emailBusy = $state(false);
  let savingProfile = $state(false);
  let avatarBusy = $state(false);
  let currentPassword = $state('');
  let newPassword = $state('');
  let confirmPassword = $state('');
  let pwOtpCode = $state('');
  let pwCodeBusy = $state(false);
  let pwCodeSentTo = $state('');
  let savingPassword = $state(false);
  // Reset kata sandi inline di halaman profil
  let resetMode = $state<'closed' | 'request' | 'confirm'>('closed');
  let resetEmail = $state('');
  let resetCode = $state('');
  let resetNewPassword = $state('');
  let resetConfirmPassword = $state('');
  let resetInfo = $state('');
  let resetError = $state('');
  let resetBusy = $state(false);
  let resetGen = 0;
  let avatarSrc = $derived(session.user?.avatar_url ? apiAssetUrl(session.user.avatar_url) : '');
  let emailConfigured = $derived(session.server.email_configured === true);
  let requiresPwOtp = $derived(Boolean(session.user?.email_verified && emailConfigured));
  let usernameChanged = $derived(
    Boolean(session.user && profileUsername.trim() !== session.user.username),
  );
  let canSaveUsername = $derived(
    Boolean(
      usernameChanged &&
        (usernameCheckState === 'available' || usernameCheckState === 'unchanged') &&
        profileUsernamePassword.length > 0 &&
        !savingUsername,
    ),
  );
  let needsEmailReauth = $derived(
    Boolean(
      session.user?.email_verified &&
        profileEmail.trim().toLowerCase() !== (session.user?.email ?? '').trim().toLowerCase(),
    ),
  );

  $effect(() => {
    if (!profileInit && session.user) {
      profileUsername = session.user.username ?? '';
      profileName = session.user.display ?? '';
      profileBio = session.user.bio ?? '';
      profileEmail = session.user.email ?? '';
      resetEmail = session.user.email ?? '';
      profileInit = true;
    }
  });

  $effect(() => {
    return () => {
      if (usernameCheckTimer) {
        clearTimeout(usernameCheckTimer);
        usernameCheckTimer = null;
      }
    };
  });

  function onUsernameInput() {
    const val = profileUsername.trim();
    if (usernameCheckTimer) {
      clearTimeout(usernameCheckTimer);
      usernameCheckTimer = null;
    }
    usernameCheckGen += 1;
    const gen = usernameCheckGen;
    usernameCheckReason = '';
    if (!val) {
      usernameCheckState = 'invalid';
      usernameCheckReason = 'Username wajib diisi.';
      return;
    }
    if (session.user && val === session.user.username) {
      usernameCheckState = 'unchanged';
      return;
    }
    usernameCheckState = 'checking';
    usernameCheckTimer = setTimeout(async () => {
      try {
        const res = await api.checkUsernameAvailability(val);
        if (gen !== usernameCheckGen) return;
        if (!res.valid) {
          usernameCheckState = 'invalid';
          usernameCheckReason = res.reason || 'Format username tidak valid.';
        } else if (res.unchanged) {
          usernameCheckState = 'unchanged';
        } else if (res.available) {
          usernameCheckState = 'available';
        } else {
          usernameCheckState = 'taken';
          usernameCheckReason = res.reason || 'Username sudah dipakai.';
        }
      } catch (err) {
        if (gen !== usernameCheckGen) return;
        usernameCheckState = 'error';
        usernameCheckReason =
          err instanceof ApiError ? err.detail || err.message : 'Gagal memeriksa ketersediaan username.';
      }
    }, 350);
  }

  async function saveUsername(event: SubmitEvent) {
    event.preventDefault();
    if (!canSaveUsername) return;
    if (usernameCheckTimer) {
      clearTimeout(usernameCheckTimer);
      usernameCheckTimer = null;
    }
    savingUsername = true;
    try {
      const res = await api.changeUsername({
        username: profileUsername.trim(),
        current_password: profileUsernamePassword,
      });
      updateSessionUser(res.user);
      profileUsername = res.user.username;
      profileUsernamePassword = '';
      usernameCheckState = 'unchanged';
      usernameCheckReason = '';
      showToast(`Username berhasil diubah menjadi ${res.user.username}.`, 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengubah username.', 'error');
    } finally {
      savingUsername = false;
    }
  }

  function openInlineReset() {
    resetGen += 1;
    resetMode = 'request';
    resetEmail = session.user?.email ?? '';
    resetCode = '';
    resetNewPassword = '';
    resetConfirmPassword = '';
    resetInfo = '';
    resetError = '';
  }

  function closeInlineReset() {
    resetGen += 1;
    resetBusy = false;
    resetMode = 'closed';
    resetCode = '';
    resetNewPassword = '';
    resetConfirmPassword = '';
    resetInfo = '';
    resetError = '';
  }

  async function submitInlineResetRequest(event: SubmitEvent) {
    event.preventDefault();
    if (resetBusy) return;
    const target = resetEmail.trim();
    if (!target || !target.includes('@')) {
      resetError = 'Masukkan alamat email yang valid.';
      return;
    }
    const gen = ++resetGen;
    resetBusy = true;
    resetError = '';
    resetInfo = '';
    try {
      const res = await api.requestPasswordReset(target);
      if (gen !== resetGen) return;
      resetInfo = res.message || 'Jika email terdaftar dan terverifikasi, kode reset telah dikirim.';
      resetMode = 'confirm';
    } catch (err) {
      if (gen !== resetGen) return;
      resetError = err instanceof ApiError ? err.detail || err.message : 'Gagal mengirim kode reset.';
    } finally {
      if (gen === resetGen) resetBusy = false;
    }
  }

  async function submitInlineResetConfirm(event: SubmitEvent) {
    event.preventDefault();
    if (resetBusy) return;
    if (resetCode.trim().length !== 6) {
      resetError = 'Masukkan kode reset 6 digit.';
      return;
    }
    if (resetNewPassword.length < 8) {
      resetError = 'Kata sandi baru minimal 8 karakter.';
      return;
    }
    if (resetNewPassword !== resetConfirmPassword) {
      resetError = 'Konfirmasi kata sandi tidak cocok.';
      return;
    }
    const gen = ++resetGen;
    resetBusy = true;
    resetError = '';
    try {
      await api.confirmPasswordReset({
        email: resetEmail.trim(),
        code: resetCode.trim(),
        new_password: resetNewPassword,
      });
      if (gen !== resetGen) return;
      await signOut();
      showToast('Kata sandi berhasil direset. Silakan masuk kembali dengan kata sandi baru.', 'success');
      navigate('/masuk', { replace: true });
    } catch (err) {
      if (gen !== resetGen) return;
      resetError = err instanceof ApiError ? err.detail || err.message : 'Kode reset tidak valid atau kedaluwarsa.';
    } finally {
      if (gen === resetGen) resetBusy = false;
    }
  }

  async function saveProfile(event: SubmitEvent) {
    event.preventDefault();
    if (savingProfile) return;
    savingProfile = true;
    try {
      if (needsEmailReauth && !profileEmailPassword) {
        showToast('Masukkan kata sandi saat ini untuk mengubah atau menghapus email terverifikasi.', 'warning');
        return;
      }
      const res = await api.updateProfile({
        display_name: profileName.trim(),
        bio: profileBio.trim(),
        email: profileEmail.trim(),
        current_password: needsEmailReauth ? profileEmailPassword : undefined,
      });
      profileEmailPassword = '';
      updateSessionUser(res.user);
      if (res.verification_sent && res.pending_email) {
        profileEmail = res.user.email ?? '';
        emailOtpCode = '';
        showToast(`Kode verifikasi dikirim ke ${res.pending_email}.`, 'info');
      } else {
        showToast('Profil disimpan.', 'success');
      }
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan profil.', 'error');
    } finally {
      savingProfile = false;
    }
  }

  async function sendEmailVerification(target?: string) {
    if (emailBusy) return;
    emailBusy = true;
    try {
      const res = await api.requestEmailBind(target?.trim() || undefined);
      updateSessionUser(res.user);
      showToast(`Kode verifikasi dikirim ke ${res.pending_email}.`, 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengirim kode verifikasi.', 'error');
    } finally {
      emailBusy = false;
    }
  }

  async function confirmPendingEmail() {
    if (emailBusy) return;
    const code = emailOtpCode.trim();
    if (code.length !== 6) {
      showToast('Masukkan kode verifikasi 6 digit.', 'warning');
      return;
    }
    emailBusy = true;
    try {
      const res = await api.confirmEmailBind(code);
      updateSessionUser(res.user);
      profileEmail = res.user.email ?? '';
      emailOtpCode = '';
      showToast('Email berhasil diverifikasi.', 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Kode verifikasi salah atau kedaluwarsa.', 'error');
    } finally {
      emailBusy = false;
    }
  }

  async function cancelPendingEmail() {
    if (emailBusy) return;
    emailBusy = true;
    try {
      const res = await api.cancelPendingEmail();
      updateSessionUser(res.user);
      emailOtpCode = '';
      showToast('Permintaan perubahan email dibatalkan.', 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal membatalkan email tertunda.', 'error');
    } finally {
      emailBusy = false;
    }
  }

  async function sendPasswordChangeCode() {
    if (pwCodeBusy) return;
    pwCodeBusy = true;
    try {
      const res = await api.requestPasswordChangeCode();
      pwCodeSentTo = res.email_masked || session.user?.email || '';
      showToast(`Kode konfirmasi dikirim ke ${pwCodeSentTo}.`, 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengirim kode konfirmasi.', 'error');
    } finally {
      pwCodeBusy = false;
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
    if (requiresPwOtp && pwOtpCode.trim().length !== 6) {
      showToast('Masukkan kode konfirmasi 6 digit dari email Anda.', 'warning');
      return;
    }
    savingPassword = true;
    try {
      const res = await api.changePassword({
        current_password: currentPassword,
        new_password: newPassword,
        code: requiresPwOtp ? pwOtpCode.trim() : undefined,
      });
      if (res.csrf) setSessionCsrf(res.csrf);
      currentPassword = '';
      newPassword = '';
      confirmPassword = '';
      pwOtpCode = '';
      pwCodeSentTo = '';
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
        <span class="cell-key">{session.user?.username}</span>
        {#if session.user?.id}
          · <span class="cell-key" title="User ID permanen">ID {session.user.id}</span>
        {/if}.
      </p>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <a class="btn btn--primary" href="/app/paket" onclick={(e) => linkClick(e, '/app/paket')}>
        <Icon name="verified_user" size={15} />
        <span>Paket &amp; Donasi</span>
      </a>
      <button type="button" class="btn btn--secondary" onclick={handleLogout}>
        <Icon name="logout" size={15} />
        <span>Keluar</span>
      </button>
      <a
        class="btn btn--primary"
        href="/app/saya/key"
        onclick={(e) => linkClick(e, '/app/saya/key')}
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
      <form class="auth__form" onsubmit={saveUsername} novalidate style="margin-bottom:14px;padding-bottom:14px;border-bottom:1px solid var(--border);">
        <div class="field">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">
            <label class="field__label" for="profile-username">Username</label>
            <div style="display:flex;align-items:center;gap:6px;">
              {#if session.user?.id}
                <span class="t-label-sm muted" style="font-family:var(--font-mono, monospace);">ID: {session.user.id}</span>
              {/if}
              {#if usernameCheckState === 'checking'}
                <Badge label="Mengecek..." tone="neutral" />
              {:else if usernameCheckState === 'available'}
                <Badge label="Tersedia" tone="success" />
              {:else if usernameCheckState === 'taken'}
                <Badge label="Sudah dipakai" tone="error" />
              {:else if usernameCheckState === 'invalid'}
                <Badge label="Tidak valid" tone="error" />
              {:else if usernameCheckState === 'unchanged' && usernameChanged}
                <Badge label="Siap diubah" tone="success" />
              {/if}
            </div>
          </div>
          <div class="input-wrap">
            <input
              class="input"
              id="profile-username"
              type="text"
              maxlength="32"
              bind:value={profileUsername}
              oninput={onUsernameInput}
              autocomplete="username"
            />
          </div>
          {#if usernameCheckReason}
            <p class="t-label-sm" style="margin:4px 0 0;color:var(--error);">{usernameCheckReason}</p>
          {:else}
            <p class="t-label-sm muted" style="margin:4px 0 0;">User ID acak di atas bersifat permanen sehingga username dapat diubah kapan saja.</p>
          {/if}
        </div>
        {#if usernameChanged}
          <div class="field">
            <label class="field__label" for="profile-username-pw">Kata sandi saat ini</label>
            <div class="input-wrap">
              <input
                class="input"
                id="profile-username-pw"
                type="password"
                bind:value={profileUsernamePassword}
                autocomplete="current-password"
                placeholder="Konfirmasi kata sandi untuk mengganti username"
                required
              />
            </div>
          </div>
          <button type="submit" class="btn btn--secondary btn--sm" disabled={!canSaveUsername}>
            <span>{savingUsername ? 'Menyimpan...' : 'Simpan username'}</span>
          </button>
        {/if}
      </form>
      <form class="auth__form" onsubmit={saveProfile} novalidate>
        <div class="field">
          <label class="field__label" for="profile-display">Nama tampilan</label>
          <div class="input-wrap">
            <input class="input" id="profile-display" type="text" bind:value={profileName} maxlength="60" required />
          </div>
        </div>
        <div class="field">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <label class="field__label" for="profile-email">Email</label>
            {#if session.user?.pending_email}
              <Badge label="Menunggu verifikasi" tone="warning" />
            {:else if session.user?.email_verified}
              <Badge label="Terverifikasi" tone="success" />
            {:else if session.user?.email}
              <Badge label="Belum terverifikasi" tone="warning" />
            {/if}
          </div>
          <div class="input-wrap">
            <input class="input" id="profile-email" type="email" bind:value={profileEmail} maxlength="160" />
          </div>
          {#if needsEmailReauth}
            <div class="field" style="margin-top:8px;">
              <label class="field__label" for="profile-email-pw">Kata sandi saat ini</label>
              <div class="input-wrap">
                <input
                  class="input"
                  id="profile-email-pw"
                  type="password"
                  bind:value={profileEmailPassword}
                  autocomplete="current-password"
                  placeholder="Wajib untuk ubah/hapus email terverifikasi"
                  required
                />
              </div>
            </div>
          {/if}
          {#if !emailConfigured}
            <p class="t-label-sm muted" style="margin:4px 0 0;">
              Server email (SMTP) belum dikonfigurasi sehingga penautan email baru belum aktif.
            </p>
          {:else if session.user?.email && !session.user?.email_verified && !session.user?.pending_email}
            <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;margin-top:6px;">
              <span class="t-label-sm muted">Verifikasi email ini agar reset kata sandi aktif.</span>
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                disabled={emailBusy}
                onclick={() => sendEmailVerification(session.user?.email)}
              >
                {emailBusy ? 'Mengirim...' : 'Kirim kode'}
              </button>
            </div>
          {/if}
        </div>
        {#if session.user?.pending_email}
          <div style="padding:12px;border-radius:12px;border:1px solid var(--border);background:var(--surface-low);display:flex;flex-direction:column;gap:8px;">
            <p class="t-body-md" style="margin:0;">
              Masukkan kode 6 digit yang dikirim ke <strong>{session.user.pending_email}</strong>:
            </p>
            <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;">
              <div class="input-wrap" style="flex:1;min-width:140px;">
                <input
                  class="input"
                  type="text"
                  inputmode="numeric"
                  maxlength="6"
                  placeholder="123456"
                  bind:value={emailOtpCode}
                />
              </div>
              <button type="button" class="btn btn--primary btn--sm" disabled={emailBusy} onclick={confirmPendingEmail}>
                Konfirmasi
              </button>
              <button type="button" class="btn btn--secondary btn--sm" disabled={emailBusy} onclick={() => sendEmailVerification(session.user?.pending_email)}>
                Kirim ulang
              </button>
              <button type="button" class="btn btn--ghost btn--sm" disabled={emailBusy} onclick={cancelPendingEmail}>
                Batal
              </button>
            </div>
          </div>
        {/if}
        <div class="field">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <label class="field__label" for="profile-bio">Bio</label>
            <span class="t-label-sm muted">{profileBio.length} / 300</span>
          </div>
          <div class="input-wrap" style="align-items:flex-start;padding-top:10px;padding-bottom:10px;">
            <textarea
              class="input"
              id="profile-bio"
              rows="4"
              bind:value={profileBio}
              maxlength="300"
              style="resize:vertical;min-height:84px;line-height:1.45;"
            ></textarea>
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
          <h2 class="t-title-lg" id="password-title">
            {resetMode === 'closed' ? 'Ganti kata sandi' : 'Reset kata sandi'}
          </h2>
          <p class="t-body-md muted">
            {#if resetMode === 'request'}
              Masukkan email terverifikasi untuk menerima kode reset 6 digit.
            {:else if resetMode === 'confirm'}
              Masukkan kode 6 digit dari email dan buat kata sandi baru.
            {:else}
              Wajib memasukkan kata sandi saat ini.
            {/if}
          </p>
        </div>
      </div>
      {#if resetMode === 'request'}
        <form class="auth__form" onsubmit={submitInlineResetRequest} novalidate>
          {#if resetError}<Alert kind="error" text={resetError} />{/if}
          <div class="field">
            <label class="field__label" for="prof-reset-email">Email terverifikasi</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-email" type="email" bind:value={resetEmail} maxlength="160" required />
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={resetBusy}>
              <span>{resetBusy ? 'Mengirim...' : 'Kirim kode reset'}</span>
            </button>
            <button type="button" class="btn btn--ghost btn--sm" onclick={closeInlineReset}>
              Batal
            </button>
          </div>
        </form>
      {:else if resetMode === 'confirm'}
        <form class="auth__form" onsubmit={submitInlineResetConfirm} novalidate>
          {#if resetInfo}<Alert kind="success" text={resetInfo} />{/if}
          {#if resetError}<Alert kind="error" text={resetError} />{/if}
          <div class="field">
            <label class="field__label" for="prof-reset-code">Kode reset 6 digit</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-code" type="text" inputmode="numeric" maxlength="6" placeholder="123456" bind:value={resetCode} required />
            </div>
          </div>
          <div class="field">
            <label class="field__label" for="prof-reset-new">Kata sandi baru</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-new" type="password" autocomplete="new-password" bind:value={resetNewPassword} required />
            </div>
          </div>
          <div class="field">
            <label class="field__label" for="prof-reset-cfm">Ulangi kata sandi baru</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-cfm" type="password" autocomplete="new-password" bind:value={resetConfirmPassword} required />
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={resetBusy}>
              <span>{resetBusy ? 'Memproses...' : 'Reset kata sandi'}</span>
            </button>
            <button type="button" class="btn btn--secondary btn--sm" disabled={resetBusy} onclick={openInlineReset}>
              Kirim ulang
            </button>
            <button type="button" class="btn btn--ghost btn--sm" onclick={closeInlineReset}>
              Batal
            </button>
          </div>
        </form>
      {:else}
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
          {#if requiresPwOtp}
            <div class="field">
              <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
                <label class="field__label" for="pw-otp">Kode konfirmasi email</label>
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  disabled={pwCodeBusy}
                  onclick={sendPasswordChangeCode}
                >
                  {pwCodeBusy ? 'Mengirim...' : 'Kirim kode ke email'}
                </button>
              </div>
              <div class="input-wrap">
                <input
                  class="input"
                  id="pw-otp"
                  type="text"
                  inputmode="numeric"
                  maxlength="6"
                  placeholder="6 digit kode OTP"
                  bind:value={pwOtpCode}
                  required
                />
              </div>
              {#if pwCodeSentTo}
                <p class="t-label-sm muted" style="margin:4px 0 0;">Kode terkirim ke {pwCodeSentTo} (berlaku 10 menit).</p>
              {/if}
            </div>
          {/if}
          <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={savingPassword}>
              <span>{savingPassword ? 'Memproses...' : 'Ganti kata sandi'}</span>
            </button>
            {#if emailConfigured}
              <button type="button" class="btn btn--ghost btn--sm" onclick={openInlineReset}>
                Lupa kata sandi?
              </button>
            {/if}
          </div>
        </form>
      {/if}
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
          href="/app/saya/key"
          onclick={(e) => linkClick(e, '/app/saya/key')}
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
                    href="/app/saya/key"
                    onclick={(e) => linkClick(e, '/app/saya/key')}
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
                    href="/app/saya/key"
                    onclick={(e) => linkClick(e, '/app/saya/key')}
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
          onAction={() => navigate('/app/saya/key')}
        />
      {/if}
    </section>
  {/if}
</AppShell>
