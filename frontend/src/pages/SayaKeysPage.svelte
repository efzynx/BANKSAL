<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import KeyCredentialsModal from '../components/KeyCredentialsModal.svelte';
  import { api, ApiError, type ApiKey, type ApiLimits } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { rp } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';

  let loading = $state(true);
  let errorMsg = $state('');
  let keys = $state<ApiKey[]>([]);
  let limits = $state<ApiLimits>({
    days: 30,
    tracks_per_ip: 120,
    max_per_key: 60,
    budget_gb: 20,
    budget_bytes: 20 * 1024 * 1024 * 1024,
    slots: 3,
    keys_per_hour: 5,
  });

  let nameInput = $state('');
  let nameError = $state('');
  let creating = $state(false);

  let issued = $state<{ plain: string; name: string; days: number } | null>(null);
  let revokeTarget = $state<ApiKey | null>(null);
  let revoking = $state(false);

  let activeCount = $derived(keys.filter((k) => k.status === 'aktif').length);

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const data = await api.listKeys({ scope: 'mine' });
      keys = data.keys;
      limits = data.limits;
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : tr('Failed to load API keys.', 'Gagal memuat daftar key.');
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });

  async function handleCreate(event: SubmitEvent) {
    event.preventDefault();
    if (creating) return;

    const trimmed = nameInput.trim();
    if (!trimmed) {
      nameError = tr('Addon name is required.', 'Nama addon wajib diisi.');
      return;
    }
    if ([...trimmed].length > 40) {
      nameError = tr('Addon name must be 40 characters or fewer.', 'Nama addon maksimal 40 karakter.');
      return;
    }

    nameError = '';
    creating = true;
    try {
      const res = await api.createKey({ name: trimmed });
      nameInput = '';
      keys = [res.key, ...keys];
      issued = { plain: res.plain, name: res.key.name, days: res.key.days_total || limits.days };
    } catch (err) {
      if (err instanceof ApiError) {
        nameError = err.detail || err.message;
      } else {
        nameError = tr('Failed to issue API key.', 'Gagal menerbitkan key.');
      }
    } finally {
      creating = false;
    }
  }

  async function confirmRevoke() {
    if (!revokeTarget || revoking) return;
    revoking = true;
    const target = revokeTarget;
    try {
      const res = await api.revokeKey(target.id);
      keys = keys.map((k) => (k.id === target.id ? res.key : k));
      revokeTarget = null;
      showToast(tr('API key revoked.', 'API key dicabut.'), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : tr('Unable to revoke API key.', 'Key tidak bisa dicabut.'), 'error');
    } finally {
      revoking = false;
    }
  }
</script>

<AppShell nav="saya" active="saya_key">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('My API Keys', 'API Key Saya')}</h1>
      <p class="t-body-lg muted">
        {tr(`Keys listed here belong to account @${session.user?.username}.`, `Key di halaman ini hanya milik akun @${session.user?.username}.`)}
      </p>
    </div>
  </div>

  <Subnav kind="member" active="saya_key" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  <section class="card card--roomy" id="buat-key" aria-labelledby="buat-key-title">
    <div class="card__head">
      <div class="card__title-group">
        <span class="icon-tile"><Icon name="add" size={18} /></span>
        <div class="card__text">
          <h2 class="t-title-lg" id="buat-key-title">{tr('Create API Key', 'Buat API Key')}</h2>
          <p class="t-body-md muted">
            {tr('Keys are bound to this account and displayed only once upon creation.', 'Key langsung terikat ke akun ini dan kodenya tampil sekali setelah terbit.')}
          </p>
        </div>
      </div>
    </div>

    <form class="stack gap-16" onsubmit={handleCreate} novalidate>
      <div class="field">
        <label class="field__label" for="key-nama">{tr('Addon Name', 'Nama Addon')}</label>
        <input
          class="input"
          id="key-nama"
          name="nama"
          type="text"
          bind:value={nameInput}
          placeholder={tr('e.g. Laptop player', 'Contoh: Player di laptop')}
          autocomplete="off"
          maxlength={40}
          required
          aria-invalid={nameError ? 'true' : undefined}
          aria-describedby={nameError ? 'key-nama-err' : 'key-nama-hint'}
        />
        {#if nameError}
          <span class="field__error" id="key-nama-err" role="alert">{nameError}</span>
        {/if}
        <span class="field__hint" id="key-nama-hint">
          {tr('Use a recognizable label to identify this client in your key list.', 'Nama ini yang muncul di tabel key, jadi pakai penanda yang Anda kenali.')}
        </span>
      </div>
      <p class="t-label-sm muted">
        {tr(
          `Valid for ${limits.days} days according to server policy. Creation limit: ${rp(limits.keys_per_hour)} keys/hour.`,
          `Masa berlaku ${limits.days} hari mengikuti setelan admin. Batas pembuatan ${rp(limits.keys_per_hour)} key per jam.`,
        )}
      </p>
      <div class="form-actions">
        <button type="submit" class="btn btn--primary" disabled={creating}>
          <Icon name="check" size={15} />
          <span>{creating ? tr('Issuing...', 'Menerbitkan...') : tr('Issue Key', 'Terbitkan Key')}</span>
        </button>
      </div>
    </form>
  </section>

  <section class="card" class:card--flush={keys.length > 0} aria-labelledby="daftar-key-title">
    <div class="card__head">
      <div class="card__text">
        <h2 class="t-title-lg" id="daftar-key-title">{tr('Key List', 'Daftar key')}</h2>
        <p class="t-body-md muted">
          {tr(
            `${rp(activeCount)} active of ${rp(keys.length)} total. Full keys are shown once; only the hash and last 6 characters are stored.`,
            `${rp(activeCount)} aktif dari ${rp(keys.length)} key. Kode lengkap hanya tampil sekali saat terbit; hanya sidik jari dan 6 karakter terakhir yang disimpan.`,
          )}
        </p>
      </div>
    </div>

    {#if loading}
      <div class="loading-shell">{tr('Loading API keys...', 'Memuat daftar key...')}</div>
    {:else if keys.length > 0}
      <table class="keys-table">
        <caption>{tr(`Keys belonging to ${session.user?.display}`, `Key milik ${session.user?.display}`)}</caption>
        <thead>
          <tr>
            <th scope="col">{tr('Addon Name', 'Nama Addon')}</th>
            <th scope="col">Key</th>
            <th scope="col">{tr('Created', 'Dibuat')}</th>
            <th scope="col">{tr('Expires', 'Kedaluwarsa')}</th>
            <th scope="col">Status</th>
            <th scope="col">{tr('Quota', 'Kuota')}</th>
            <th scope="col">{tr('Action', 'Aksi')}</th>
          </tr>
        </thead>
        <tbody>
          {#each keys as k (k.id)}
            <tr>
              <td><span class="cell-name">{k.name}</span></td>
              <td><span class="cell-key">{k.masked}</span></td>
              <td><span class="t-body-md nowrap">{k.created}</span></td>
              <td><span class="t-body-md nowrap">{k.expires_label}</span></td>
              <td><Badge label={k.status_label} tone={k.tone} /></td>
              <td><span class="t-label-sm muted">{k.quota_text}</span></td>
              <td>
                {#if k.revoked}
                  <span class="t-label-sm muted">{tr('Revoked', 'Sudah dicabut')}</span>
                {:else}
                  <button
                    type="button"
                    class="btn btn--secondary btn--sm"
                    onclick={() => (revokeTarget = k)}
                  >
                    <Icon name="key_off" size={15} />
                    <span>{tr('Revoke', 'Cabut')}</span>
                  </button>
                {/if}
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
            <div class="key-card__meta">
              <span class="t-label-sm muted">{tr('Created', 'Dibuat')} {k.created}</span>
              <span class="t-label-sm muted">{tr('Valid until', 'Berlaku s/d')} {k.expires_label}</span>
              <span class="t-label-sm muted">{k.quota_text}</span>
            </div>
            <div class="key-card__foot">
              <span class="t-label-sm muted">
                {#if k.revoked}
                  {tr('No longer usable', 'Tidak bisa dipakai lagi')}
                {:else if k.days_left > 0}
                  {tr(`${k.days_left} days left`, `Sisa ${k.days_left} hari`)}
                {:else}
                  {tr('Expired', 'Kedaluwarsa')}
                {/if}
              </span>
              <span class="key-card__actions">
                {#if !k.revoked}
                  <button
                    type="button"
                    class="btn btn--secondary btn--sm"
                    onclick={() => (revokeTarget = k)}
                  >
                    <Icon name="key_off" size={15} />
                    <span>{tr('Revoke', 'Cabut')}</span>
                  </button>
                {/if}
              </span>
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <EmptyState
        icon="inbox"
        title={tr('No API keys yet', 'Belum ada key')}
        text={tr('Create a key above to connect an external addon client.', 'Buat key di form atas untuk memasang addon di pemutar eksternal.')}
      />
    {/if}
  </section>

  <KeyCredentialsModal
    open={issued !== null}
    plain={issued?.plain ?? ''}
    name={issued?.name ?? ''}
    days={issued?.days ?? limits.days}
    onClose={() => (issued = null)}
  />

  <ConfirmDialog
    open={revokeTarget !== null}
    title={tr('Revoke this API key?', 'Cabut API key ini?')}
    message={tr('Clients using this key will immediately stop working. Members cannot undo this action.', 'Addon yang memakai key ini langsung berhenti. Tindakan ini tidak bisa dibatalkan oleh member.')}
    details={revokeTarget
      ? [
          { label: tr('Addon Name', 'Nama Addon'), value: revokeTarget.name },
          { label: 'Key', value: revokeTarget.masked },
        ]
      : []}
    confirmLabel={tr('Revoke key', 'Ya, cabut key')}
    busy={revoking}
    onConfirm={confirmRevoke}
    onCancel={() => (revokeTarget = null)}
  />
</AppShell>
