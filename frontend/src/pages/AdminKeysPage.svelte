<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import KeyCredentialsModal from '../components/KeyCredentialsModal.svelte';
  import {
    api,
    ApiError,
    type ApiCreateKeyInput,
    type ApiKey,
    type ApiLimits,
    type ApiPatchKeyInput,
    type ApiTierDef,
    type ApiTierTemplate,
    type ApiTierTemplates,
  } from '../lib/api';
  import { router } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { rp } from '../lib/format';

  const PAGE_SIZE = 10;

  let loading = $state(true);
  let errorMsg = $state('');
  let keys = $state<ApiKey[]>([]);
  let total = $state(0);
  let page = $state(1);
  let pages = $state(1);
  let limits = $state<ApiLimits>({
    days: 30,
    tracks_per_ip: 120,
    max_per_key: 60,
    budget_gb: 20,
    budget_bytes: 20 * 1024 * 1024 * 1024,
    slots: 3,
    keys_per_hour: 5,
  });

  let query = $state('');
  let statusFilter = $state('');
  let sortBy = $state('terbaru');

  const DEFAULT_TIER_TEMPLATES: ApiTierTemplates = {
    free: { key_days: 7, daily_tracks: 20, daily_mb: 1024, slots: 1, unlimited: false, vault_quota_gb: 1, byo_enabled: false },
    pro: { key_days: 30, daily_tracks: 60, daily_mb: 5120, slots: 2, unlimited: false, vault_quota_gb: 10, byo_enabled: true },
    premium: { key_days: 30, daily_tracks: 0, daily_mb: 0, slots: 0, unlimited: false, vault_quota_gb: 20, byo_enabled: true },
  };
  let tierTemplates = $state<ApiTierTemplates>({ ...DEFAULT_TIER_TEMPLATES });
  let dynamicTiers = $state<ApiTierDef[]>([]);

  // Create modal state
  let createOpen = $state(false);
  let createName = $state('');
  let createTier = $state<string>('');
  let createTracks = $state('');
  let createGB = $state('');
  let createSlots = $state('');
  let createUnlimited = $state(false);
  let createUnlimitedOverridden = $state(false);
  let createError = $state('');
  let createBusy = $state(false);

  function templateForSlug(slug: string): ApiTierTemplate | null {
    const dyn = dynamicTiers.find((t) => t.slug === slug);
    if (dyn) {
      return {
        key_days: dyn.key_days,
        daily_tracks: dyn.daily_tracks_unlimited ? 0 : dyn.daily_tracks,
        daily_mb: dyn.daily_mb_unlimited ? 0 : dyn.daily_mb,
        slots: dyn.slots_unlimited ? 0 : dyn.slots,
        unlimited: dyn.key_unlimited,
        vault_quota_gb: dyn.vault_quota_gb,
        byo_enabled: dyn.byo_enabled,
      };
    }
    if (slug === 'free' || slug === 'pro' || slug === 'premium') return tierTemplates[slug];
    return null;
  }
  let selectedTemplate = $derived(createTier ? templateForSlug(createTier) : null);
  function fmtTemplateGB(mb: number): string {
    if (mb <= 0) return 'global';
    const gb = mb / 1024;
    return Number.isInteger(gb) ? `${gb} GB` : `${gb.toFixed(2).replace(/\.?0+$/, '')} GB`;
  }
  function onCreateTierChange(next: string) {
    createTier = next;
    createTracks = '';
    createGB = '';
    createSlots = '';
    const tpl = next ? templateForSlug(next) : null;
    createUnlimited = Boolean(tpl?.unlimited);
    createUnlimitedOverridden = false;
  }
  async function loadTierTemplates() {
    try {
      const res = await api.getSettings();
      if (res.tiers) dynamicTiers = res.tiers;
      if (res.tier_templates) tierTemplates = res.tier_templates;
      if (createTier && !createUnlimitedOverridden) {
        const tpl = templateForSlug(createTier);
        if (tpl) createUnlimited = Boolean(tpl.unlimited);
      }
    } catch {
      // Gunakan default template bila endpoint settings tidak tersedia.
    }
  }

  // Edit modal state
  let editTarget = $state<ApiKey | null>(null);
  let editName = $state('');
  let editStatus = $state<'aktif' | 'dicabut'>('aktif');
  let editDays = $state('');
  let editSlots = $state('');
  let editTracks = $state('');
  let editGB = $state('');
  let editUnlimited = $state(false);
  let editError = $state('');
  let editBusy = $state(false);

  // Issued one-time credential
  let issued = $state<{ plain: string; name: string; days: number } | null>(null);

  // Delete / revoke-all confirmation
  let deleteTarget = $state<ApiKey | null>(null);
  let deleteBusy = $state(false);
  let revokeAllOpen = $state(false);
  let revokeAllBusy = $state(false);

  let filtered = $derived(query.trim() !== '' || statusFilter !== '');
  let fromIdx = $derived(keys.length === 0 ? 0 : (page - 1) * PAGE_SIZE + 1);
  let toIdx = $derived(keys.length === 0 ? 0 : fromIdx + keys.length - 1);

  async function load(targetPage = page) {
    loading = true;
    errorMsg = '';
    try {
      const res = await api.listKeys({
        q: query.trim() || undefined,
        status: statusFilter || undefined,
        sort: sortBy,
        page: targetPage,
        limit: PAGE_SIZE,
      });
      keys = res.keys;
      total = res.total;
      page = res.page;
      pages = res.pages;
      limits = res.limits;
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : 'Gagal memuat daftar API key.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    const sp = new URLSearchParams(router.search);
    if (sp.get('dialog') === 'tambah') {
      openCreate();
    }
  });

  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  function handleSearchInput() {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      void load(1);
    }, 300);
  }

  $effect(() => {
    void load(1);
    return () => clearTimeout(searchTimer);
  });

  function openCreate() {
    createName = '';
    createTier = '';
    createTracks = '';
    createGB = '';
    createSlots = '';
    createUnlimited = false;
    createUnlimitedOverridden = false;
    createError = '';
    createOpen = true;
    void loadTierTemplates();
  }

  async function handleCreateSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (createBusy) return;

    const note = createName.trim();
    if (!note) {
      createError = 'Nama addon wajib diisi.';
      return;
    }
    if ([...note].length > 40) {
      createError = 'Nama addon maksimal 40 karakter.';
      return;
    }

    const payload: ApiCreateKeyInput = {
      name: note,
    };
    if (createTier) {
      payload.tier = createTier;
      if (createUnlimitedOverridden) payload.unlimited = createUnlimited;
    } else {
      payload.unlimited = createUnlimited;
    }
    if (createTracks.trim() !== '') {
      const n = Number(createTracks);
      if (!Number.isInteger(n) || n < 0 || n > limits.max_per_key) {
        createError = `Kuota track harus 0..${limits.max_per_key}.`;
        return;
      }
      if (createTier || n > 0) payload.daily_tracks = n;
    }
    if (createGB.trim() !== '') {
      const g = Number(createGB.replace(',', '.'));
      if (!Number.isFinite(g) || g < 0 || g > limits.budget_gb) {
        createError = `Batas data harian maksimal ${limits.budget_gb} GB.`;
        return;
      }
      if (createTier || g > 0) payload.daily_gb = g;
    }
    if (createSlots.trim() !== '') {
      const s = Number(createSlots);
      if (!Number.isInteger(s) || s < 0 || s > 64) {
        createError = 'Stream bersamaan harus 0..64.';
        return;
      }
      if (createTier || s > 0) payload.slots = s;
    }

    createBusy = true;
    createError = '';
    try {
      const res = await api.createKey(payload);
      createOpen = false;
      issued = { plain: res.plain, name: res.key.name, days: res.key.days_total || limits.days };
      await load(1);
    } catch (err) {
      createError = err instanceof ApiError ? err.detail || err.message : 'Gagal menerbitkan key.';
    } finally {
      createBusy = false;
    }
  }

  function openEdit(k: ApiKey) {
    editTarget = k;
    editName = k.name;
    editStatus = k.revoked ? 'dicabut' : 'aktif';
    editDays = String(k.days_total || limits.days);
    editSlots = k.slots != null ? String(k.slots) : '';
    editTracks = k.daily_tracks != null ? String(k.daily_tracks) : '';
    editGB = k.daily_gb || '';
    editUnlimited = k.unlimited;
    editError = '';
  }

  async function handleEditSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (!editTarget || editBusy) return;

    const note = editName.trim();
    if ([...note].length > 40) {
      editError = 'Nama addon maksimal 40 karakter.';
      return;
    }

    const patch: ApiPatchKeyInput = {
      note,
      status: editStatus,
      unlimited: editUnlimited,
      daily_tracks: editTracks.trim() === '' ? 0 : Number(editTracks),
      daily_gb: editGB.trim() === '' ? 0 : Number(editGB.replace(',', '.')),
      slots: editSlots.trim() === '' ? 0 : Number(editSlots),
    };

    if (editDays.trim() !== '') {
      const d = Number(editDays);
      if (!Number.isInteger(d) || d < 1 || d > limits.days) {
        editError = `Masa berlaku harus 1..${limits.days} hari.`;
        return;
      }
      patch.days = d;
    }
    if (!Number.isInteger(patch.daily_tracks) || (patch.daily_tracks ?? 0) < 0 || (patch.daily_tracks ?? 0) > limits.max_per_key) {
      editError = `Kuota track harus 0..${limits.max_per_key}.`;
      return;
    }
    if (!Number.isFinite(patch.daily_gb) || (patch.daily_gb ?? 0) < 0 || (patch.daily_gb ?? 0) > limits.budget_gb) {
      editError = `Batas data harian maksimal ${limits.budget_gb} GB.`;
      return;
    }
    if (!Number.isInteger(patch.slots) || (patch.slots ?? 0) < 0 || (patch.slots ?? 0) > 64) {
      editError = 'Stream bersamaan harus 0..64.';
      return;
    }

    editBusy = true;
    editError = '';
    try {
      await api.patchKey(editTarget.id, patch);
      editTarget = null;
      showToast('Perubahan disimpan.', 'success');
      await load(page);
    } catch (err) {
      editError = err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan perubahan.';
    } finally {
      editBusy = false;
    }
  }

  async function confirmDelete() {
    if (!deleteTarget || deleteBusy) return;
    deleteBusy = true;
    try {
      await api.deleteKey(deleteTarget.id);
      deleteTarget = null;
      showToast('API key dihapus permanen.', 'success');
      await load(page);
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : 'Gagal menghapus key.', 'error');
    } finally {
      deleteBusy = false;
    }
  }

  async function confirmRevokeAll() {
    if (revokeAllBusy) return;
    revokeAllBusy = true;
    try {
      const res = await api.revokeAllKeys();
      revokeAllOpen = false;
      showToast(`${rp(res.revoked)} API key dicabut.`, 'success');
      await load(page);
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : 'Gagal mencabut semua key.', 'error');
    } finally {
      revokeAllBusy = false;
    }
  }

  async function copyIdentifier(val: string) {
    try {
      await navigator.clipboard.writeText(val);
      showToast(`ID key disalin (${val}).`, 'info');
    } catch {
      showToast('Gagal menyalin ke clipboard.', 'error');
    }
  }
</script>

<AppShell nav="admin" active="keys">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">API Key</h1>
      <p class="t-body-lg muted">
        <span class="only-desktop">Terbitkan key baru, ubah status, salin, atau cabut akses tanpa mengganggu key lain.</span>
        <span class="only-mobile">Kelola key yang terbit.</span>
      </p>
    </div>
    <div class="row gap-8">
      <button type="button" class="btn btn--secondary only-desktop" onclick={() => (revokeAllOpen = true)}>
        <Icon name="key_off" size={15} />
        <span>Cabut semua</span>
      </button>
      <button type="button" class="btn btn--primary" onclick={openCreate}>
        <Icon name="add" size={15} />
        <span class="only-desktop">Tambah API Key</span>
        <span class="only-mobile">Tambah</span>
      </button>
    </div>
  </div>

  <Subnav kind="admin" active="keys" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  <div class="card card--flush">
    <form class="toolbar" role="search" onsubmit={(e) => { e.preventDefault(); void load(1); }}>
      <div class="toolbar__search">
        <div class="input-wrap">
          <Icon name="search" size={15} />
          <input
            class="input"
            type="search"
            bind:value={query}
            oninput={handleSearchInput}
            placeholder="Cari addon atau key..."
            aria-label="Cari addon atau key"
          />
        </div>
      </div>
      <div class="toolbar__tools">
        <div class="select-wrap">
          <select
            class="select"
            aria-label="Filter status"
            bind:value={statusFilter}
            onchange={() => void load(1)}
          >
            <option value="">Semua Status</option>
            <option value="aktif">Aktif</option>
            <option value="kedaluwarsa">Kedaluwarsa</option>
            <option value="dicabut">Dicabut</option>
          </select>
          <Icon name="expand_more" size={15} />
        </div>
        <div class="select-wrap">
          <select
            class="select"
            aria-label="Urutan daftar"
            bind:value={sortBy}
            onchange={() => void load(1)}
          >
            <option value="terbaru">Urut: terbaru</option>
            <option value="terlama">Urut: terlama</option>
            <option value="nama">Urut: nama</option>
          </select>
          <Icon name="expand_more" size={15} />
        </div>
      </div>
    </form>

    <div class="rule"></div>

    {#if loading}
      <div class="loading-shell">Memuat daftar API key...</div>
    {:else if keys.length > 0}
      <div class="list-head only-mobile">
        <span class="t-title-md">Semua key</span>
        <span class="t-label-sm muted">{rp(total)} key</span>
      </div>

      <table class="keys-table">
        <caption>Daftar API key terbit</caption>
        <thead>
          <tr>
            <th scope="col">Nama Addon</th>
            <th scope="col">API Key</th>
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
                <div class="cell-actions">
                  <button
                    type="button"
                    class="icon-btn icon-btn--ghost"
                    title={`Salin ID key (${k.copy_value})`}
                    aria-label={`Salin ID key ${k.name}`}
                    onclick={() => copyIdentifier(k.copy_value)}
                  >
                    <Icon name="content_copy" size={15} />
                  </button>
                  <button
                    type="button"
                    class="icon-btn icon-btn--ghost"
                    aria-label={`Edit ${k.name}`}
                    onclick={() => openEdit(k)}
                  >
                    <Icon name="edit" size={15} />
                  </button>
                  <button
                    type="button"
                    class="icon-btn icon-btn--danger"
                    aria-label={`Hapus ${k.name}`}
                    onclick={() => (deleteTarget = k)}
                  >
                    <Icon name="delete" size={15} />
                  </button>
                </div>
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
                <span class="t-label-sm muted">
                  {#if k.unlimited}
                    Tanpa batas kuota
                  {:else if k.days_left > 0}
                    Sisa {k.days_left} hari
                  {:else}
                    {k.expires_label}
                  {/if}
                </span>
              </span>
              <span class="key-card__actions">
                <button
                  type="button"
                  class="icon-btn icon-btn--sm"
                  aria-label={`Edit ${k.name}`}
                  onclick={() => openEdit(k)}
                >
                  <Icon name="edit" size={15} />
                </button>
                <button
                  type="button"
                  class="icon-btn icon-btn--sm icon-btn--danger"
                  aria-label={`Hapus ${k.name}`}
                  onclick={() => (deleteTarget = k)}
                >
                  <Icon name="delete" size={15} />
                </button>
              </span>
            </div>
          </li>
        {/each}
      </ul>

      <div class="rule"></div>
      <div class="pager">
        <span class="t-label-sm muted">
          {#if pages <= 1}
            Menampilkan {rp(toIdx)} dari {rp(total)} key
          {:else}
            Menampilkan {rp(fromIdx)}–{rp(toIdx)} dari {rp(total)} key
          {/if}
        </span>
        <div class="pager__pills">
          <button
            type="button"
            class="page-pill"
            disabled={page <= 1}
            aria-disabled={page <= 1}
            onclick={() => void load(page - 1)}
          >
            Sebelumnya
          </button>
          <span class="page-pill" aria-current="page">Halaman {page} / {pages}</span>
          <button
            type="button"
            class="page-pill"
            disabled={page >= pages}
            aria-disabled={page >= pages}
            onclick={() => void load(page + 1)}
          >
            Berikutnya
          </button>
        </div>
      </div>
    {:else if filtered}
      <EmptyState
        icon="search"
        title="Tidak ada key yang cocok"
        text="Coba kata kunci lain atau ubah filter status."
      />
    {:else}
      <EmptyState
        icon="inbox"
        title="Belum ada API key"
        text="Terbitkan key pertama untuk mulai memakai addon."
        actionLabel="Tambah API Key"
        actionIcon="add"
        onAction={openCreate}
      />
    {/if}
  </div>

  <!-- Modal Tambah API Key -->
  <ModalDialog
    open={createOpen}
    title="Tambah API Key"
    subtitle="Atur batas khusus untuk key ini, atau biarkan ikut global."
    icon="vpn_key"
    size="md"
    onClose={() => (createOpen = false)}
  >
    <form class="stack gap-16" onsubmit={handleCreateSubmit} novalidate>
      {#if createError}
        <Alert kind="error" text={createError} />
      {/if}

      <div class="field">
        <label class="field__label field__label--sm" for="tambah-nama">Nama Addon</label>
        <!-- svelte-ignore a11y_autofocus -->
        <input
          class="input"
          id="tambah-nama"
          type="text"
          bind:value={createName}
          placeholder="Contoh: StudioEQ Addon"
          maxlength={40}
          autocomplete="off"
          required
          autofocus
        />
      </div>

      <div class="field">
        <label class="field__label field__label--sm" for="tambah-tier">Template Tier (opsional)</label>
        <div class="select-wrap">
          <select
            class="select"
            id="tambah-tier"
            value={createTier}
            onchange={(e) => onCreateTierChange((e.currentTarget as HTMLSelectElement).value)}
          >
            <option value="">Kustom / ikut batas global</option>
            {#if dynamicTiers.length > 0}
              {#each dynamicTiers as t (t.slug)}
                <option value={t.slug}>{t.name}</option>
              {/each}
            {:else}
              <option value="free">Free</option>
              <option value="pro">Pro</option>
              <option value="premium">Premium</option>
            {/if}
          </select>
          <Icon name="expand_more" size={15} />
        </div>
        {#if selectedTemplate}
          <span class="t-label-sm muted">
            Bawaan {createTier.toUpperCase()}: {selectedTemplate.key_days} hari · {selectedTemplate.daily_tracks > 0 ? `${selectedTemplate.daily_tracks} track` : 'global'} · {fmtTemplateGB(selectedTemplate.daily_mb)} · {selectedTemplate.slots > 0 ? `${selectedTemplate.slots} slot` : 'global'} · {selectedTemplate.unlimited ? 'Unlimited' : 'Terbatas'}. Kosongkan angka untuk ikut template, isi 0 untuk batas global.
          </span>
        {/if}
      </div>

      <div class="field__row">
        <div class="field">
          <label class="field__label field__label--sm" for="tambah-track">Kuota harian (track)</label>
          <div class="number-box">
            <input
              id="tambah-track"
              type="number"
              min={0}
              max={limits.max_per_key}
              inputmode="numeric"
              placeholder={selectedTemplate ? (selectedTemplate.daily_tracks > 0 ? String(selectedTemplate.daily_tracks) : 'global') : ''}
              bind:value={createTracks}
            />
            <span class="number-box__unit">track/hari</span>
          </div>
        </div>
        <div class="field">
          <label class="field__label field__label--sm" for="tambah-gb">Batas data harian</label>
          <div class="number-box">
            <input
              id="tambah-gb"
              type="number"
              min={0}
              max={limits.budget_gb}
              step="any"
              inputmode="decimal"
              placeholder={selectedTemplate ? fmtTemplateGB(selectedTemplate.daily_mb) : ''}
              bind:value={createGB}
            />
            <span class="number-box__unit">GB/hari</span>
          </div>
        </div>
      </div>

      <div class="field">
        <label class="field__label field__label--sm" for="tambah-slots">Stream bersamaan</label>
        <div class="number-box">
          <input
            id="tambah-slots"
            type="number"
            min={0}
            max={64}
            inputmode="numeric"
            placeholder={selectedTemplate ? (selectedTemplate.slots > 0 ? String(selectedTemplate.slots) : 'global') : ''}
            bind:value={createSlots}
          />
          <span class="number-box__unit">per IP</span>
        </div>
      </div>

      <div class="toggle-row" data-on={createUnlimited ? 'true' : undefined}>
        <div class="toggle-row__text">
          <span class="t-title-md">Tanpa batas (unlimited)</span>
          <span class="t-label-sm muted">
            {#if selectedTemplate && !createUnlimitedOverridden}
              Mengikuti template {createTier.toUpperCase()}: {createUnlimited ? 'Unlimited (melewati kuota per IP & budget).' : 'Terbatas (mengikuti kuota & budget).'}
            {:else if createUnlimited}
              Key ini tidak dihitung ke kuota per IP maupun budget.
            {:else}
              Key ini mengikuti kuota per IP dan budget server.
            {/if}
          </span>
        </div>
        <button
          type="button"
          class="switch"
          role="switch"
          aria-checked={createUnlimited}
          aria-label="Tanpa batas (unlimited)"
          onclick={() => {
            createUnlimited = !createUnlimited;
            createUnlimitedOverridden = true;
          }}
        ></button>
      </div>

      <div class="info-line">
        <Icon name="shield_lock" size={13} />
        <span>Masa berlaku {limits.days} hari, mengikuti Pengaturan.</span>
      </div>

      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={createBusy} onclick={() => (createOpen = false)}>
          Batal
        </button>
        <button type="submit" class="btn btn--primary" disabled={createBusy}>
          <Icon name="check" size={15} />
          <span>{createBusy ? 'Menerbitkan...' : 'Terbitkan Key'}</span>
        </button>
      </div>
    </form>
  </ModalDialog>

  <!-- Modal Edit API Key -->
  <ModalDialog
    open={editTarget !== null}
    title="Edit API Key"
    subtitle="Semua batasan, status, dan masa berlaku bisa diubah admin."
    icon="edit"
    size="md"
    onClose={() => (editTarget = null)}
  >
    {#if editTarget}
      <form class="stack gap-16" onsubmit={handleEditSubmit} novalidate>
        {#if editError}
          <Alert kind="error" text={editError} />
        {/if}

        <div class="field">
          <label class="field__label field__label--sm" for="edit-nama">Nama Addon</label>
          <input
            class="input"
            id="edit-nama"
            type="text"
            bind:value={editName}
            maxlength={40}
            autocomplete="off"
          />
        </div>

        <div class="field">
          <span class="field__label field__label--sm">API Key</span>
          <div class="readonly-box">
            <span class="readonly-box__value">
              <Icon name="vpn_key" size={15} />
              <code class="t-mono-md">{editTarget.masked}</code>
            </span>
          </div>
        </div>

        <div class="spread">
          <div class="card__text">
            <span class="t-title-md">Status</span>
            <span class="t-label-sm muted">Dicabut bisa dipulihkan; hapus tidak.</span>
          </div>
          <div class="segmented" role="radiogroup" aria-label="Status key">
            <button
              type="button"
              class="segmented__item"
              role="radio"
              aria-checked={editStatus === 'aktif'}
              onclick={() => (editStatus = 'aktif')}
            >
              <Icon name="check" size={13} />
              <span>Aktif</span>
            </button>
            <button
              type="button"
              class="segmented__item is-off"
              role="radio"
              aria-checked={editStatus === 'dicabut'}
              onclick={() => (editStatus = 'dicabut')}
            >
              <Icon name="close" size={13} />
              <span>Dicabut</span>
            </button>
          </div>
        </div>

        <div class="field__row">
          <div class="field">
            <label class="field__label field__label--sm" for="edit-hari">Masa berlaku</label>
            <div class="number-box">
              <input
                id="edit-hari"
                type="number"
                min={1}
                max={limits.days}
                inputmode="numeric"
                bind:value={editDays}
              />
              <span class="number-box__unit">hari</span>
            </div>
          </div>
          <div class="field">
            <label class="field__label field__label--sm" for="edit-slot">Stream bersamaan</label>
            <div class="number-box">
              <input
                id="edit-slot"
                type="number"
                min={0}
                max={64}
                inputmode="numeric"
                bind:value={editSlots}
              />
              <span class="number-box__unit">per IP</span>
            </div>
          </div>
        </div>

        <div class="field__row">
          <div class="field">
            <label class="field__label field__label--sm" for="edit-track">Kuota harian (track)</label>
            <div class="number-box">
              <input
                id="edit-track"
                type="number"
                min={0}
                max={limits.max_per_key}
                inputmode="numeric"
                bind:value={editTracks}
              />
              <span class="number-box__unit">track/hari</span>
            </div>
          </div>
          <div class="field">
            <label class="field__label field__label--sm" for="edit-data">Batas data harian</label>
            <div class="number-box">
              <input
                id="edit-data"
                type="number"
                min={0}
                max={limits.budget_gb}
                step="any"
                inputmode="decimal"
                bind:value={editGB}
              />
              <span class="number-box__unit">GB/hari</span>
            </div>
          </div>
        </div>

        <div class="toggle-row" data-on={editUnlimited ? 'true' : undefined}>
          <div class="toggle-row__text">
            <span class="t-title-md">Tanpa batas (unlimited)</span>
            <span class="t-label-sm muted">
              {editUnlimited
                ? 'Key ini tidak dihitung ke kuota per IP maupun budget.'
                : 'Melewati kuota per IP dan budget server.'}
            </span>
          </div>
          <button
            type="button"
            class="switch"
            role="switch"
            aria-checked={editUnlimited}
            aria-label="Tanpa batas (unlimited)"
            onclick={() => (editUnlimited = !editUnlimited)}
          ></button>
        </div>

        <div class="modal__footer">
          <button type="button" class="btn btn--secondary" disabled={editBusy} onclick={() => (editTarget = null)}>
            Batal
          </button>
          <button type="submit" class="btn btn--primary" disabled={editBusy}>
            <Icon name="check" size={15} />
            <span>{editBusy ? 'Menyimpan...' : 'Simpan Perubahan'}</span>
          </button>
        </div>
      </form>
    {/if}
  </ModalDialog>

  <KeyCredentialsModal
    open={issued !== null}
    plain={issued?.plain ?? ''}
    name={issued?.name ?? ''}
    days={issued?.days ?? limits.days}
    onClose={() => (issued = null)}
  />

  <ConfirmDialog
    open={deleteTarget !== null}
    title="Hapus API key permanen?"
    message="Key beserta riwayat pemakaiannya akan dihapus dan tidak bisa dipulihkan."
    details={deleteTarget
      ? [
          { label: 'Nama Addon', value: deleteTarget.name },
          { label: 'Key', value: deleteTarget.masked },
        ]
      : []}
    confirmLabel="Hapus permanen"
    busy={deleteBusy}
    onConfirm={confirmDelete}
    onCancel={() => (deleteTarget = null)}
  />

  <ConfirmDialog
    open={revokeAllOpen}
    title="Cabut semua API key?"
    message="Semua key aktif akan langsung ditolak oleh addon. Key yang dicabut masih bisa dipulihkan satu per satu."
    confirmLabel="Ya, cabut semua"
    busy={revokeAllBusy}
    onConfirm={confirmRevokeAll}
    onCancel={() => (revokeAllOpen = false)}
  />
</AppShell>
