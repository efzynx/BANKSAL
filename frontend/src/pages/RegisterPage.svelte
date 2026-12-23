<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import BrandLogo from '../components/BrandLogo.svelte';
  import Alert from '../components/Alert.svelte';
  import { api, ApiError } from '../lib/api';
  import { session, signUp, dashboardPath, setRegistrationOpen } from '../lib/session.svelte';
  import { navigate, linkClick } from '../lib/router.svelte';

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
      errorMsg = 'Pendaftaran akun publik sedang ditutup.';
      return;
    }
    const u = username.trim();
    if (!u || !password) {
      errorMsg = 'Username dan kata sandi wajib diisi.';
      return;
    }
    if (password.length < 8) {
      errorMsg = 'Kata sandi minimal 8 karakter.';
      return;
    }
    if (password !== confirm) {
      errorMsg = 'Konfirmasi kata sandi tidak cocok.';
      return;
    }
    const em = email.trim();
    if (em && !em.includes('@')) {
      errorMsg = 'Format email tidak valid.';
      return;
    }
    busy = true;
    errorMsg = '';
    try {
      await signUp({
        username: u,
        password,
        display_name: displayName.trim() || undefined,
        email: em || undefined,
      });
      navigate(dashboardPath(), { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 403) {
          setRegistrationOpen(false);
          errorMsg = err.detail || 'Pendaftaran akun sedang ditutup.';
        } else if (err.status === 409) {
          errorMsg = err.detail || 'Username sudah dipakai.';
        } else if (err.status === 429) {
          errorMsg = err.detail || 'Terlalu banyak percobaan. Coba lagi nanti.';
        } else {
          errorMsg = err.detail || 'Gagal mendaftar. Coba lagi.';
        }
      } else {
        errorMsg = 'Gagal mendaftar. Periksa koneksi server.';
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
      <h1 class="t-headline-md">Daftar Akun</h1>
    </div>

    <form class="auth__form" onsubmit={handleSubmit} novalidate>
      {#if !registrationOpen}
        <Alert kind="error" text="Pendaftaran akun publik sedang ditutup. Minta admin membuatkan akun." />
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
        <label class="field__label" for="reg-display">Nama tampilan (opsional)</label>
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
        <label class="field__label" for="reg-email">Email (opsional)</label>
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
        <label class="field__label" for="reg-password">Kata sandi (min. 8 karakter)</label>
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
            aria-label={reveal ? 'Sembunyikan kata sandi' : 'Tampilkan kata sandi'}
            aria-pressed={reveal}
            disabled={formDisabled}
            onclick={() => (reveal = !reveal)}
          >
            <Icon name={reveal ? 'visibility_off' : 'visibility'} size={15} />
          </button>
        </div>
      </div>

      <div class="field">
        <label class="field__label" for="reg-confirm">Ulangi kata sandi</label>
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
        <span>{!registrationOpen ? 'Pendaftaran Ditutup' : busy ? 'Mendaftarkan...' : 'Daftar'}</span>
      </button>

      <div class="auth__meta">
        <span class="t-label-sm muted">Akun baru berstatus Free</span>
        <span class="t-label-sm muted">Bisa ditutup admin kapan saja</span>
      </div>
    </form>

    <div class="auth__foot">
      <Icon name="shield_lock" size={13} />
      <span>Sudah punya akun? <a href="/masuk" onclick={(e) => linkClick(e, '/masuk')}>Masuk</a></span>
    </div>
  </div>

  <p class="auth__caption">BANKSAL · Personal Lossless Vault</p>
</main>
