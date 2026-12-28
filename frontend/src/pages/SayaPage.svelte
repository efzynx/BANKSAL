<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import TierBadge from '../components/TierBadge.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import { api, apiAssetUrl, ApiError } from '../lib/api';
  import { session, signOut, updateSessionUser, setSessionCsrf } from '../lib/session.svelte';
  import { linkClick, navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

  let errorMsg = $state('');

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
  let showUsernamePw = $state(false);
  let showEmailPw = $state(false);
  let savingPassword = $state(false);
  let showCurrentPw = $state(false);
  let showNewPw = $state(false);
  let showConfirmPw = $state(false);
  let showResetNewPw = $state(false);
  let showResetConfirmPw = $state(false);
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
      usernameCheckReason = tr('Username is required.', 'Username wajib diisi.');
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
          usernameCheckReason = res.reason || tr('Invalid username format.', 'Format username tidak valid.');
        } else if (res.unchanged) {
          usernameCheckState = 'unchanged';
        } else if (res.available) {
          usernameCheckState = 'available';
        } else {
          usernameCheckState = 'taken';
          usernameCheckReason = res.reason || tr('Username is already taken.', 'Username sudah dipakai.');
        }
      } catch (err) {
        if (gen !== usernameCheckGen) return;
        usernameCheckState = 'error';
        usernameCheckReason =
          err instanceof ApiError ? err.detail || err.message : tr('Failed to check username availability.', 'Gagal memeriksa ketersediaan username.');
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
      showToast(tr(`Username changed to ${res.user.username}.`, `Username berhasil diubah menjadi ${res.user.username}.`), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to change username.', 'Gagal mengubah username.'), 'error');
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
      resetError = tr('Enter a valid email address.', 'Masukkan alamat email yang valid.');
      return;
    }
    const gen = ++resetGen;
    resetBusy = true;
    resetError = '';
    resetInfo = '';
    try {
      const res = await api.requestPasswordReset(target);
      if (gen !== resetGen) return;
      resetInfo = res.message || tr('If this email is registered and verified, a reset code has been sent.', 'Jika email terdaftar dan terverifikasi, kode reset telah dikirim.');
      resetMode = 'confirm';
    } catch (err) {
      if (gen !== resetGen) return;
      resetError = err instanceof ApiError ? err.detail || err.message : tr('Failed to send reset code.', 'Gagal mengirim kode reset.');
    } finally {
      if (gen === resetGen) resetBusy = false;
    }
  }

  async function submitInlineResetConfirm(event: SubmitEvent) {
    event.preventDefault();
    if (resetBusy) return;
    if (resetCode.trim().length !== 6) {
      resetError = tr('Enter the 6-digit reset code.', 'Masukkan kode reset 6 digit.');
      return;
    }
    if (resetNewPassword.length < 8) {
      resetError = tr('New password must be at least 8 characters.', 'Kata sandi baru minimal 8 karakter.');
      return;
    }
    if (resetNewPassword !== resetConfirmPassword) {
      resetError = tr('Password confirmation does not match.', 'Konfirmasi kata sandi tidak cocok.');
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
      showToast(tr('Password reset successfully. Please sign in with your new password.', 'Kata sandi berhasil direset. Silakan masuk kembali dengan kata sandi baru.'), 'success');
      navigate('/masuk', { replace: true });
    } catch (err) {
      if (gen !== resetGen) return;
      resetError = err instanceof ApiError ? err.detail || err.message : tr('Reset code is invalid or expired.', 'Kode reset tidak valid atau kedaluwarsa.');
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
        showToast(tr('Enter your current password to change or remove a verified email.', 'Masukkan kata sandi saat ini untuk mengubah atau menghapus email terverifikasi.'), 'warning');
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
        showToast(tr(`Verification code sent to ${res.pending_email}.`, `Kode verifikasi dikirim ke ${res.pending_email}.`), 'info');
      } else {
        showToast(tr('Profile saved.', 'Profil disimpan.'), 'success');
      }
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to save profile.', 'Gagal menyimpan profil.'), 'error');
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
      showToast(tr(`Verification code sent to ${res.pending_email}.`, `Kode verifikasi dikirim ke ${res.pending_email}.`), 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to send verification code.', 'Gagal mengirim kode verifikasi.'), 'error');
    } finally {
      emailBusy = false;
    }
  }

  async function confirmPendingEmail() {
    if (emailBusy) return;
    const code = emailOtpCode.trim();
    if (code.length !== 6) {
      showToast(tr('Enter the 6-digit verification code.', 'Masukkan kode verifikasi 6 digit.'), 'warning');
      return;
    }
    emailBusy = true;
    try {
      const res = await api.confirmEmailBind(code);
      updateSessionUser(res.user);
      profileEmail = res.user.email ?? '';
      emailOtpCode = '';
      showToast(tr('Email verified successfully.', 'Email berhasil diverifikasi.'), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Verification code is invalid or expired.', 'Kode verifikasi salah atau kedaluwarsa.'), 'error');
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
      showToast(tr('Email change request cancelled.', 'Permintaan perubahan email dibatalkan.'), 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to cancel pending email.', 'Gagal membatalkan email tertunda.'), 'error');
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
      showToast(tr(`Confirmation code sent to ${pwCodeSentTo}.`, `Kode konfirmasi dikirim ke ${pwCodeSentTo}.`), 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to send confirmation code.', 'Gagal mengirim kode konfirmasi.'), 'error');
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
      showToast(tr('Maximum avatar size is 1 MB.', 'Ukuran avatar maksimal 1 MB.'), 'warning');
      return;
    }
    avatarBusy = true;
    try {
      const res = await api.uploadAvatar(file);
      updateSessionUser(res.user);
      showToast(tr('Avatar updated.', 'Avatar diperbarui.'), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to upload avatar.', 'Gagal mengunggah avatar.'), 'error');
    } finally {
      avatarBusy = false;
    }
  }

  async function removeAvatar() {
    avatarBusy = true;
    try {
      const res = await api.deleteAvatar();
      updateSessionUser(res.user);
      showToast(tr('Avatar removed.', 'Avatar dihapus.'), 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to remove avatar.', 'Gagal menghapus avatar.'), 'error');
    } finally {
      avatarBusy = false;
    }
  }

  async function changePassword(event: SubmitEvent) {
    event.preventDefault();
    if (savingPassword) return;
    if (!currentPassword || !newPassword) {
      showToast(tr('Current and new passwords are required.', 'Kata sandi saat ini dan baru wajib diisi.'), 'warning');
      return;
    }
    if (newPassword.length < 8) {
      showToast(tr('New password must be at least 8 characters.', 'Kata sandi baru minimal 8 karakter.'), 'warning');
      return;
    }
    if (newPassword !== confirmPassword) {
      showToast(tr('New password confirmation does not match.', 'Konfirmasi kata sandi baru tidak cocok.'), 'warning');
      return;
    }
    if (requiresPwOtp && pwOtpCode.trim().length !== 6) {
      showToast(tr('Enter the 6-digit confirmation code from your email.', 'Masukkan kode konfirmasi 6 digit dari email Anda.'), 'warning');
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
      showToast(tr('Password changed successfully.', 'Kata sandi berhasil diganti.'), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to change password.', 'Gagal mengganti kata sandi.'), 'error');
    } finally {
      savingPassword = false;
    }
  }

  async function handleLogout() {
    await signOut();
    navigate('/masuk', { replace: true });
  }
</script>

<AppShell nav="saya" active="saya_profil">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('Profile & Security', 'Profil & Keamanan')} <TierBadge tier={session.user?.tier} /></h1>
      <p class="t-body-lg muted">
        {tr('Manage account identity, verified email, and password for', 'Kelola identitas akun, email terverifikasi, dan kata sandi untuk')}
        <span class="cell-key">@{session.user?.username}</span>
        {#if session.user?.id}
          · <span class="cell-key" title={tr('Permanent User ID', 'User ID permanen')}>ID {session.user.id}</span>
        {/if}.
      </p>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <a class="btn btn--secondary" href="/app/saya/pengaturan" onclick={(e) => linkClick(e, '/app/saya/pengaturan')}>
        <Icon name="tune" size={15} />
        <span>{tr('Settings', 'Pengaturan')}</span>
      </a>
      <button type="button" class="btn btn--ghost" onclick={handleLogout}>
        <Icon name="logout" size={15} />
        <span>{tr('Sign Out', 'Keluar')}</span>
      </button>
    </div>
  </div>

  <Subnav kind="member" active="saya_profil" />

  <div class="portal-split" style="margin-bottom:16px;">
    <section class="card" aria-labelledby="profil-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="profil-title">{tr('Account Profile', 'Profil akun')}</h2>
          <p class="t-body-md muted">{tr('Photo, display name, bio, and email.', 'Foto, nama tampilan, bio, dan email.')}</p>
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
            <span>{avatarBusy ? tr('Processing...', 'Memproses...') : tr('Change Avatar', 'Ganti avatar')}</span>
            <input type="file" accept="image/jpeg,image/png,image/webp" style="display:none" disabled={avatarBusy} onchange={uploadAvatar} />
          </label>
          {#if session.user?.avatar_url}
            <button type="button" class="btn btn--ghost btn--sm" disabled={avatarBusy} onclick={removeAvatar}>
              {tr('Remove Avatar', 'Hapus avatar')}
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
                <Badge label={tr('Checking...', 'Mengecek...')} tone="neutral" />
              {:else if usernameCheckState === 'available'}
                <Badge label={tr('Available', 'Tersedia')} tone="success" />
              {:else if usernameCheckState === 'taken'}
                <Badge label={tr('Already taken', 'Sudah dipakai')} tone="error" />
              {:else if usernameCheckState === 'invalid'}
                <Badge label={tr('Invalid', 'Tidak valid')} tone="error" />
              {:else if usernameCheckState === 'unchanged' && usernameChanged}
                <Badge label={tr('Ready to update', 'Siap diubah')} tone="success" />
              {/if}
            </div>
          </div>
          <input
            class="input"
            id="profile-username"
            type="text"
            maxlength="32"
            bind:value={profileUsername}
            oninput={onUsernameInput}
            autocomplete="username"
            autocorrect="off"
            autocapitalize="none"
            spellcheck="false"
          />
          {#if usernameCheckReason}
            <p class="t-label-sm" style="margin:4px 0 0;color:var(--error);">{usernameCheckReason}</p>
          {:else}
            <p class="t-label-sm muted" style="margin:4px 0 0;">{tr('Your User ID above is permanent, so your username can be changed at any time.', 'User ID acak di atas bersifat permanen sehingga username dapat diubah kapan saja.')}</p>
          {/if}
        </div>
        {#if usernameChanged}
          <div class="field">
            <label class="field__label" for="profile-username-pw">{tr('Current password', 'Kata sandi saat ini')}</label>
            <div class="input-wrap">
              <input
                class="input"
                id="profile-username-pw"
                type={showUsernamePw ? 'text' : 'password'}
                bind:value={profileUsernamePassword}
                autocomplete="current-password"
                placeholder={tr('Confirm password to change username', 'Konfirmasi kata sandi untuk mengganti username')}
                required
              />
              <button type="button" class="input-wrap__action" aria-pressed={showUsernamePw} aria-label={showUsernamePw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showUsernamePw = !showUsernamePw)}>
                <Icon name={showUsernamePw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          <button type="submit" class="btn btn--secondary btn--sm" disabled={!canSaveUsername}>
            <span>{savingUsername ? tr('Saving...', 'Menyimpan...') : tr('Save Username', 'Simpan username')}</span>
          </button>
        {/if}
      </form>
      <form class="auth__form" onsubmit={saveProfile} novalidate>
        <div class="field">
          <label class="field__label" for="profile-display">{tr('Display Name', 'Nama tampilan')}</label>
          <input class="input" id="profile-display" type="text" bind:value={profileName} maxlength="60" required />
        </div>
        <div class="field">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <label class="field__label" for="profile-email">Email</label>
            {#if session.user?.pending_email}
              <Badge label={tr('Pending verification', 'Menunggu verifikasi')} tone="warning" />
            {:else if session.user?.email_verified}
              <Badge label={tr('Verified', 'Terverifikasi')} tone="success" />
            {:else if session.user?.email}
              <Badge label={tr('Unverified', 'Belum terverifikasi')} tone="warning" />
            {/if}
          </div>
          <input
            class="input"
            id="profile-email"
            type="email"
            bind:value={profileEmail}
            maxlength="160"
            autocomplete="email"
            autocorrect="off"
            autocapitalize="none"
            spellcheck="false"
          />
          {#if needsEmailReauth}
            <div class="field" style="margin-top:8px;">
              <label class="field__label" for="profile-email-pw">{tr('Current password', 'Kata sandi saat ini')}</label>
              <div class="input-wrap">
                <input
                  class="input"
                  id="profile-email-pw"
                  type={showEmailPw ? 'text' : 'password'}
                  bind:value={profileEmailPassword}
                  autocomplete="current-password"
                  placeholder={tr('Required to update or remove a verified email', 'Wajib untuk ubah/hapus email terverifikasi')}
                  required
                />
                <button type="button" class="input-wrap__action" aria-pressed={showEmailPw} aria-label={showEmailPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showEmailPw = !showEmailPw)}>
                  <Icon name={showEmailPw ? 'visibility_off' : 'visibility'} size={16} />
                </button>
              </div>
            </div>
          {/if}
          {#if !emailConfigured}
            <p class="t-label-sm muted" style="margin:4px 0 0;">
              {tr('Email delivery (SMTP) is not configured yet, so binding new emails is currently disabled.', 'Server email (SMTP) belum dikonfigurasi sehingga penautan email baru belum aktif.')}
            </p>
          {:else if session.user?.email && !session.user?.email_verified && !session.user?.pending_email}
            <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;margin-top:6px;">
              <span class="t-label-sm muted">{tr('Verify this email to enable password resets.', 'Verifikasi email ini agar reset kata sandi aktif.')}</span>
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                disabled={emailBusy}
                onclick={() => sendEmailVerification(session.user?.email)}
              >
                {emailBusy ? tr('Sending...', 'Mengirim...') : tr('Send Code', 'Kirim kode')}
              </button>
            </div>
          {/if}
        </div>
        {#if session.user?.pending_email}
          <div style="padding:12px;border-radius:12px;border:1px solid var(--border);background:var(--surface-low);display:flex;flex-direction:column;gap:8px;">
            <p class="t-body-md" style="margin:0;">
              {tr('Enter the 6-digit code sent to', 'Masukkan kode 6 digit yang dikirim ke')} <strong>{session.user.pending_email}</strong>:
            </p>
            <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center;">
              <input
                class="input"
                type="text"
                inputmode="numeric"
                autocomplete="one-time-code"
                maxlength="6"
                placeholder="123456"
                bind:value={emailOtpCode}
                style="flex:1;min-width:140px;"
              />
              <button type="button" class="btn btn--primary btn--sm" disabled={emailBusy} onclick={confirmPendingEmail}>
                {tr('Confirm', 'Konfirmasi')}
              </button>
              <button type="button" class="btn btn--secondary btn--sm" disabled={emailBusy} onclick={() => sendEmailVerification(session.user?.pending_email)}>
                {tr('Resend', 'Kirim ulang')}
              </button>
              <button type="button" class="btn btn--ghost btn--sm" disabled={emailBusy} onclick={cancelPendingEmail}>
                {tr('Cancel', 'Batal')}
              </button>
            </div>
          </div>
        {/if}
        <div class="field">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <label class="field__label" for="profile-bio">Bio</label>
            <span class="t-label-sm muted">{profileBio.length} / 300</span>
          </div>
          <textarea
            class="input"
            id="profile-bio"
            rows="4"
            bind:value={profileBio}
            maxlength="300"
          ></textarea>
        </div>
        <button type="submit" class="btn btn--primary btn--sm" disabled={savingProfile}>
          <span>{savingProfile ? tr('Saving...', 'Menyimpan...') : tr('Save Profile', 'Simpan profil')}</span>
        </button>
      </form>
    </section>

    <section class="card" aria-labelledby="password-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="password-title">
            {resetMode === 'closed' ? tr('Change Password', 'Ganti kata sandi') : tr('Reset Password', 'Reset kata sandi')}
          </h2>
          <p class="t-body-md muted">
            {#if resetMode === 'request'}
              {tr('Enter your verified email to receive a 6-digit reset code.', 'Masukkan email terverifikasi untuk menerima kode reset 6 digit.')}
            {:else if resetMode === 'confirm'}
              {tr('Enter the 6-digit code from your email and choose a new password.', 'Masukkan kode 6 digit dari email dan buat kata sandi baru.')}
            {:else}
              {tr('Requires your current password.', 'Wajib memasukkan kata sandi saat ini.')}
            {/if}
          </p>
        </div>
      </div>
      {#if resetMode === 'request'}
        <form class="auth__form" onsubmit={submitInlineResetRequest} novalidate>
          {#if resetError}<Alert kind="error" text={resetError} />{/if}
          <div class="field">
            <label class="field__label" for="prof-reset-email">{tr('Verified email', 'Email terverifikasi')}</label>
            <input class="input" id="prof-reset-email" type="email" autocomplete="email" autocorrect="off" autocapitalize="none" spellcheck="false" bind:value={resetEmail} maxlength="160" required />
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={resetBusy}>
              <span>{resetBusy ? tr('Sending...', 'Mengirim...') : tr('Send Reset Code', 'Kirim kode reset')}</span>
            </button>
            <button type="button" class="btn btn--ghost btn--sm" onclick={closeInlineReset}>
              {tr('Cancel', 'Batal')}
            </button>
          </div>
        </form>
      {:else if resetMode === 'confirm'}
        <form class="auth__form" onsubmit={submitInlineResetConfirm} novalidate>
          {#if resetInfo}<Alert kind="success" text={resetInfo} />{/if}
          {#if resetError}<Alert kind="error" text={resetError} />{/if}
          <div class="field">
            <label class="field__label" for="prof-reset-code">{tr('6-digit reset code', 'Kode reset 6 digit')}</label>
            <input class="input" id="prof-reset-code" type="text" inputmode="numeric" autocomplete="one-time-code" maxlength="6" placeholder="123456" bind:value={resetCode} required />
          </div>
          <div class="field">
            <label class="field__label" for="prof-reset-new">{tr('New password', 'Kata sandi baru')}</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-new" type={showResetNewPw ? 'text' : 'password'} autocomplete="new-password" bind:value={resetNewPassword} required />
              <button type="button" class="input-wrap__action" aria-pressed={showResetNewPw} aria-label={showResetNewPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showResetNewPw = !showResetNewPw)}>
                <Icon name={showResetNewPw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          <div class="field">
            <label class="field__label" for="prof-reset-cfm">{tr('Confirm new password', 'Ulangi kata sandi baru')}</label>
            <div class="input-wrap">
              <input class="input" id="prof-reset-cfm" type={showResetConfirmPw ? 'text' : 'password'} autocomplete="new-password" bind:value={resetConfirmPassword} required />
              <button type="button" class="input-wrap__action" aria-pressed={showResetConfirmPw} aria-label={showResetConfirmPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showResetConfirmPw = !showResetConfirmPw)}>
                <Icon name={showResetConfirmPw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={resetBusy}>
              <span>{resetBusy ? tr('Processing...', 'Memproses...') : tr('Reset Password', 'Reset kata sandi')}</span>
            </button>
            <button type="button" class="btn btn--secondary btn--sm" disabled={resetBusy} onclick={openInlineReset}>
              {tr('Resend', 'Kirim ulang')}
            </button>
            <button type="button" class="btn btn--ghost btn--sm" onclick={closeInlineReset}>
              {tr('Cancel', 'Batal')}
            </button>
          </div>
        </form>
      {:else}
        <form class="auth__form" onsubmit={changePassword} novalidate>
          <div class="field">
            <label class="field__label" for="pw-current">{tr('Current password', 'Kata sandi saat ini')}</label>
            <div class="input-wrap">
              <input class="input" id="pw-current" type={showCurrentPw ? 'text' : 'password'} bind:value={currentPassword} autocomplete="current-password" required />
              <button type="button" class="input-wrap__action" aria-pressed={showCurrentPw} aria-label={showCurrentPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showCurrentPw = !showCurrentPw)}>
                <Icon name={showCurrentPw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          <div class="field">
            <label class="field__label" for="pw-new">{tr('New password', 'Kata sandi baru')}</label>
            <div class="input-wrap">
              <input class="input" id="pw-new" type={showNewPw ? 'text' : 'password'} bind:value={newPassword} autocomplete="new-password" required />
              <button type="button" class="input-wrap__action" aria-pressed={showNewPw} aria-label={showNewPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showNewPw = !showNewPw)}>
                <Icon name={showNewPw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          <div class="field">
            <label class="field__label" for="pw-confirm">{tr('Confirm new password', 'Ulangi kata sandi baru')}</label>
            <div class="input-wrap">
              <input class="input" id="pw-confirm" type={showConfirmPw ? 'text' : 'password'} bind:value={confirmPassword} autocomplete="new-password" required />
              <button type="button" class="input-wrap__action" aria-pressed={showConfirmPw} aria-label={showConfirmPw ? tr('Hide password', 'Sembunyikan sandi') : tr('Show password', 'Tampilkan sandi')} onclick={() => (showConfirmPw = !showConfirmPw)}>
                <Icon name={showConfirmPw ? 'visibility_off' : 'visibility'} size={16} />
              </button>
            </div>
          </div>
          {#if requiresPwOtp}
            <div class="field">
              <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
                <label class="field__label" for="pw-otp">{tr('Email confirmation code', 'Kode konfirmasi email')}</label>
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  disabled={pwCodeBusy}
                  onclick={sendPasswordChangeCode}
                >
                  {pwCodeBusy ? tr('Sending...', 'Mengirim...') : tr('Send Code to Email', 'Kirim kode ke email')}
                </button>
              </div>
              <input
                class="input"
                id="pw-otp"
                type="text"
                inputmode="numeric"
                autocomplete="one-time-code"
                maxlength="6"
                placeholder={tr('6-digit OTP code', '6 digit kode OTP')}
                bind:value={pwOtpCode}
                required
              />
              {#if pwCodeSentTo}
                <p class="t-label-sm muted" style="margin:4px 0 0;">{tr(`Code sent to ${pwCodeSentTo} (valid for 10 minutes).`, `Kode terkirim ke ${pwCodeSentTo} (berlaku 10 menit).`)}</p>
              {/if}
            </div>
          {/if}
          <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;">
            <button type="submit" class="btn btn--primary btn--sm" disabled={savingPassword}>
              <span>{savingPassword ? tr('Processing...', 'Memproses...') : tr('Change Password', 'Ganti kata sandi')}</span>
            </button>
            {#if emailConfigured}
              <button type="button" class="btn btn--ghost btn--sm" onclick={openInlineReset}>
                {tr('Forgot password?', 'Lupa kata sandi?')}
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
</AppShell>
