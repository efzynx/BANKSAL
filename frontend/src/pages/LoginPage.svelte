<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import BrandLogo from '../components/BrandLogo.svelte';
  import Alert from '../components/Alert.svelte';
  import { ApiError } from '../lib/api';
  import { session, signIn, dashboardPath } from '../lib/session.svelte';
  import { navigate, linkClick } from '../lib/router.svelte';

  let username = $state('');
  let password = $state('');
  let reveal = $state(false);
  let busy = $state(false);
  let errorMsg = $state('');
  let retrySeconds = $state(0);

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
      await signIn(u, password);
      const sp = new URLSearchParams(window.location.search);
      const next = sp.get('next') ?? '';
      const safeNext = next.startsWith('/') && !next.startsWith('//') ? next : dashboardPath();
      navigate(safeNext, { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        if (err.status === 429) {
          retrySeconds = err.retryAfter ?? 60;
          errorMsg = `Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`;
        } else if (err.status === 401) {
          errorMsg = 'Username atau kata sandi salah.';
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
      <h1 class="t-headline-md">Masuk</h1>
    </div>

    <form class="auth__form" onsubmit={handleSubmit} novalidate>
      {#if retrySeconds > 0}
        <Alert
          kind="error"
          text={`Terlalu banyak percobaan gagal. Coba lagi dalam ${formatCountdown(retrySeconds)}.`}
        />
      {:else if errorMsg}
        <Alert kind="error" text={errorMsg} />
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
        <Icon name="shield_lock" size={15} />
        <span>{busy ? 'Memeriksa...' : 'Masuk'}</span>
      </button>

      <div class="auth__meta">
        <span class="t-label-sm muted">Sesi berakhir 12 jam</span>
        <span class="t-label-sm muted">5 kali salah = kunci sementara</span>
      </div>
    </form>

    <div class="auth__foot">
      <Icon name="shield_lock" size={13} />
      {#if session.server.registration_open !== false}
        <span>Belum punya akun? <a href="/daftar" onclick={(e) => linkClick(e, '/daftar')}>Daftar sekarang</a></span>
      {:else}
        <span>Pendaftaran publik ditutup. Minta admin membuatkan akun.</span>
      {/if}
    </div>
  </div>

  <p class="auth__caption">BANKSAL · Personal Lossless Vault</p>
</main>
