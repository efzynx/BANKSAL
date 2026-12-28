<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import BrandLogo from '../components/BrandLogo.svelte';
  import Alert from '../components/Alert.svelte';
  import LangSwitcher from '../components/LangSwitcher.svelte';
  import { api, ApiError } from '../lib/api';
  import { tr } from '../lib/i18n.svelte';
  import { session, signUp, dashboardPath, setRegistrationOpen } from '../lib/session.svelte';
  import { resetStorageJobStore } from '../lib/storageJob.svelte';
  import { resetStorageUploadStore } from '../lib/storageUpload.svelte';
  import { resetPlayer } from '../lib/player.svelte';
  import { navigate, linkClick, normalizeAppNext } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  let { addAccountMode = false }: { addAccountMode?: boolean } = $props();

  let backUrl = $derived.by(() => {
    const sp = new URLSearchParams(typeof window !== 'undefined' ? window.location.search : '');
    return normalizeAppNext(sp.get('next')) ?? dashboardPath();
  });

  let loginHref = $derived(
    addAccountMode ? `/masuk?add=1&next=${encodeURIComponent(backUrl)}` : '/masuk',
  );

  let username = $state('');
  let displayName = $state('');
  let email = $state('');
  let password = $state('');
  let confirm = $state('');
  let reveal = $state(false);
  let busy = $state(false);
  let errorMsg = $state('');

  let registrationOpen = $derived(session.server.registration_open === true);
  let formDisabled = $derived(busy || !registrationOpen);

  onMount(() => {
    void api
      .getSession()
      .then((data) => {
        if (typeof data.server?.registration_open === 'boolean') {
          setRegistrationOpen(data.server.registration_open);
        } else {
          setRegistrationOpen(false);
        }
      })
      .catch(() => {
        setRegistrationOpen(false);
      });
  });

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    if (!registrationOpen) {
      errorMsg = tr('Public account registration is currently closed.', 'Pendaftaran akun publik sedang ditutup.');
      return;
    }
    const u = username.trim();
    if (!u || !password) {
      errorMsg = tr('Username and password are required.', 'Username dan kata sandi wajib diisi.');
      return;
    }
    if (password.length < 8) {
      errorMsg = tr('Password must be at least 8 characters.', 'Kata sandi minimal 8 karakter.');
      return;
    }
    if (password !== confirm) {
      errorMsg = tr('Password confirmation does not match.', 'Konfirmasi kata sandi tidak cocok.');
      return;
    }
    const em = email.trim();
    if (em && !em.includes('@')) {
      errorMsg = tr('Invalid email format.', 'Format email tidak valid.');
      return;
    }
    busy = true;
    errorMsg = '';
    try {
      const res = await signUp({
        username: u,
        password,
        display_name: displayName.trim() || undefined,
        email: em || undefined,
        add_account: addAccountMode || undefined,
      });
      if (addAccountMode) {
        resetStorageJobStore();
        resetStorageUploadStore();
        resetPlayer();
        showToast(tr(`Account @${res.user?.username || u} created.`, `Akun baru @${res.user?.username || u} ditambahkan.`), 'success');
      }
      const target =
        addAccountMode &&
        !(res.user?.role !== 'owner' && (backUrl === '/app/admin' || backUrl.startsWith('/app/admin/')))
          ? backUrl
          : dashboardPath();
      navigate(target, { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 403) {
          setRegistrationOpen(false);
          errorMsg = err.detail || tr('Registration is currently closed.', 'Pendaftaran akun sedang ditutup.');
        } else if (err.status === 409) {
          errorMsg = err.detail || tr('Username is already taken.', 'Username sudah dipakai.');
        } else if (err.status === 429) {
          errorMsg = err.detail || tr('Too many attempts. Please try again later.', 'Terlalu banyak percobaan. Coba lagi nanti.');
        } else {
          errorMsg = err.detail || tr('Registration failed. Please try again.', 'Gagal mendaftar. Coba lagi.');
        }
      } else {
        errorMsg = tr('Registration failed. Check your server connection.', 'Gagal mendaftar. Periksa koneksi server.');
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
      <h1 class="t-headline-md">{addAccountMode ? tr('Create New Account', 'Daftar Akun Baru') : tr('Create Account', 'Daftar Akun')}</h1>
    </div>

    <form class="auth__form" onsubmit={handleSubmit} novalidate>
      {#if addAccountMode && session.user && registrationOpen && !errorMsg}
        <Alert kind="info" text={tr(`The new account will be added without signing out of @${session.user.username}.`, `Akun baru akan ditambahkan tanpa keluar dari @${session.user.username}.`)} />
      {/if}
      {#if !registrationOpen}
        <Alert kind="error" text={tr('Public registration is currently closed. Ask an administrator to create an account.', 'Pendaftaran akun publik sedang ditutup. Minta admin membuatkan akun.')} />
      {:else if errorMsg}
        <Alert kind="error" text={errorMsg} />
      {/if}

      <div class="field">
        <label class="field__label" for="reg-username">Username</label>
        <div class="input-wrap">
          <Icon name="verified_user" size={15} />
          <!-- svelte-ignore a11y_autofocus -->
          <input
            class="input"
            id="reg-username"
            name="username"
            type="text"
            bind:value={username}
            autocomplete="username"
            autocapitalize="none"
            spellcheck={false}
            disabled={formDisabled}
            required
            autofocus
          />
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="reg-display">{tr('Display name (optional)', 'Nama tampilan (opsional)')}</label>
        <div class="input-wrap">
          <Icon name="person" size={15} />
          <input
            class="input"
            id="reg-display"
            name="display_name"
            type="text"
            bind:value={displayName}
            autocomplete="name"
            disabled={formDisabled}
          />
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="reg-email">{tr('Email (optional)', 'Email (opsional)')}</label>
        <div class="input-wrap">
          <Icon name="mail" size={15} />
          <input
            class="input"
            id="reg-email"
            name="email"
            type="email"
            bind:value={email}
            autocomplete="email"
            disabled={formDisabled}
          />
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="reg-password">{tr('Password (min. 8 characters)', 'Kata sandi (min. 8 karakter)')}</label>
        <div class="input-wrap">
          <Icon name="shield_lock" size={15} />
          <input
            class="input"
            id="reg-password"
            name="password"
            type={reveal ? 'text' : 'password'}
            bind:value={password}
            autocomplete="new-password"
            disabled={formDisabled}
            required
          />
          <button
            type="button"
            class="input-wrap__action"
            aria-label={reveal ? tr('Hide password', 'Sembunyikan kata sandi') : tr('Show password', 'Tampilkan kata sandi')}
            aria-pressed={reveal}
            disabled={formDisabled}
            onclick={() => (reveal = !reveal)}
          >
            <Icon name={reveal ? 'visibility_off' : 'visibility'} size={15} />
          </button>
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="reg-confirm">{tr('Confirm password', 'Ulangi kata sandi')}</label>
        <div class="input-wrap">
          <Icon name="shield_lock" size={15} />
          <input
            class="input"
            id="reg-confirm"
            name="confirm_password"
            type={reveal ? 'text' : 'password'}
            bind:value={confirm}
            autocomplete="new-password"
            disabled={formDisabled}
            required
          />
        </div>
      </div>

      <button type="submit" class="btn btn--primary btn--block" disabled={formDisabled}>
        <Icon name="person_add" size={15} />
        <span>{!registrationOpen ? tr('Registration Closed', 'Pendaftaran Ditutup') : busy ? tr('Creating account...', 'Mendaftarkan...') : addAccountMode ? tr('Create & Add Account', 'Daftar & Tambah Akun') : tr('Create Account', 'Daftar')}</span>
      </button>

      {#if addAccountMode}
        <button type="button" class="btn btn--ghost btn--block" onclick={() => navigate(backUrl)}>
          {tr(`Back to @${session.user?.username || 'home'}`, `Kembali ke @${session.user?.username || 'beranda'}`)}
        </button>
      {/if}

      <div class="auth__meta">
        <span class="t-label-sm muted">{tr('New accounts start on Free tier', 'Akun baru berstatus Free')}</span>
        <span class="t-label-sm muted">{tr('Can be closed by admins anytime', 'Bisa ditutup admin kapan saja')}</span>
      </div>
    </form>

    <div class="auth__foot">
      <Icon name="shield_lock" size={13} />
      <span>{tr('Already have an account?', 'Sudah punya akun?')} <a href={loginHref} onclick={(e) => linkClick(e, loginHref)}>{tr('Sign In', 'Masuk')}</a></span>
    </div>
  </div>

  <p class="auth__caption">BANKSAL · Personal Lossless Vault</p>
</main>
