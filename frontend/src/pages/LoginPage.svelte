<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import BrandLogo from '../components/BrandLogo.svelte';
  import Alert from '../components/Alert.svelte';
  import LangSwitcher from '../components/LangSwitcher.svelte';
  import { api, ApiError } from '../lib/api';
  import { tr } from '../lib/i18n.svelte';
  import { session, signIn, addAccount, dashboardPath } from '../lib/session.svelte';
  import { resetStorageJobStore, resumeStorageJob } from '../lib/storageJob.svelte';
  import { resetStorageUploadStore } from '../lib/storageUpload.svelte';
  import { resetPlayer } from '../lib/player.svelte';
  import { navigate, linkClick, normalizeAppNext } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  let {
    closedRegistrationNotice = false,
    addAccountMode = false,
  }: { closedRegistrationNotice?: boolean; addAccountMode?: boolean } = $props();

  let backUrl = $derived.by(() => {
    const sp = new URLSearchParams(typeof window !== 'undefined' ? window.location.search : '');
    return normalizeAppNext(sp.get('next')) ?? dashboardPath();
  });

  let registerHref = $derived(
    addAccountMode ? `/daftar?add=1&next=${encodeURIComponent(backUrl)}` : '/daftar',
  );

  let username = $state('');
  let password = $state('');
  let reveal = $state(false);
  let busy = $state(false);
  let errorMsg = $state('');
  let retrySeconds = $state(0);

  // Mode lupa kata sandi (2 langkah via OTP email terverifikasi)
  let resetMode = $state<'none' | 'request' | 'confirm'>('none');
  let resetEmail = $state('');
  let resetCode = $state('');
  let resetNewPassword = $state('');
  let resetConfirmPassword = $state('');
  let resetBusy = $state(false);
  let resetInfo = $state('');
  let resetError = $state('');

  function openReset() {
    resetMode = 'request';
    resetError = '';
    resetInfo = '';
    resetCode = '';
    resetNewPassword = '';
    resetConfirmPassword = '';
  }

  function closeReset() {
    resetMode = 'none';
    resetError = '';
    resetInfo = '';
  }

  async function handleResetRequest(event: SubmitEvent) {
    event.preventDefault();
    if (resetBusy) return;
    const em = resetEmail.trim();
    if (!em) {
      resetError = tr('Please enter your verified email address.', 'Masukkan alamat email yang terverifikasi.');
      return;
    }
    resetBusy = true;
    resetError = '';
    resetInfo = '';
    try {
      const res = await api.requestPasswordReset(em);
      resetInfo = res.message || tr(
        'If this email is registered and verified, a reset code has been sent.',
        'Jika email terdaftar dan terverifikasi, kode reset telah dikirim.',
      );
      resetMode = 'confirm';
    } catch (err) {
      resetError = err instanceof ApiError ? err.detail || err.message : tr('Failed to send reset code.', 'Gagal mengirim kode reset.');
    } finally {
      resetBusy = false;
    }
  }

  async function handleResetConfirm(event: SubmitEvent) {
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
      resetError = tr('New password confirmation does not match.', 'Konfirmasi kata sandi baru tidak cocok.');
      return;
    }
    resetBusy = true;
    resetError = '';
    try {
      await api.confirmPasswordReset({
        email: resetEmail.trim(),
        code: resetCode.trim(),
        new_password: resetNewPassword,
      });
      resetMode = 'none';
      resetInfo = '';
      errorMsg = '';
      password = '';
      resetCode = '';
      resetNewPassword = '';
      resetConfirmPassword = '';
      closedRegistrationNotice = false;
      infoBanner = tr(
        'Password reset successfully. Please sign in with your new password.',
        'Kata sandi berhasil direset. Silakan masuk dengan kata sandi baru.',
      );
    } catch (err) {
      resetError = err instanceof ApiError ? err.detail || err.message : tr('Invalid or expired reset code.', 'Kode reset salah atau kedaluwarsa.');
    } finally {
      resetBusy = false;
    }
  }

  let infoBanner = $state('');

  $effect(() => {
    if (retrySeconds <= 0) return;
    const t = setInterval(() => {
      retrySeconds = Math.max(0, retrySeconds - 1);
      if (retrySeconds === 0) {
        errorMsg = '';
      }
    }, 1000);
    return () => clearInterval(t);
  });

  function formatCountdown(secs: number): string {
    const m = Math.floor(secs / 60);
    const s = secs % 60;
    if (m > 0) return tr(`${m} min ${s} sec`, `${m} menit ${s} detik`);
    return tr(`${s} sec`, `${s} detik`);
  }

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (busy || retrySeconds > 0) return;

    const u = username.trim();
    if (!u || !password) {
      errorMsg = tr('Username and password are required.', 'Username dan kata sandi wajib diisi.');
      return;
    }

    busy = true;
    errorMsg = '';
    try {
      const sp = new URLSearchParams(window.location.search);
      const safeNext = normalizeAppNext(sp.get('next')) ?? dashboardPath();
      if (addAccountMode) {
        const res = await addAccount(u, password);
        resetStorageJobStore();
        resetStorageUploadStore();
        resetPlayer();
        if (res.user?.role === 'owner') {
          void resumeStorageJob();
        }
        showToast(tr(`Account @${res.user?.username || u} added.`, `Akun @${res.user?.username || u} ditambahkan.`), 'success');
        const target =
          res.user?.role !== 'owner' &&
          (safeNext === '/app/admin' || safeNext.startsWith('/app/admin/'))
            ? dashboardPath()
            : safeNext;
        navigate(target, { replace: true });
      } else {
        await signIn(u, password);
        navigate(safeNext, { replace: true });
      }
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429) {
          retrySeconds = err.retryAfter ?? 60;
          errorMsg = tr(
            `Too many failed attempts. Try again in ${formatCountdown(retrySeconds)}.`,
            `Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`,
          );
        } else if (err.status === 401) {
          errorMsg = tr('Invalid username or password.', 'Username atau kata sandi salah.');
        } else if (err.status === 409) {
          errorMsg = err.detail || tr('Maximum accounts per session reached.', 'Batas jumlah akun per sesi telah tercapai.');
        } else {
          errorMsg = err.detail || tr('Sign in failed. Please try again.', 'Gagal masuk. Coba lagi.');
        }
      } else {
        errorMsg = tr('Sign in failed. Check your server connection.', 'Gagal masuk. Periksa koneksi server.');
      }
    } finally {
      busy = false;
    }
  }
</script>

<main class="auth" id="main">
  <div style="display:flex;align-items:center;justify-content:space-between;width:min(420px,100%);gap:12px;">
    <span class="t-label-sm muted" style="font-family:var(--font-mono);" title={session.healthy ? tr('API reachable', 'API terjangkau') : tr('API unreachable', 'API tidak terjangkau')}>
      BANKSAL v{session.server.version}
    </span>
    <LangSwitcher />
  </div>

  <div class="auth__card">
    <div class="auth__head">
      <span class="brand__mark" style="width:42px;height:42px">
        <BrandLogo size={42} />
      </span>
      <h1 class="t-headline-md">
        {resetMode !== 'none'
          ? tr('Reset password', 'Reset kata sandi')
          : addAccountMode
            ? tr('Add Account', 'Tambah Akun')
            : tr('Sign In', 'Masuk')}
      </h1>
    </div>

    {#if resetMode === 'request'}
      <form class="auth__form" onsubmit={handleResetRequest} novalidate>
        {#if resetError}
          <Alert kind="error" text={resetError} />
        {/if}
        <p class="t-body-md muted" style="margin:0;">
          {tr(
            'Enter the verified email address on your account to receive a 6-digit reset code.',
            'Masukkan email yang sudah terverifikasi pada akun Anda untuk menerima kode reset 6 digit.',
          )}
        </p>
        <div class="field">
          <label class="field__label" for="reset-email">Email</label>
          <div class="input-wrap">
            <input
              class="input"
              id="reset-email"
              type="email"
              bind:value={resetEmail}
              autocomplete="email"
              required
            />
          </div>
        </div>
        <button type="submit" class="btn btn--primary btn--block" disabled={resetBusy}>
          <span>{resetBusy ? tr('Sending...', 'Mengirim...') : tr('Send reset code', 'Kirim kode reset')}</span>
        </button>
        <button type="button" class="btn btn--ghost btn--block" onclick={closeReset}>
          {tr('Back to sign in', 'Kembali ke halaman masuk')}
        </button>
      </form>
    {:else if resetMode === 'confirm'}
      <form class="auth__form" onsubmit={handleResetConfirm} novalidate>
        {#if resetError}
          <Alert kind="error" text={resetError} />
        {:else if resetInfo}
          <Alert kind="info" text={resetInfo} />
        {/if}
        <div class="field">
          <label class="field__label" for="reset-code">{tr('6-digit code', 'Kode 6 digit')}</label>
          <div class="input-wrap">
            <input
              class="input"
              id="reset-code"
              type="text"
              inputmode="numeric"
              maxlength="6"
              placeholder="123456"
              bind:value={resetCode}
              required
            />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="reset-new-pw">{tr('New password', 'Kata sandi baru')}</label>
          <div class="input-wrap">
            <input
              class="input"
              id="reset-new-pw"
              type="password"
              bind:value={resetNewPassword}
              autocomplete="new-password"
              required
            />
          </div>
        </div>
        <div class="field">
          <label class="field__label" for="reset-confirm-pw">{tr('Confirm new password', 'Ulangi kata sandi baru')}</label>
          <div class="input-wrap">
            <input
              class="input"
              id="reset-confirm-pw"
              type="password"
              bind:value={resetConfirmPassword}
              autocomplete="new-password"
              required
            />
          </div>
        </div>
        <button type="submit" class="btn btn--primary btn--block" disabled={resetBusy}>
          <span>{resetBusy ? tr('Saving...', 'Menyimpan...') : tr('Reset password', 'Reset kata sandi')}</span>
        </button>
        <div style="display:flex;gap:8px;justify-content:space-between;">
          <button type="button" class="btn btn--ghost btn--sm" onclick={() => (resetMode = 'request')}>
            {tr('Resend', 'Kirim ulang')}
          </button>
          <button type="button" class="btn btn--ghost btn--sm" onclick={closeReset}>
            {tr('Back to sign in', 'Kembali masuk')}
          </button>
        </div>
      </form>
    {:else}
    <form class="auth__form" onsubmit={handleSubmit} novalidate>
      {#if addAccountMode && session.user && !errorMsg && retrySeconds <= 0}
        <Alert
          kind="info"
          text={tr(
            `Sign in to another account without signing out of @${session.user.username}.`,
            `Masuk ke akun lain tanpa keluar dari @${session.user.username}.`,
          )}
        />
      {/if}
      {#if retrySeconds > 0}
        <Alert
          kind="error"
          text={tr(
            `Too many failed attempts. Try again in ${formatCountdown(retrySeconds)}.`,
            `Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`,
          )}
        />
      {:else if errorMsg}
        <Alert kind="error" text={errorMsg} />
      {:else if infoBanner}
        <Alert kind="success" text={infoBanner} />
      {:else if closedRegistrationNotice}
        <Alert kind="info" text={tr('Public registration is currently closed. Ask an administrator to create an account.', 'Pendaftaran akun publik sedang ditutup. Minta admin membuatkan akun.')} />
      {/if}

      <div class="field">
        <label class="field__label" for="login-username">Username</label>
        <div class="input-wrap">
          <Icon name="verified_user" size={15} />
          <!-- svelte-ignore a11y_autofocus -->
          <input
            class="input"
            id="login-username"
            name="username"
            type="text"
            bind:value={username}
            autocomplete="username"
            autocapitalize="none"
            spellcheck={false}
            required
            autofocus
            aria-invalid={errorMsg ? 'true' : undefined}
          />
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="login-password">{tr('Password', 'Kata sandi')}</label>
        <div class="input-wrap">
          <Icon name="shield_lock" size={15} />
          <input
            class="input"
            id="login-password"
            name="password"
            type={reveal ? 'text' : 'password'}
            bind:value={password}
            autocomplete="current-password"
            required
            aria-invalid={errorMsg ? 'true' : undefined}
          />
          <button
            type="button"
            class="input-wrap__action"
            aria-label={reveal ? tr('Hide password', 'Sembunyikan kata sandi') : tr('Show password', 'Tampilkan kata sandi')}
            aria-pressed={reveal}
            onclick={() => (reveal = !reveal)}
          >
            <Icon name={reveal ? 'visibility_off' : 'visibility'} size={15} />
          </button>
        </div>
      </div>

      <button
        type="submit"
        class="btn btn--primary btn--block"
        disabled={busy || retrySeconds > 0}
      >
        <Icon name={addAccountMode ? 'person_add' : 'shield_lock'} size={15} />
        <span>{busy ? tr('Checking...', 'Memeriksa...') : addAccountMode ? tr('Add & Sign In', 'Tambah & Masuk') : tr('Sign In', 'Masuk')}</span>
      </button>

      {#if addAccountMode}
        <button type="button" class="btn btn--ghost btn--block" onclick={() => navigate(backUrl)}>
          {tr(`Back to @${session.user?.username || 'home'}`, `Kembali ke @${session.user?.username || 'beranda'}`)}
        </button>
      {/if}

      <div class="auth__meta">
        <span class="t-label-sm muted">{tr('Session lasts 12 hours', 'Sesi berakhir 12 jam')}</span>
        {#if session.server.email_configured === true}
          <button
            type="button"
            class="t-label-sm accent-ink"
            style="background:none;border:0;padding:0;cursor:pointer;"
            onclick={openReset}
          >
            {tr('Forgot password?', 'Lupa kata sandi?')}
          </button>
        {:else}
          <span class="t-label-sm muted">{tr('5 failed attempts lock temporarily', '5 kali salah = kunci sementara')}</span>
        {/if}
      </div>
    </form>
    {/if}

    <div class="auth__foot">
      <Icon name="shield_lock" size={13} />
      {#if session.server.registration_open === true}
        <span>{tr("Don't have an account?", 'Belum punya akun?')} <a href={registerHref} onclick={(e) => linkClick(e, registerHref)}>{tr('Create one', 'Daftar sekarang')}</a></span>
      {:else}
        <span>{tr('Public registration is closed. Ask an administrator to create an account.', 'Pendaftaran publik ditutup. Minta admin membuatkan akun.')}</span>
      {/if}
    </div>
  </div>

  <p class="auth__caption">BANKSAL · Personal Lossless Vault</p>
</main>
