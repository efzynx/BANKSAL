<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import BrandLogo from '../components/BrandLogo.svelte';
  import Alert from '../components/Alert.svelte';
  import { api, ApiError } from '../lib/api';
  import { session, signIn, addAccount, dashboardPath } from '../lib/session.svelte';
  import { resetStorageJobStore, resumeStorageJob } from '../lib/storageJob.svelte';
  import { resetStorageUploadStore } from '../lib/storageUpload.svelte';
  import { resetPlayer } from '../lib/player.svelte';
  import { navigate, linkClick, isSafeNext } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  let {
    closedRegistrationNotice = false,
    addAccountMode = false,
  }: { closedRegistrationNotice?: boolean; addAccountMode?: boolean } = $props();

  let backUrl = $derived.by(() => {
    const sp = new URLSearchParams(typeof window !== 'undefined' ? window.location.search : '');
    const next = sp.get('next') ?? '';
    return isSafeNext(next, '/masuk') ? next : dashboardPath();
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
      resetError = 'Masukkan alamat email yang terverifikasi.';
      return;
    }
    resetBusy = true;
    resetError = '';
    resetInfo = '';
    try {
      const res = await api.requestPasswordReset(em);
      resetInfo = res.message || 'Jika email terdaftar dan terverifikasi, kode reset telah dikirim.';
      resetMode = 'confirm';
    } catch (err) {
      resetError = err instanceof ApiError ? err.detail || err.message : 'Gagal mengirim kode reset.';
    } finally {
      resetBusy = false;
    }
  }

  async function handleResetConfirm(event: SubmitEvent) {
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
      resetError = 'Konfirmasi kata sandi baru tidak cocok.';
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
      infoBanner = 'Kata sandi berhasil direset. Silakan masuk dengan kata sandi baru.';
    } catch (err) {
      resetError = err instanceof ApiError ? err.detail || err.message : 'Kode reset salah atau kedaluwarsa.';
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
    if (m > 0) return `${m} menit ${s} detik`;
    return `${s} detik`;
  }

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (busy || retrySeconds > 0) return;

    const u = username.trim();
    if (!u || !password) {
      errorMsg = 'Username dan kata sandi wajib diisi.';
      return;
    }

    busy = true;
    errorMsg = '';
    try {
      const sp = new URLSearchParams(window.location.search);
      const next = sp.get('next') ?? '';
      const safeNext = next.startsWith('/') && !next.startsWith('//') ? next : dashboardPath();
      if (addAccountMode) {
        const res = await addAccount(u, password);
        resetStorageJobStore();
        resetStorageUploadStore();
        resetPlayer();
        if (res.user?.role === 'owner') {
          void resumeStorageJob();
        }
        showToast(`Akun @${res.user?.username || u} ditambahkan.`, 'success');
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
          errorMsg = `Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`;
        } else if (err.status === 401) {
          errorMsg = 'Username atau kata sandi salah.';
        } else if (err.status === 409) {
          errorMsg = err.detail || 'Batas jumlah akun per sesi telah tercapai.';
        } else {
          errorMsg = err.detail || 'Gagal masuk. Coba lagi.';
        }
      } else {
        errorMsg = 'Gagal masuk. Periksa koneksi server.';
      }
    } finally {
      busy = false;
    }
  }
</script>

<main class="auth" id="main">
  <span class="t-label-sm muted" style="font-family:var(--font-mono);" title={session.healthy ? 'API terjangkau' : 'API tidak terjangkau'}>
    BANKSAL v{session.server.version}
  </span>

  <div class="auth__card">
    <div class="auth__head">
      <span class="brand__mark" style="width:42px;height:42px">
        <BrandLogo size={42} />
      </span>
      <h1 class="t-headline-md">
        {resetMode !== 'none' ? 'Reset kata sandi' : addAccountMode ? 'Tambah Akun' : 'Masuk'}
      </h1>
    </div>

    {#if resetMode === 'request'}
      <form class="auth__form" onsubmit={handleResetRequest} novalidate>
        {#if resetError}
          <Alert kind="error" text={resetError} />
        {/if}
        <p class="t-body-md muted" style="margin:0;">
          Masukkan email yang sudah terverifikasi pada akun Anda untuk menerima kode reset 6 digit.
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
          <span>{resetBusy ? 'Mengirim...' : 'Kirim kode reset'}</span>
        </button>
        <button type="button" class="btn btn--ghost btn--block" onclick={closeReset}>
          Kembali ke halaman masuk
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
          <label class="field__label" for="reset-code">Kode 6 digit</label>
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
          <label class="field__label" for="reset-new-pw">Kata sandi baru</label>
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
          <label class="field__label" for="reset-confirm-pw">Ulangi kata sandi baru</label>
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
          <span>{resetBusy ? 'Menyimpan...' : 'Reset kata sandi'}</span>
        </button>
        <div style="display:flex;gap:8px;justify-content:space-between;">
          <button type="button" class="btn btn--ghost btn--sm" onclick={() => (resetMode = 'request')}>
            Kirim ulang
          </button>
          <button type="button" class="btn btn--ghost btn--sm" onclick={closeReset}>
            Kembali masuk
          </button>
        </div>
      </form>
    {:else}
    <form class="auth__form" onsubmit={handleSubmit} novalidate>
      {#if addAccountMode && session.user && !errorMsg && retrySeconds <= 0}
        <Alert
          kind="info"
          text={`Masuk ke akun lain tanpa keluar dari @${session.user.username}.`}
        />
      {/if}
      {#if retrySeconds > 0}
        <Alert
          kind="error"
          text={`Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`}
        />
      {:else if errorMsg}
        <Alert kind="error" text={errorMsg} />
      {:else if infoBanner}
        <Alert kind="success" text={infoBanner} />
      {:else if closedRegistrationNotice}
        <Alert kind="info" text="Pendaftaran akun publik sedang ditutup. Minta admin membuatkan akun." />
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
        <label class="field__label" for="login-password">Kata sandi</label>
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
            aria-label={reveal ? 'Sembunyikan kata sandi' : 'Tampilkan kata sandi'}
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
        <span>{busy ? 'Memeriksa...' : addAccountMode ? 'Tambah & Masuk' : 'Masuk'}</span>
      </button>

      {#if addAccountMode}
        <button type="button" class="btn btn--ghost btn--block" onclick={() => navigate(backUrl)}>
          Kembali ke @{session.user?.username || 'beranda'}
        </button>
      {/if}

      <div class="auth__meta">
        <span class="t-label-sm muted">Sesi berakhir 12 jam</span>
        {#if session.server.email_configured === true}
          <button
            type="button"
            class="t-label-sm accent-ink"
            style="background:none;border:0;padding:0;cursor:pointer;"
            onclick={openReset}
          >
            Lupa kata sandi?
          </button>
        {:else}
          <span class="t-label-sm muted">5 kali salah = kunci sementara</span>
        {/if}
      </div>
    </form>
    {/if}

    <div class="auth__foot">
      <Icon name="shield_lock" size={13} />
      {#if session.server.registration_open === true}
        <span>Belum punya akun? <a href={registerHref} onclick={(e) => linkClick(e, registerHref)}>Daftar sekarang</a></span>
      {:else}
        <span>Pendaftaran publik ditutup. Minta admin membuatkan akun.</span>
      {/if}
    </div>
  </div>

  <p class="auth__caption">BANKSAL · Personal Lossless Vault</p>
</main>
