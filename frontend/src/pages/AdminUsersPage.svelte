<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import { api, ApiError, type ApiUserDetail, type UserTier } from '../lib/api';
  import { showToast } from '../lib/toast.svelte';
  import { formatBytes, gb, rp } from '../lib/format';

  let loading = $state(true);
  let errorMsg = $state('');
  let users = $state<ApiUserDetail[]>([]);
  let summary = $state({ count: 0, active: 0, owners: 0, members: 0 });

  // Form buat akun
  let username = $state('');
  let display = $state('');
  let role = $state<'member' | 'owner'>('member');
  let password = $state('');
  let createError = $state('');
  let creating = $state(false);

  // Form nonaktifkan / reset password
  let targetId = $state<string>('');
  let action = $state<'disable' | 'reset'>('disable');
  let newPassword = $state('');
  let actionError = $state('');
  let confirmOpen = $state(false);
  let actionBusy = $state(false);

  // Form kuota Vault, Tier, & Unlock BYO R2 (BANKSAL v2)
  let quotaUserId = $state<string>('');
  let quotaTier = $state<UserTier>('free');
  let quotaGB = $state<number>(1);
  let quotaBYO = $state<boolean>(false);
  let quotaSaving = $state(false);
  let quotaError = $state('');

  let otherUsers = $derived(users.filter((u) => !u.is_self));
  let selectedUser = $derived(otherUsers.find((u) => String(u.id) === targetId) ?? null);

  function syncQuotaForm(u: ApiUserDetail | undefined) {
    if (!u) return;
    quotaUserId = String(u.id);
    quotaTier = u.tier ?? 'free';
    quotaGB = Math.max(0, Math.round(((u.storage_quota_bytes ?? 1073741824) / (1024 * 1024 * 1024)) * 10) / 10);
    quotaBYO = Boolean(u.byo_storage_enabled);
  }

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const res = await api.listUsers();
      users = res.users;
      summary = res.summary;
      const firstOther = res.users.find((u) => !u.is_self);
      if (firstOther && !res.users.some((u) => !u.is_self && String(u.id) === targetId)) {
        targetId = String(firstOther.id);
      }
      const existingQuota = res.users.find((u) => String(u.id) === quotaUserId) ?? res.users[0];
      syncQuotaForm(existingQuota);
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : 'Gagal memuat daftar pengguna.';
    } finally {
      loading = false;
    }
  }

  async function handleQuotaSave(event: SubmitEvent) {
    event.preventDefault();
    const uid = Number(quotaUserId);
    if (!uid || quotaSaving) return;
    quotaSaving = true;
    quotaError = '';
    try {
      await api.patchUserQuota(uid, {
        tier: quotaTier,
        storage_quota_gb: quotaGB,
        byo_storage_enabled: quotaBYO,
      });
      showToast('Kuota Vault & status BYO R2 berhasil diperbarui.', 'success');
      await load();
    } catch (err) {
      quotaError = err instanceof ApiError ? err.detail || err.message : 'Gagal memperbarui kuota.';
    } finally {
      quotaSaving = false;
    }
  }

  $effect(() => {
    void load();
  });

  async function handleCreate(event: SubmitEvent) {
    event.preventDefault();
    if (creating) return;

    const u = username.trim();
    if (!u) {
      createError = 'Username wajib diisi.';
      return;
    }
    if (/\s/.test(u)) {
      createError = 'Username tidak boleh mengandung spasi.';
      return;
    }
    if ([...password].length < 8) {
      createError = 'Kata sandi minimal 8 karakter.';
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
      username = '';
      display = '';
      role = 'member';
      password = '';
      showToast('Akun baru dibuat.', 'success');
      await load();
    } catch (err) {
      createError = err instanceof ApiError ? err.detail || err.message : 'Gagal membuat akun.';
    } finally {
      creating = false;
    }
  }

  function handleActionRequest(event: SubmitEvent) {
    event.preventDefault();
    actionError = '';
    if (!selectedUser) {
      actionError = 'Pilih akun yang ingin diubah.';
      return;
    }
    if (action === 'reset' && [...newPassword].length < 8) {
      actionError = 'Kata sandi baru minimal 8 karakter.';
      return;
    }
    confirmOpen = true;
  }

  async function confirmAction() {
    if (!selectedUser || actionBusy) return;
    actionBusy = true;
    try {
      if (action === 'disable') {
        await api.patchUser(selectedUser.id, { disabled: true });
        confirmOpen = false;
        showToast('Akun dinonaktifkan dan sesinya diakhiri.', 'success');
      } else {
        await api.patchUser(selectedUser.id, { password: newPassword });
        newPassword = '';
        confirmOpen = false;
        showToast('Kata sandi diperbarui. Akun itu diminta masuk lagi.', 'success');
      }
      await load();
    } catch (err) {
      confirmOpen = false;
      actionError = err instanceof ApiError ? err.detail || err.message : 'Gagal memperbarui akun.';
    } finally {
      actionBusy = false;
    }
  }
</script>

<AppShell nav="admin" active="pengguna">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Pengguna</h1>
      <p class="t-body-lg muted">Satu akun = satu orang. Setiap akun hanya melihat key miliknya sendiri.</p>
    </div>
    <a class="btn btn--primary" href="#buat-user">
      <Icon name="add" size={15} />
      <span>Buat akun</span>
    </a>
  </div>

  <Subnav kind="admin" active="pengguna" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">Memuat daftar pengguna...</div>
  {:else}
    <div class="kpi-row kpi-row--4">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Akun</span>
          <span class="icon-tile icon-tile--sm"><Icon name="verified_user" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(summary.count)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">Aktif</span>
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
          <h2 class="t-title-lg" id="daftar-user-title">Semua akun</h2>
          <p class="t-body-md muted">
            Terakhir login dicatat saat akun dipakai masuk. Kolom key = aktif / total.
          </p>
        </div>
      </div>

      <table class="keys-table">
        <caption>Daftar akun konsol</caption>
        <thead>
          <tr>
            <th scope="col">Username</th>
            <th scope="col">Nama</th>
            <th scope="col">Role</th>
            <th scope="col">Tier & Vault</th>
            <th scope="col">BYO R2</th>
            <th scope="col">Status</th>
            <th scope="col">Key</th>
          </tr>
        </thead>
        <tbody>
          {#each users as u (u.id)}
            <tr>
              <td>
                <span class="cell-key">{u.username}</span>
                {#if u.is_self}<span class="t-label-sm muted"> (kamu)</span>{/if}
              </td>
              <td><span class="cell-name">{u.display}</span></td>
              <td>
                <span class="t-body-md" class:accent-ink={u.role === 'owner'}>{u.role_text}</span>
              </td>
              <td>
                <span class="t-body-md nowrap">
                  {(u.tier ?? 'free').toUpperCase()} · {formatBytes(u.storage_used_bytes ?? 0)} / {gb(u.storage_quota_bytes ?? 1073741824)} GB
                </span>
              </td>
              <td>
                <Badge label={u.byo_active ? 'Aktif' : 'Terkunci'} tone={u.byo_active ? 'success' : 'neutral'} small />
              </td>
              <td>
                {#if u.disabled}
                  <Badge label="Nonaktif" tone="error" />
                {:else}
                  <Badge label="Aktif" tone="success" />
                {/if}
              </td>
              <td><span class="t-body-md nowrap">{rp(u.active_keys)} / {rp(u.key_count)}</span></td>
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
            <span class="key-card__key">{u.username}{u.is_self ? ' · akun kamu' : ''}</span>
            <div class="key-card__foot">
              <span class="key-card__meta">
                <span class="t-label-sm muted">Login terakhir {u.last_login}</span>
                <span class="t-label-sm muted">{rp(u.active_keys)} dari {rp(u.key_count)} key aktif</span>
              </span>
              {#if u.disabled}
                <Badge label="Nonaktif" tone="error" small />
              {:else}
                <Badge label="Aktif" tone="success" small />
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    </section>

    <section class="card card--roomy" id="kuota-user" aria-labelledby="kuota-user-title">
      <div class="card__head">
        <div class="card__title-group">
          <span class="icon-tile"><Icon name="tune" size={18} /></span>
          <div class="card__text">
            <h2 class="t-title-lg" id="kuota-user-title">Atur Tier, Kuota Vault & Unlock BYO R2</h2>
            <p class="t-body-md muted">
              Sesuaikan batas penyimpanan Vault Pribadi (GB) dan aktifkan akses Bring Your Own Cloudflare R2 per pengguna.
            </p>
          </div>
        </div>
      </div>

      <form class="stack gap-16" onsubmit={handleQuotaSave} novalidate>
        {#if quotaError}
          <Alert kind="error" text={quotaError} />
        {/if}

        <div class="field__row">
          <div class="field">
            <label class="field__label" for="quota-user">Akun</label>
            <div class="select-wrap">
              <select
                class="select"
                id="quota-user"
                value={quotaUserId}
                onchange={(e) => {
                  const found = users.find((u) => String(u.id) === (e.currentTarget as HTMLSelectElement).value);
                  syncQuotaForm(found);
                }}
              >
                {#each users as u (u.id)}
                  <option value={String(u.id)}>
                    {u.username} — {u.display} ({(u.tier ?? 'free').toUpperCase()})
                  </option>
                {/each}
              </select>
              <Icon name="expand_more" size={15} />
            </div>
          </div>

          <div class="field">
            <label class="field__label" for="quota-tier">Tier</label>
            <div class="select-wrap">
              <select class="select" id="quota-tier" bind:value={quotaTier}>
                <option value="free">Free (Bawaan 1 GB)</option>
                <option value="pro">Pro</option>
                <option value="vvip">VVIP</option>
              </select>
              <Icon name="expand_more" size={15} />
            </div>
          </div>

          <div class="field">
            <label class="field__label" for="quota-gb">Kuota Vault (GB)</label>
            <input
              class="input"
              id="quota-gb"
              type="number"
              min={0}
              max={1024}
              step={0.5}
              bind:value={quotaGB}
            />
          </div>
        </div>

        <label style="display:inline-flex;align-items:center;gap:10px;cursor:pointer;">
          <input type="checkbox" bind:checked={quotaBYO} />
          <span class="t-body-md">Aktifkan akses Bring Your Own Cloudflare R2 (BYO R2) untuk akun ini</span>
        </label>

        <div class="form-actions">
          <button type="submit" class="btn btn--primary" disabled={quotaSaving}>
            <Icon name="check" size={15} />
            <span>{quotaSaving ? 'Menyimpan...' : 'Simpan Kuota & BYO'}</span>
          </button>
        </div>
      </form>
    </section>

    <section class="card card--roomy" id="buat-user" aria-labelledby="buat-user-title">
      <div class="card__head">
        <div class="card__title-group">
          <span class="icon-tile"><Icon name="add" size={18} /></span>
          <div class="card__text">
            <h2 class="t-title-lg" id="buat-user-title">Buat akun</h2>
            <p class="t-body-md muted">
              Username dipakai untuk masuk dan tidak bisa diubah. Serahkan password lewat jalur pribadi.
            </p>
          </div>
        </div>
      </div>

      <form class="stack gap-16" onsubmit={handleCreate} novalidate>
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
            <span class="field__hint">Huruf kecil, tanpa spasi. Contoh: bunda.</span>
          </div>
          <div class="field">
            <label class="field__label" for="user-display">Nama tampilan</label>
            <input
              class="input"
              id="user-display"
              type="text"
              bind:value={display}
              autocomplete="off"
              maxlength={60}
              placeholder="Opsional"
            />
            <span class="field__hint">Kosongkan untuk memakai username.</span>
          </div>
        </div>

        <div class="field__row">
          <div class="field">
            <label class="field__label" for="user-role">Role</label>
            <div class="select-wrap">
              <select class="select" id="user-role" bind:value={role}>
                <option value="member">Member — hanya key sendiri</option>
                <option value="owner">Owner — semua panel</option>
              </select>
              <Icon name="expand_more" size={15} />
            </div>
            <span class="field__hint">Owner bisa membuat akun dan mengatur setelan.</span>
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
            <span class="field__hint">Minimal 8 karakter.</span>
          </div>
        </div>

        <div class="form-actions">
          <button type="submit" class="btn btn--primary" disabled={creating}>
            <Icon name="check" size={15} />
            <span>{creating ? 'Membuat...' : 'Buat akun'}</span>
          </button>
        </div>
      </form>
    </section>

    {#if otherUsers.length > 0}
      <section class="card card--roomy" aria-labelledby="ubah-user-title">
        <div class="card__head">
          <div class="card__title-group">
            <span class="icon-tile icon-tile--error"><Icon name="shield_lock" size={18} /></span>
            <div class="card__text">
              <h2 class="t-title-lg" id="ubah-user-title">Nonaktifkan atau reset password</h2>
              <p class="t-body-md muted">
                Dua-duanya mengakhiri sesi akun itu. Nonaktifkan membuat akun tidak bisa masuk lagi.
              </p>
            </div>
          </div>
        </div>

        <form class="stack gap-16" onsubmit={handleActionRequest} novalidate>
          {#if actionError}
            <Alert kind="error" text={actionError} />
          {/if}

          <div class="field__row">
            <div class="field">
              <label class="field__label" for="ubah-user">Akun</label>
              <div class="select-wrap">
                <select class="select" id="ubah-user" bind:value={targetId}>
                  {#each otherUsers as u (u.id)}
                    <option value={String(u.id)}>
                      {u.username} — {u.display}{u.disabled ? ' (nonaktif)' : ''}
                    </option>
                  {/each}
                </select>
                <Icon name="expand_more" size={15} />
              </div>
              <span class="field__hint">Akun kamu sendiri tidak muncul di sini.</span>
            </div>

            <div class="field">
              <label class="field__label" for="ubah-aksi">Aksi</label>
              <div class="select-wrap">
                <select class="select" id="ubah-aksi" bind:value={action}>
                  <option value="disable">Nonaktifkan akun</option>
                  <option value="reset">Reset password</option>
                </select>
                <Icon name="expand_more" size={15} />
              </div>
            </div>
          </div>

          {#if action === 'reset'}
            <div class="field">
              <label class="field__label" for="ubah-password">Password baru</label>
              <input
                class="input"
                id="ubah-password"
                type="password"
                bind:value={newPassword}
                autocomplete="new-password"
                minlength={8}
                required
              />
              <span class="field__hint">Minimal 8 karakter. Sesi akun akan langsung diakhiri.</span>
            </div>
          {/if}

          <div class="form-actions">
            <button type="submit" class="btn btn--destructive">
              <Icon name="warning" size={15} />
              <span>Terapkan</span>
            </button>
          </div>
        </form>
      </section>
    {/if}
  {/if}

  <ConfirmDialog
    open={confirmOpen}
    title={action === 'disable' ? 'Nonaktifkan akun ini?' : 'Reset kata sandi akun ini?'}
    message={action === 'disable'
      ? 'Sesi aktif akun ini akan segera diakhiri dan akun tidak bisa masuk lagi.'
      : 'Kata sandi lama tidak berlaku lagi dan sesi akun akan segera diakhiri.'}
    details={selectedUser
      ? [
          { label: 'Username', value: selectedUser.username },
          { label: 'Nama', value: selectedUser.display },
        ]
      : []}
    confirmLabel={action === 'disable' ? 'Ya, nonaktifkan' : 'Ya, reset password'}
    busy={actionBusy}
    onConfirm={confirmAction}
    onCancel={() => (confirmOpen = false)}
  />
</AppShell>
