<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Alert from '../components/Alert.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import AdminBillingPanel from '../components/AdminBillingPanel.svelte';
  import {
    api,
    ApiError,
    type ApiSettingsValues,
    type ApiTierDef,
    type ApiTierInput,
    type ApiTierTemplate,
    type ApiTierTemplates,
    type TierBadgeColor,
  } from '../lib/api';
  import { setRegistrationOpen } from '../lib/session.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { gb, pct } from '../lib/format';

  type SectionTab = 'all' | 'quotas' | 'budget' | 'access' | 'billing';

  const BOUNDS: Record<keyof ApiSettingsValues, { min: number; max: number; label: string }> = {
    durasi_maksimal_key: { min: 1, max: 30, label: 'Durasi maksimal' },
    kuota_per_ip: { min: 1, max: 10000, label: 'Kuota per IP' },
    kuota_maks_per_key: { min: 1, max: 1000, label: 'Kuota maksimal per key' },
    budget_harian: { min: 1, max: 10000, label: 'Budget harian' },
    stream_bersamaan: { min: 1, max: 64, label: 'Stream bersamaan' },
    buat_key_per_jam: { min: 1, max: 120, label: 'Pembuatan key per jam' },
    stream_free: { min: 0, max: 1, label: 'Stream Free' },
    stream_pro: { min: 0, max: 1, label: 'Stream Pro' },
    stream_premium: { min: 0, max: 1, label: 'Stream Premium' },
    download_free: { min: 0, max: 1, label: 'Download Free' },
    download_pro: { min: 0, max: 1, label: 'Download Pro' },
    download_premium: { min: 0, max: 1, label: 'Download Premium' },
    allow_registration: { min: 0, max: 1, label: 'Pendaftaran Publik' },
  };

  const PRESETS: Array<{ id: string; label: string; desc: string; values: Partial<ApiSettingsValues> }> = [
    {
      id: 'strict',
      label: 'Ketat',
      desc: 'Personal / hemat bandwidth',
      values: {
        durasi_maksimal_key: 7,
        kuota_per_ip: 40,
        kuota_maks_per_key: 25,
        budget_harian: 10,
        stream_bersamaan: 2,
        buat_key_per_jam: 3,
      },
    },
    {
      id: 'balanced',
      label: 'Seimbang',
      desc: 'Default rekomendasi',
      values: {
        durasi_maksimal_key: 30,
        kuota_per_ip: 120,
        kuota_maks_per_key: 60,
        budget_harian: 20,
        stream_bersamaan: 3,
        buat_key_per_jam: 5,
      },
    },
    {
      id: 'generous',
      label: 'Lega',
      desc: 'Keluarga & banyak perangkat',
      values: {
        durasi_maksimal_key: 30,
        kuota_per_ip: 300,
        kuota_maks_per_key: 150,
        budget_harian: 100,
        stream_bersamaan: 8,
        buat_key_per_jam: 15,
      },
    },
  ];

  const TIER_ROWS: Array<{
    tier: string;
    desc: string;
    streamKey: keyof ApiSettingsValues;
    downloadKey: keyof ApiSettingsValues;
  }> = [
    {
      tier: 'Free',
      desc: 'Akun standar baru',
      streamKey: 'stream_free',
      downloadKey: 'download_free',
    },
    {
      tier: 'Pro',
      desc: 'Pelanggan menengah',
      streamKey: 'stream_pro',
      downloadKey: 'download_pro',
    },
    {
      tier: 'Premium',
      desc: 'Akses penuh tanpa batas kuota harian',
      streamKey: 'stream_premium',
      downloadKey: 'download_premium',
    },
  ];

  let loading = $state(true);
  let saving = $state(false);
  let errorMsg = $state('');
  let invalidField = $state<string | null>(null);
  let savedFeedback = $state('');
  let activeSection = $state<SectionTab>('all');
  let pendingReviewCount = $state(0);

  const DEFAULT_TIER_TEMPLATES: ApiTierTemplates = {
    free: { key_days: 7, daily_tracks: 20, daily_mb: 1024, slots: 1, unlimited: false, vault_quota_gb: 1, byo_enabled: false },
    pro: { key_days: 30, daily_tracks: 60, daily_mb: 5120, slots: 2, unlimited: false, vault_quota_gb: 10, byo_enabled: true },
    premium: { key_days: 30, daily_tracks: 0, daily_mb: 0, slots: 0, unlimited: false, vault_quota_gb: 20, byo_enabled: true },
  };

  function cloneTemplates(raw?: Partial<ApiTierTemplates>): ApiTierTemplates {
    const merge = (base: ApiTierTemplate, p?: Partial<ApiTierTemplate>): ApiTierTemplate => ({
      key_days: Number(p?.key_days ?? base.key_days),
      daily_tracks: Number(p?.daily_tracks ?? base.daily_tracks),
      daily_mb: Number(p?.daily_mb ?? base.daily_mb),
      slots: Number(p?.slots ?? base.slots),
      unlimited: Boolean(p?.unlimited ?? base.unlimited),
      vault_quota_gb: Number(p?.vault_quota_gb ?? base.vault_quota_gb),
      byo_enabled: Boolean(p?.byo_enabled ?? base.byo_enabled),
    });
    return {
      free: merge(DEFAULT_TIER_TEMPLATES.free, raw?.free),
      pro: merge(DEFAULT_TIER_TEMPLATES.pro, raw?.pro),
      premium: merge(DEFAULT_TIER_TEMPLATES.premium, raw?.premium),
    };
  }

  const TIER_COLORS: Array<{ id: TierBadgeColor; label: string }> = [
    { id: 'neutral', label: 'Neutral' },
    { id: 'blue', label: 'Blue' },
    { id: 'gold', label: 'Gold' },
    { id: 'emerald', label: 'Emerald' },
    { id: 'violet', label: 'Violet' },
    { id: 'rose', label: 'Rose' },
  ];

  let initial = $state<ApiSettingsValues | null>(null);
  let initialTemplates = $state<ApiTierTemplates | null>(null);
  let templates = $state<ApiTierTemplates>(cloneTemplates());
  let tiers = $state<ApiTierDef[]>([]);
  let tierModalOpen = $state(false);
  let tierEditingSlug = $state<string | null>(null);
  let tierDraft = $state<ApiTierInput>({
    slug: '',
    name: '',
    badge_color: 'blue',
    sort_order: 40,
    is_default: false,
    can_stream: true,
    can_download: true,
    exempt_stream_quota: false,
    byo_enabled: true,
    vault_quota_gb: 10,
    vault_unlimited: false,
    key_days: 30,
    daily_tracks: 60,
    daily_tracks_unlimited: false,
    daily_mb: 5120,
    daily_mb_unlimited: false,
    slots: 2,
    slots_unlimited: false,
    key_unlimited: false,
    price_monthly_idr: 0,
    price_yearly_idr: 0,
    is_purchasable: false,
    description: '',
  });
  let tierModalError = $state('');
  let tierModalBusy = $state(false);
  let tierDeleteTarget = $state<ApiTierDef | null>(null);
  let tierDeleteBusy = $state(false);

  function openCreateTier() {
    tierEditingSlug = null;
    const nextOrder = tiers.reduce((acc, t) => Math.max(acc, t.sort_order), 0) + 10;
    tierDraft = {
      slug: '',
      name: '',
      badge_color: 'violet',
      sort_order: nextOrder,
      is_default: false,
      can_stream: true,
      can_download: true,
      exempt_stream_quota: false,
      byo_enabled: true,
      vault_quota_gb: 10,
      vault_unlimited: false,
      key_days: 30,
      daily_tracks: 60,
      daily_tracks_unlimited: false,
      daily_mb: 5120,
      daily_mb_unlimited: false,
      slots: 2,
      slots_unlimited: false,
      key_unlimited: false,
      price_monthly_idr: 0,
      price_yearly_idr: 0,
      is_purchasable: false,
      description: '',
    };
    tierModalError = '';
    tierModalOpen = true;
  }

  function openEditTier(t: ApiTierDef) {
    tierEditingSlug = t.slug;
    tierDraft = {
      slug: t.slug,
      name: t.name,
      badge_color: t.badge_color,
      sort_order: t.sort_order,
      is_default: t.is_default,
      can_stream: t.can_stream,
      can_download: t.can_download,
      exempt_stream_quota: t.exempt_stream_quota,
      byo_enabled: t.byo_enabled,
      vault_quota_gb: t.vault_quota_gb,
      vault_unlimited: t.vault_unlimited,
      key_days: t.key_days,
      daily_tracks: t.daily_tracks,
      daily_tracks_unlimited: t.daily_tracks_unlimited,
      daily_mb: t.daily_mb,
      daily_mb_unlimited: t.daily_mb_unlimited,
      slots: t.slots,
      slots_unlimited: t.slots_unlimited,
      key_unlimited: t.key_unlimited,
      price_monthly_idr: t.price_monthly_idr ?? 0,
      price_yearly_idr: t.price_yearly_idr ?? 0,
      is_purchasable: Boolean(t.is_purchasable),
      description: t.description ?? '',
    };
    tierModalError = '';
    tierModalOpen = true;
  }

  function applyUnlimitedAll() {
    tierDraft = {
      ...tierDraft,
      can_stream: true,
      can_download: true,
      exempt_stream_quota: true,
      byo_enabled: true,
      vault_unlimited: true,
      daily_tracks_unlimited: true,
      daily_mb_unlimited: true,
      slots_unlimited: true,
      key_unlimited: true,
    };
  }

  async function refreshTiersOnly() {
    const res = await api.listTiers();
    tiers = res.tiers ?? [];
  }

  async function handleTierSave(event: SubmitEvent) {
    event.preventDefault();
    if (tierModalBusy) return;
    const slug = (tierEditingSlug ?? tierDraft.slug).trim().toLowerCase();
    if (!tierEditingSlug && !/^[a-z0-9][a-z0-9_-]{0,31}$/.test(slug)) {
      tierModalError = 'Slug hanya boleh huruf kecil, angka, "-" atau "_" (1–32 karakter).';
      return;
    }
    if (!tierDraft.name.trim()) {
      tierModalError = 'Nama tampilan tier wajib diisi.';
      return;
    }
    tierModalBusy = true;
    tierModalError = '';
    try {
      const payload: ApiTierInput = {
        ...tierDraft,
        slug,
        name: tierDraft.name.trim(),
        sort_order: Number(tierDraft.sort_order) || 0,
        vault_quota_gb: Number(tierDraft.vault_quota_gb) || 0,
        key_days: Number(tierDraft.key_days) || 30,
        daily_tracks: Number(tierDraft.daily_tracks) || 0,
        daily_mb: Number(tierDraft.daily_mb) || 0,
        slots: Number(tierDraft.slots) || 0,
        price_monthly_idr: Number(tierDraft.price_monthly_idr) || 0,
        price_yearly_idr: Number(tierDraft.price_yearly_idr) || 0,
        is_purchasable: Boolean(tierDraft.is_purchasable),
        description: (tierDraft.description ?? '').trim(),
      };
      if (tierEditingSlug) {
        await api.updateTier(tierEditingSlug, payload);
        showToast(`Tier "${payload.name}" diperbarui.`, 'success');
      } else {
        await api.createTier(payload);
        showToast(`Tier "${payload.name}" ditambahkan.`, 'success');
      }
      tierModalOpen = false;
      await refreshTiersOnly();
    } catch (err) {
      tierModalError = err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan tier.';
    } finally {
      tierModalBusy = false;
    }
  }

  async function confirmDeleteTier() {
    if (!tierDeleteTarget || tierDeleteBusy) return;
    tierDeleteBusy = true;
    errorMsg = '';
    try {
      await api.deleteTier(tierDeleteTarget.slug);
      showToast(`Tier "${tierDeleteTarget.name}" dihapus.`, 'success');
      tierDeleteTarget = null;
      await refreshTiersOnly();
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus tier.';
      tierDeleteTarget = null;
    } finally {
      tierDeleteBusy = false;
    }
  }
  let form = $state<ApiSettingsValues>({
    durasi_maksimal_key: 30,
    kuota_per_ip: 120,
    kuota_maks_per_key: 60,
    budget_harian: 20,
    stream_bersamaan: 3,
    buat_key_per_jam: 5,
    stream_free: 1,
    stream_pro: 1,
    stream_premium: 1,
    download_free: 0,
    download_pro: 1,
    download_premium: 1,
    allow_registration: 1,
  });
  let budgetUsed = $state(0);
  let budgetTotal = $state(20 * 1024 * 1024 * 1024);

  let changedCount = $derived.by(() => {
    if (!initial) return 0;
    let n = 0;
    for (const key of Object.keys(BOUNDS) as Array<keyof ApiSettingsValues>) {
      if (Number(form[key]) !== Number(initial[key])) n += 1;
    }
    if (initialTemplates) {
      for (const tier of ['free', 'pro', 'premium'] as Array<'free' | 'pro' | 'premium'>) {
        const a = templates[tier];
        const b = initialTemplates[tier];
        if (
          Number(a.key_days) !== Number(b.key_days) ||
          Number(a.daily_tracks) !== Number(b.daily_tracks) ||
          Number(a.daily_mb) !== Number(b.daily_mb) ||
          Number(a.slots) !== Number(b.slots) ||
          Boolean(a.unlimited) !== Boolean(b.unlimited) ||
          Number(a.vault_quota_gb) !== Number(b.vault_quota_gb) ||
          Boolean(a.byo_enabled) !== Boolean(b.byo_enabled)
        ) {
          n += 1;
        }
      }
    }
    return n;
  });
  let dirty = $derived(changedCount > 0);

  let previewBudgetTotal = $derived(
    Number.isFinite(Number(form.budget_harian)) && Number(form.budget_harian) > 0
      ? Number(form.budget_harian) * 1024 * 1024 * 1024
      : budgetTotal,
  );
  let budgetPct = $derived(pct(budgetUsed, previewBudgetTotal));
  let regOpen = $derived(Number(form.allow_registration) === 1);

  function normalize(raw: ApiSettingsValues): ApiSettingsValues {
    return {
      durasi_maksimal_key: Number(raw.durasi_maksimal_key),
      kuota_per_ip: Number(raw.kuota_per_ip),
      kuota_maks_per_key: Number(raw.kuota_maks_per_key),
      budget_harian: Number(raw.budget_harian),
      stream_bersamaan: Number(raw.stream_bersamaan),
      buat_key_per_jam: Number(raw.buat_key_per_jam),
      stream_free: raw.stream_free ?? 1,
      stream_pro: raw.stream_pro ?? 1,
      stream_premium: raw.stream_premium ?? 1,
      download_free: raw.download_free ?? 0,
      download_pro: raw.download_pro ?? 1,
      download_premium: raw.download_premium ?? 1,
      allow_registration: raw.allow_registration ?? 1,
    };
  }

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const res = await api.getSettings();
      const norm = normalize(res.settings);
      const tpls = cloneTemplates(res.tier_templates);
      initial = { ...norm };
      form = { ...norm };
      initialTemplates = cloneTemplates(tpls);
      templates = cloneTemplates(tpls);
      tiers = res.tiers ?? [];
      setRegistrationOpen(Number(norm.allow_registration) === 1);
      budgetUsed = res.budget_used;
      budgetTotal = res.budget_total;
      pendingReviewCount = res.pending_billing_review ?? 0;
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memuat pengaturan.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });

  function resetChanges() {
    if (!initial) return;
    form = { ...initial };
    if (initialTemplates) {
      templates = cloneTemplates(initialTemplates);
    }
    invalidField = null;
    errorMsg = '';
    savedFeedback = '';
  }

  function applyPreset(values: Partial<ApiSettingsValues>) {
    form = { ...form, ...values };
    savedFeedback = '';
    errorMsg = '';
    invalidField = null;
  }

  function stepField(key: keyof ApiSettingsValues, delta: number) {
    const b = BOUNDS[key];
    const next = Math.min(b.max, Math.max(b.min, (Number(form[key]) || b.min) + delta));
    form[key] = next;
    savedFeedback = '';
  }

  function toggleKey(key: keyof ApiSettingsValues) {
    form[key] = Number(form[key]) === 1 ? 0 : 1;
    savedFeedback = '';
  }

  function validateClient(): { field: keyof ApiSettingsValues; message: string } | null {
    for (const key of Object.keys(BOUNDS) as Array<keyof ApiSettingsValues>) {
      const b = BOUNDS[key];
      const val = Number(form[key]);
      if (!Number.isInteger(val) || val < b.min || val > b.max) {
        if (key === 'durasi_maksimal_key') {
          return {
            field: key,
            message: 'Durasi maksimal harus antara 1 sampai 30 hari. Nilai lama dipakai.',
          };
        }
        return {
          field: key,
          message: `${b.label} harus antara ${b.min} sampai ${b.max}. Nilai lama dipakai.`,
        };
      }
    }
    for (const tier of ['free', 'pro', 'premium'] as Array<'free' | 'pro' | 'premium'>) {
      const tpl = templates[tier];
      const checks: Array<[string, number, number, number]> = [
        ['key_days', Number(tpl.key_days), 1, 30],
        ['daily_tracks', Number(tpl.daily_tracks), 0, 1000],
        ['daily_mb', Number(tpl.daily_mb), 0, 1024000],
        ['slots', Number(tpl.slots), 0, 64],
        ['vault_quota_gb', Number(tpl.vault_quota_gb), 0, 10000],
      ];
      for (const [k, v, lo, hi] of checks) {
        if (!Number.isInteger(v) || v < lo || v > hi) {
          return {
            field: 'durasi_maksimal_key',
            message: `Template ${tier.toUpperCase()} (${k}) harus antara ${lo} sampai ${hi}.`,
          };
        }
      }
    }
    return null;
  }

  async function handleSubmit(event: SubmitEvent) {
    event.preventDefault();
    if (saving) return;

    savedFeedback = '';
    invalidField = null;
    errorMsg = '';

    const bad = validateClient();
    if (bad) {
      invalidField = bad.field;
      errorMsg = bad.message;
      return;
    }

    saving = true;
    try {
      const normForm = normalize(form);
      // Editor tier dinamis (/api/v1/tiers) menjadi sumber kebenaran untuk izin
      // stream/download & template tier, jadi simpan pengaturan global tidak mengirim
      // nilai warisan stream_*/download_*/tier_templates yang bisa menimpa tier.
      const res = await api.putSettings({
        durasi_maksimal_key: normForm.durasi_maksimal_key,
        kuota_per_ip: normForm.kuota_per_ip,
        kuota_maks_per_key: normForm.kuota_maks_per_key,
        budget_harian: normForm.budget_harian,
        stream_bersamaan: normForm.stream_bersamaan,
        buat_key_per_jam: normForm.buat_key_per_jam,
        allow_registration: normForm.allow_registration,
      });
      const norm = normalize(res.settings);
      const tpls = cloneTemplates(res.tier_templates ?? templates);
      initial = { ...norm };
      form = { ...norm };
      initialTemplates = cloneTemplates(tpls);
      templates = cloneTemplates(tpls);
      if (res.tiers) tiers = res.tiers;
      setRegistrationOpen(Number(norm.allow_registration) === 1);
      budgetUsed = res.budget_used;
      budgetTotal = res.budget_total;
      pendingReviewCount = res.pending_billing_review ?? 0;
      savedFeedback = 'Pengaturan disimpan. Berlaku untuk request berikutnya.';
      showToast(savedFeedback, 'success');
    } catch (err) {
      if (err instanceof ApiError) {
        invalidField = err.field ?? null;
        errorMsg = err.detail || err.message;
      } else {
        errorMsg = 'Gagal menyimpan pengaturan.';
      }
    } finally {
      saving = false;
    }
  }

  function showSection(tab: SectionTab): boolean {
    return activeSection === 'all' || activeSection === tab;
  }
</script>

<AppShell nav="admin" active="pengaturan">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Pengaturan</h1>
      <p class="t-body-md muted">Atur kuota, batas server, pendaftaran publik, dan izin tiap tier dalam satu layar.</p>
    </div>
    <div class="set-head-actions only-desktop">
      {#if dirty}
        <button type="button" class="btn btn--secondary" onclick={resetChanges} disabled={saving}>
          Batalkan
        </button>
      {/if}
      <button
        type="submit"
        class="btn btn--primary"
        form="form-pengaturan"
        disabled={saving || loading}
      >
        <Icon name="check" size={15} />
        <span>{saving ? 'Menyimpan...' : 'Simpan Perubahan'}</span>
      </button>
    </div>
  </div>

  <Subnav kind="admin" active="pengaturan" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {:else if savedFeedback}
    <Alert kind="success" text={savedFeedback} />
  {/if}

  {#if loading}
    <div class="loading-shell">Memuat pengaturan...</div>
  {:else}
    <!-- Bar status ringkas + filter cepat + preset 1 klik -->
    <div class="set-toolbar">
      <div class="set-tabs" role="tablist" aria-label="Kategori pengaturan">
        {#each [
          ['all', 'Semua'],
          ['quotas', 'Kuota & Key'],
          ['budget', 'Budget & Teknis'],
          ['access', 'Akses Tier'],
          ['billing', pendingReviewCount > 0 ? `Pembayaran (${pendingReviewCount})` : 'Pembayaran'],
        ] as [id, label]}
          <button
            type="button"
            role="tab"
            class="set-tab"
            class:is-active={activeSection === id}
            aria-selected={activeSection === id}
            onclick={() => (activeSection = id as SectionTab)}
          >
            {label}
          </button>
        {/each}
      </div>

      {#if activeSection !== 'billing'}
        <div class="set-presets" aria-label="Preset kuota cepat">
          <span class="t-label-sm muted">Preset:</span>
          {#each PRESETS as preset (preset.id)}
            <button
              type="button"
              class="set-preset-chip"
              title={preset.desc}
              onclick={() => applyPreset(preset.values)}
            >
              {preset.label}
            </button>
          {/each}
        </div>
      {/if}
    </div>

    {#if activeSection === 'billing'}
      <AdminBillingPanel onPendingCountChange={(n) => (pendingReviewCount = n)} />
    {:else}
    <!-- Ringkasan status live -->
    <div class="set-summary-strip">
      <div class="set-summary-item">
        <div class="set-summary-head">
          <span class="t-label-sm muted">Budget hari ini</span>
          <span class="t-label-sm cell-key">{gb(budgetUsed)} / {gb(previewBudgetTotal)} GB ({budgetPct}%)</span>
        </div>
        <div
          class="track"
          role="progressbar"
          aria-label="Budget terpakai hari ini"
          aria-valuenow={budgetPct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span class="track__fill track__fill--tertiary" style="width:{budgetPct}%"></span>
        </div>
      </div>

      <div class="set-summary-divider"></div>

      <div class="set-summary-meta">
        <div>
          <span class="t-label-sm muted">Pendaftaran</span>
          <strong class="set-status-pill" class:is-open={regOpen}>
            {regOpen ? 'Dibuka' : 'Ditutup'}
          </strong>
        </div>
        <div>
          <span class="t-label-sm muted">Max key</span>
          <strong class="cell-key">{form.durasi_maksimal_key}h</strong>
        </div>
        <div>
          <span class="t-label-sm muted">Stream / IP</span>
          <strong class="cell-key">{form.stream_bersamaan}x</strong>
        </div>
      </div>
    </div>

    <form id="form-pengaturan" onsubmit={handleSubmit} novalidate class="set-form">
      <div class="set-cards-grid">
        {#if showSection('quotas')}
          <section class="setting-card" aria-labelledby="set-quotas-title">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-quotas-title">Kuota &amp; Masa Berlaku Key</h2>
                <p class="t-label-sm muted">Kendali umur key baru dan jatah harian per pengguna.</p>
              </div>
              <span class="icon-tile icon-tile--sm icon-tile--info"><Icon name="key" size={17} /></span>
            </div>

            <div class="set-row-list">
              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-durasi-input">Durasi maksimal</label>
                  <p class="setting__hint">Batas umur key baru (1–30 hari).</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi durasi" onclick={() => stepField('durasi_maksimal_key', -1)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-durasi-input"
                      name="durasi_maksimal_key"
                      type="number"
                      min={1}
                      max={30}
                      inputmode="numeric"
                      bind:value={form.durasi_maksimal_key}
                      aria-invalid={invalidField === 'durasi_maksimal_key' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">hari</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah durasi" onclick={() => stepField('durasi_maksimal_key', 1)}>+</button>
                </div>
              </div>

              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-kuota-ip">Kuota per IP</label>
                  <p class="setting__hint">Fairness track per hari per alamat IP (1–10.000).</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi kuota IP" onclick={() => stepField('kuota_per_ip', -10)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-kuota-ip"
                      name="kuota_per_ip"
                      type="number"
                      min={1}
                      max={10000}
                      inputmode="numeric"
                      bind:value={form.kuota_per_ip}
                      aria-invalid={invalidField === 'kuota_per_ip' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">trk</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah kuota IP" onclick={() => stepField('kuota_per_ip', 10)}>+</button>
                </div>
              </div>

              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-kuota-key">Kuota maksimal per key</label>
                  <p class="setting__hint">Batas atas bila admin mengatur key khusus (1–1.000).</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi kuota key" onclick={() => stepField('kuota_maks_per_key', -10)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-kuota-key"
                      name="kuota_maks_per_key"
                      type="number"
                      min={1}
                      max={1000}
                      inputmode="numeric"
                      bind:value={form.kuota_maks_per_key}
                      aria-invalid={invalidField === 'kuota_maks_per_key' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">trk</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah kuota key" onclick={() => stepField('kuota_maks_per_key', 10)}>+</button>
                </div>
              </div>
            </div>
          </section>
        {/if}

        {#if showSection('budget')}
          <section class="setting-card" aria-labelledby="set-budget-title">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-budget-title">Budget &amp; Batas Teknis</h2>
                <p class="t-label-sm muted">Reset 00:00 WIB dan perlindungan dasar lapisan HTTP.</p>
              </div>
              <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="speed" size={17} /></span>
            </div>

            <div class="set-row-list">
              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-budget-input">Budget harian</label>
                  <p class="setting__hint">Total data keluar sebelum ditolak sampai 00:00 WIB.</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi budget" onclick={() => stepField('budget_harian', -5)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-budget-input"
                      name="budget_harian"
                      type="number"
                      min={1}
                      max={10000}
                      inputmode="numeric"
                      bind:value={form.budget_harian}
                      aria-invalid={invalidField === 'budget_harian' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">GB</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah budget" onclick={() => stepField('budget_harian', 5)}>+</button>
                </div>
              </div>

              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-slots">Stream bersamaan</label>
                  <p class="setting__hint">Batas stream aktif per IP dalam satu waktu (1–64).</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi stream bersamaan" onclick={() => stepField('stream_bersamaan', -1)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-slots"
                      name="stream_bersamaan"
                      type="number"
                      min={1}
                      max={64}
                      inputmode="numeric"
                      bind:value={form.stream_bersamaan}
                      aria-invalid={invalidField === 'stream_bersamaan' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">x</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah stream bersamaan" onclick={() => stepField('stream_bersamaan', 1)}>+</button>
                </div>
              </div>

              <div class="set-row">
                <div class="set-row__text">
                  <label class="setting__label" for="set-buat">Pembuatan key</label>
                  <p class="setting__hint">Batas pembuatan key per akun per jam (1–120).</p>
                </div>
                <div class="set-stepper">
                  <button type="button" class="set-step-btn" aria-label="Kurangi batas key" onclick={() => stepField('buat_key_per_jam', -1)}>−</button>
                  <div class="number-box set-num">
                    <input
                      id="set-buat"
                      name="buat_key_per_jam"
                      type="number"
                      min={1}
                      max={120}
                      inputmode="numeric"
                      bind:value={form.buat_key_per_jam}
                      aria-invalid={invalidField === 'buat_key_per_jam' ? 'true' : undefined}
                      required
                    />
                    <span class="number-box__unit">/jam</span>
                  </div>
                  <button type="button" class="set-step-btn" aria-label="Tambah batas key" onclick={() => stepField('buat_key_per_jam', 1)}>+</button>
                </div>
              </div>
            </div>
          </section>
        {/if}
      </div>

      {#if showSection('access')}
        <section class="setting-card" aria-labelledby="set-akses-title">
          <div class="setting-card__head">
            <div class="card__text">
              <h2 class="t-title-lg" id="set-akses-title">Izin Akses Tier &amp; Pendaftaran</h2>
              <p class="t-label-sm muted">Berlaku untuk katalog Global. Vault pribadi milik sendiri selalu dapat diakses &amp; diunduh pemiliknya.</p>
            </div>
            <span class="icon-tile icon-tile--sm"><Icon name="shield_lock" size={17} /></span>
          </div>

          <div class="set-matrix" role="table" aria-label="Matriks izin tier">
            <div class="set-matrix__row set-matrix__head" role="row">
              <span role="columnheader">Tier</span>
              <span role="columnheader">Streaming</span>
              <span role="columnheader">Unduh Offline</span>
            </div>
            {#each TIER_ROWS as row (row.tier)}
              {@const streamOn = Number(form[row.streamKey]) === 1}
              {@const dlOn = Number(form[row.downloadKey]) === 1}
              <div class="set-matrix__row" role="row">
                <div class="set-matrix__tier" role="cell">
                  <strong>{row.tier}</strong>
                  <span class="t-label-sm muted">{row.desc}</span>
                </div>
                <div role="cell">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={streamOn}
                    aria-label={`Stream — ${row.tier}`}
                    class="set-switch"
                    class:is-on={streamOn}
                    onclick={() => toggleKey(row.streamKey)}
                  >
                    <span class="set-switch__thumb"></span>
                    <span class="set-switch__txt">{streamOn ? 'Aktif' : 'Mati'}</span>
                  </button>
                </div>
                <div role="cell">
                  <button
                    type="button"
                    role="switch"
                    aria-checked={dlOn}
                    aria-label={`Download — ${row.tier}`}
                    class="set-switch"
                    class:is-on={dlOn}
                    onclick={() => toggleKey(row.downloadKey)}
                  >
                    <span class="set-switch__thumb"></span>
                    <span class="set-switch__txt">{dlOn ? 'Aktif' : 'Mati'}</span>
                  </button>
                </div>
              </div>
            {/each}
          </div>

          <div class="set-reg-card">
            <div class="set-row__text">
              <div class="set-reg-title">
                <strong>Pendaftaran akun publik</strong>
                <span class="set-status-pill" class:is-open={regOpen}>
                  {regOpen ? 'Dibuka' : 'Ditutup'}
                </span>
              </div>
              <p class="setting__hint">
                Saat ditutup, halaman <code>/daftar</code> dan endpoint <code>POST /api/v1/register</code> menolak pendaftaran baru (HTTP 403).
              </p>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={regOpen}
              aria-label="Pendaftaran akun publik dibuka"
              class="set-switch"
              class:is-on={regOpen}
              onclick={() => toggleKey('allow_registration')}
            >
              <span class="set-switch__thumb"></span>
              <span class="set-switch__txt">{regOpen ? 'Dibuka' : 'Ditutup'}</span>
            </button>
          </div>
        </section>

        <section class="setting-card" aria-labelledby="set-tier-tpl-title">
          <div class="setting-card__head">
            <div class="card__text">
              <h2 class="t-title-lg" id="set-tier-tpl-title">Manajemen Tier Kustom</h2>
              <p class="t-label-sm muted">
                Buat dan kelola tier tanpa batas jumlah dengan toggle <strong>Unlimited</strong> per opsi serta shortcut <strong>Unlimited All</strong>. Tier default otomatis dipakai untuk akun baru. Akun dengan role <strong>Owner</strong> otomatis bebas batas dan selalu memiliki BYO R2 aktif.
              </p>
            </div>
            <button type="button" class="btn btn--primary btn--sm" onclick={openCreateTier}>
              <Icon name="add" size={14} />
              <span>Tambah Tier</span>
            </button>
          </div>

          <div class="set-tier-tpl-grid">
            {#each tiers as t (t.slug)}
              <div class="set-tier-tpl-card">
                <div class="set-tier-tpl-card__head">
                  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
                    <span class={`tier-chip tier-chip--${t.badge_color}`}>{t.name}</span>
                    {#if t.is_default}
                      <span class="t-label-sm muted">Default</span>
                    {/if}
                  </div>
                  <span class="t-label-sm muted">{t.user_count} akun</span>
                </div>

                <div class="tier-summary-tags">
                  <span class="t-label-sm muted">Vault: <strong style="color:var(--ink);">{t.vault_unlimited ? 'Unlimited' : `${t.vault_quota_gb} GB`}</strong></span>
                  <span class="t-label-sm muted">· BYO: <strong style="color:var(--ink);">{t.byo_enabled ? 'Aktif' : 'Terkunci'}</strong></span>
                </div>
                <div class="tier-summary-tags">
                  <span class="t-label-sm muted">Stream: {t.can_stream ? 'Ya' : 'Tidak'}</span>
                  <span class="t-label-sm muted">· Download: {t.can_download ? 'Ya' : 'Tidak'}</span>
                  <span class="t-label-sm muted">· Bypass kuota: {t.exempt_stream_quota ? 'Ya' : 'Tidak'}</span>
                </div>
                <div class="tier-summary-tags">
                  <span class="t-label-sm muted">Key: {t.key_days}h</span>
                  <span class="t-label-sm muted">· Track: {t.daily_tracks_unlimited ? '∞' : t.daily_tracks || 'Global'}</span>
                  <span class="t-label-sm muted">· MB: {t.daily_mb_unlimited ? '∞' : t.daily_mb || 'Global'}</span>
                  <span class="t-label-sm muted">· Slot: {t.slots_unlimited ? '∞' : t.slots || 'Global'}</span>
                </div>
                {#if t.is_purchasable}
                  <div class="tier-summary-tags">
                    <span class="t-label-sm" style="color:var(--accent, #e4b467);">Dijual · Bln: Rp{(t.price_monthly_idr ?? 0).toLocaleString('id-ID')} · Thn: Rp{(t.price_yearly_idr ?? 0).toLocaleString('id-ID')}</span>
                  </div>
                {/if}

                <div class="tier-card-actions">
                  <button type="button" class="btn btn--secondary btn--sm" onclick={() => openEditTier(t)}>
                    <Icon name="tune" size={14} />
                    <span>Edit</span>
                  </button>
                  <button
                    type="button"
                    class="icon-btn icon-btn--sm icon-btn--danger-hover"
                    disabled={t.is_default}
                    title={t.is_default ? 'Tier default tidak bisa dihapus' : 'Hapus tier'}
                    aria-label={`Hapus tier ${t.name}`}
                    onclick={() => (tierDeleteTarget = t)}
                  >
                    <Icon name="delete_forever" size={14} />
                  </button>
                </div>
              </div>
            {:else}
              <p class="t-label-sm muted">Belum ada data tier kustom dari server.</p>
            {/each}
          </div>
        </section>
      {/if}

      {#if dirty}
        <div class="set-save-bar" role="status" aria-live="polite">
          <div class="set-save-bar__info">
            <span class="set-dirty-dot"></span>
            <span>Ada perubahan yang belum disimpan ({changedCount}).</span>
          </div>
          <div class="set-save-bar__actions">
            <button type="button" class="btn btn--secondary btn--sm" onclick={resetChanges} disabled={saving}>
              Batalkan
            </button>
            <button type="submit" class="btn btn--primary btn--sm" disabled={saving}>
              <Icon name="check" size={14} />
              <span>{saving ? 'Menyimpan...' : 'Simpan'}</span>
            </button>
          </div>
        </div>
      {/if}

      <button type="submit" class="btn btn--primary btn--block only-mobile cta-end" disabled={saving}>
        <Icon name="check" size={15} />
        <span>{saving ? 'Menyimpan...' : 'Simpan Perubahan'}</span>
      </button>
    </form>
    {/if}
  {/if}

  <ModalDialog
    open={tierModalOpen}
    title={tierEditingSlug ? `Edit Tier: ${tierDraft.name || tierEditingSlug}` : 'Tambah Tier Kustom'}
    subtitle="Atur izin, warna badge, dan opsi Unlimited per batas atau aktifkan semuanya sekaligus."
    icon="tune"
    size="md"
    lightDismiss={!tierModalBusy}
    onClose={() => {
      if (!tierModalBusy) tierModalOpen = false;
    }}
  >
    <form class="modal__body" onsubmit={handleTierSave} novalidate>
      {#if tierModalError}
        <Alert kind="error" text={tierModalError} />
      {/if}

      <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap;">
        <span class={`tier-chip tier-chip--${tierDraft.badge_color}`}>{tierDraft.name.trim() || tierDraft.slug || 'Preview'}</span>
        <button type="button" class="btn btn--secondary btn--sm" onclick={applyUnlimitedAll}>
          <Icon name="check_circle" size={14} />
          <span>Unlimited All</span>
        </button>
      </div>

      <div class="field__row">
        <div class="field">
          <label class="field__label field__label--sm" for="tier-slug">Slug</label>
          <input
            class="input"
            id="tier-slug"
            type="text"
            value={tierEditingSlug ?? tierDraft.slug}
            disabled={Boolean(tierEditingSlug)}
            oninput={(e) => (tierDraft.slug = (e.currentTarget as HTMLInputElement).value.toLowerCase())}
            placeholder="mis. family"
            maxlength={32}
            required
          />
        </div>
        <div class="field">
          <label class="field__label field__label--sm" for="tier-name">Nama Tampilan</label>
          <input class="input" id="tier-name" type="text" bind:value={tierDraft.name} placeholder="mis. Family VIP" maxlength={40} required />
        </div>
      </div>

      <div class="field">
        <span class="field__label field__label--sm">Warna Badge</span>
        <div class="tier-color-picker">
          {#each TIER_COLORS as col (col.id)}
            <button
              type="button"
              class={`tier-chip tier-chip--${col.id} tier-color-btn`}
              class:is-active={tierDraft.badge_color === col.id}
              onclick={() => (tierDraft.badge_color = col.id)}
            >
              {col.label}
            </button>
          {/each}
        </div>
      </div>

      <div class="field__row">
        <label class="field">
          <span class="field__label field__label--sm">Urutan</span>
          <input class="input" type="number" min={0} max={9999} bind:value={tierDraft.sort_order} />
        </label>
        <label class="field">
          <span class="field__label field__label--sm">Umur Key (hari, 1–30)</span>
          <input class="input" type="number" min={1} max={30} bind:value={tierDraft.key_days} />
        </label>
      </div>

      <div class="field">
        <span class="field__label field__label--sm">Kuota Vault (GB)</span>
        <div class="tier-limit-row">
          <input class="input" type="number" min={0} max={10000} disabled={tierDraft.vault_unlimited} bind:value={tierDraft.vault_quota_gb} />
          <button type="button" role="switch" aria-checked={tierDraft.vault_unlimited} class="set-switch" class:is-on={tierDraft.vault_unlimited} onclick={() => (tierDraft.vault_unlimited = !tierDraft.vault_unlimited)}>
            <span class="set-switch__thumb"></span>
            <span class="set-switch__txt">{tierDraft.vault_unlimited ? 'Unlimited' : 'Batas GB'}</span>
          </button>
        </div>
      </div>

      <div class="field">
        <span class="field__label field__label--sm">Track / hari (0 = global)</span>
        <div class="tier-limit-row">
          <input class="input" type="number" min={0} max={1000} disabled={tierDraft.daily_tracks_unlimited} bind:value={tierDraft.daily_tracks} />
          <button type="button" role="switch" aria-checked={tierDraft.daily_tracks_unlimited} class="set-switch" class:is-on={tierDraft.daily_tracks_unlimited} onclick={() => (tierDraft.daily_tracks_unlimited = !tierDraft.daily_tracks_unlimited)}>
            <span class="set-switch__thumb"></span>
            <span class="set-switch__txt">{tierDraft.daily_tracks_unlimited ? 'Unlimited' : 'Terbatas'}</span>
          </button>
        </div>
      </div>

      <div class="field">
        <span class="field__label field__label--sm">Data MB / hari (0 = global)</span>
        <div class="tier-limit-row">
          <input class="input" type="number" min={0} max={1024000} disabled={tierDraft.daily_mb_unlimited} bind:value={tierDraft.daily_mb} />
          <button type="button" role="switch" aria-checked={tierDraft.daily_mb_unlimited} class="set-switch" class:is-on={tierDraft.daily_mb_unlimited} onclick={() => (tierDraft.daily_mb_unlimited = !tierDraft.daily_mb_unlimited)}>
            <span class="set-switch__thumb"></span>
            <span class="set-switch__txt">{tierDraft.daily_mb_unlimited ? 'Unlimited' : 'Terbatas'}</span>
          </button>
        </div>
      </div>

      <div class="field">
        <span class="field__label field__label--sm">Stream bersamaan (0 = global)</span>
        <div class="tier-limit-row">
          <input class="input" type="number" min={0} max={64} disabled={tierDraft.slots_unlimited} bind:value={tierDraft.slots} />
          <button type="button" role="switch" aria-checked={tierDraft.slots_unlimited} class="set-switch" class:is-on={tierDraft.slots_unlimited} onclick={() => (tierDraft.slots_unlimited = !tierDraft.slots_unlimited)}>
            <span class="set-switch__thumb"></span>
            <span class="set-switch__txt">{tierDraft.slots_unlimited ? 'Unlimited' : 'Terbatas'}</span>
          </button>
        </div>
      </div>

      <div style="display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;">
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.can_stream} /><span class="t-body-md">Izinkan stream</span></label>
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.can_download} /><span class="t-body-md">Izinkan download</span></label>
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.exempt_stream_quota} /><span class="t-body-md">Bypass kuota stream</span></label>
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.byo_enabled} /><span class="t-body-md">Aktifkan BYO R2</span></label>
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.key_unlimited} /><span class="t-body-md">Key unlimited (owner)</span></label>
        <label class="check-row"><input type="checkbox" bind:checked={tierDraft.is_default} /><span class="t-body-md">Jadikan tier default</span></label>
      </div>

      <div class="field__row">
        <label class="field">
          <span class="field__label field__label--sm">Harga Bulanan (IDR)</span>
          <input class="input" type="number" min={0} max={100000000} bind:value={tierDraft.price_monthly_idr} />
        </label>
        <label class="field">
          <span class="field__label field__label--sm">Harga Tahunan (IDR)</span>
          <input class="input" type="number" min={0} max={1000000000} bind:value={tierDraft.price_yearly_idr} />
        </label>
      </div>
      <label class="field">
        <span class="field__label field__label--sm">Deskripsi Paket</span>
        <input class="input" type="text" maxlength={300} bind:value={tierDraft.description} placeholder="Ringkasan benefit untuk halaman Paket & Donasi" />
      </label>
      <label class="check-row">
        <input type="checkbox" bind:checked={tierDraft.is_purchasable} />
        <span class="t-body-md">Tampilkan &amp; jual di halaman Paket &amp; Donasi (QRIS Mandiri / Mayar V2)</span>
      </label>

      <div class="modal__footer">
        <button type="button" class="btn btn--secondary" disabled={tierModalBusy} onclick={() => (tierModalOpen = false)}>Batal</button>
        <button type="submit" class="btn btn--primary" disabled={tierModalBusy}>
          <Icon name="check" size={15} />
          <span>{tierModalBusy ? 'Menyimpan...' : 'Simpan Tier'}</span>
        </button>
      </div>
    </form>
  </ModalDialog>

  <ConfirmDialog
    open={Boolean(tierDeleteTarget)}
    title="Hapus tier kustom?"
    message="Tier hanya bisa dihapus jika bukan tier default dan tidak sedang dipakai akun mana pun."
    details={tierDeleteTarget ? [{ label: 'Slug', value: tierDeleteTarget.slug }, { label: 'Nama', value: tierDeleteTarget.name }] : []}
    confirmLabel="Ya, hapus"
    busy={tierDeleteBusy}
    onConfirm={confirmDeleteTier}
    onCancel={() => {
      if (!tierDeleteBusy) tierDeleteTarget = null;
    }}
  />
</AppShell>
