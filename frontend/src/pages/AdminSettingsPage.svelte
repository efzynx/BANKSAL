<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Alert from '../components/Alert.svelte';
  import { api, ApiError, type ApiSettingsValues } from '../lib/api';
  import { setRegistrationOpen } from '../lib/session.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { gb, pct } from '../lib/format';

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

  let loading = $state(true);
  let saving = $state(false);
  let errorMsg = $state('');
  let invalidField = $state<string | null>(null);
  let savedFeedback = $state('');

  let initial = $state<ApiSettingsValues | null>(null);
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

  let dirty = $derived.by(() => {
    if (!initial) return false;
    return (
      form.durasi_maksimal_key !== initial.durasi_maksimal_key ||
      form.kuota_per_ip !== initial.kuota_per_ip ||
      form.kuota_maks_per_key !== initial.kuota_maks_per_key ||
      form.budget_harian !== initial.budget_harian ||
      form.stream_bersamaan !== initial.stream_bersamaan ||
      form.buat_key_per_jam !== initial.buat_key_per_jam ||
      form.stream_free !== initial.stream_free ||
      form.stream_pro !== initial.stream_pro ||
      form.stream_premium !== initial.stream_premium ||
      form.download_free !== initial.download_free ||
      form.download_pro !== initial.download_pro ||
      form.download_premium !== initial.download_premium ||
      form.allow_registration !== initial.allow_registration
    );
  });

  let budgetPct = $derived(pct(budgetUsed, budgetTotal));

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const res = await api.getSettings();
      initial = { ...res.settings, stream_free: res.settings.stream_free ?? 1, stream_pro: res.settings.stream_pro ?? 1, stream_premium: res.settings.stream_premium ?? 1, download_free: res.settings.download_free ?? 0, download_pro: res.settings.download_pro ?? 1, download_premium: res.settings.download_premium ?? 1, allow_registration: res.settings.allow_registration ?? 1 };
      form = { ...initial };
      setRegistrationOpen(Number(initial.allow_registration) === 1);
      budgetUsed = res.budget_used;
      budgetTotal = res.budget_total;
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : 'Gagal memuat pengaturan.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });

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
      const res = await api.putSettings({
        durasi_maksimal_key: Number(form.durasi_maksimal_key),
        kuota_per_ip: Number(form.kuota_per_ip),
        kuota_maks_per_key: Number(form.kuota_maks_per_key),
        budget_harian: Number(form.budget_harian),
        stream_bersamaan: Number(form.stream_bersamaan),
        buat_key_per_jam: Number(form.buat_key_per_jam),
        stream_free: Number(form.stream_free),
        stream_pro: Number(form.stream_pro),
        stream_premium: Number(form.stream_premium),
        download_free: Number(form.download_free),
        download_pro: Number(form.download_pro),
        download_premium: Number(form.download_premium),
        allow_registration: Number(form.allow_registration),
      });
      initial = { ...res.settings, stream_free: res.settings.stream_free ?? 1, stream_pro: res.settings.stream_pro ?? 1, stream_premium: res.settings.stream_premium ?? 1, download_free: res.settings.download_free ?? 0, download_pro: res.settings.download_pro ?? 1, download_premium: res.settings.download_premium ?? 1, allow_registration: res.settings.allow_registration ?? 1 };
      form = { ...initial };
      setRegistrationOpen(Number(initial.allow_registration) === 1);
      budgetUsed = res.budget_used;
      budgetTotal = res.budget_total;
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
</script>

<AppShell nav="admin" active="pengaturan">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Pengaturan</h1>
    </div>
    <button
      type="submit"
      class="btn btn--primary only-desktop"
      form="form-pengaturan"
      disabled={saving || loading}
    >
      <Icon name="check" size={15} />
      <span>{saving ? 'Menyimpan...' : 'Simpan Perubahan'}</span>
    </button>
  </div>

  <Subnav kind="admin" active="pengaturan" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {:else if savedFeedback}
    <Alert kind="success" text={savedFeedback} />
  {/if}

  {#if dirty}
    <Alert kind="info" text="Ada perubahan yang belum disimpan." />
  {/if}

  {#if loading}
    <div class="loading-shell">Memuat pengaturan...</div>
  {:else}
    <form id="form-pengaturan" onsubmit={handleSubmit} novalidate>
      <div class="settings-grid">
        <div class="stack-24 col-7">
          <section class="setting-card" aria-labelledby="set-durasi">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-durasi">Masa Berlaku Key</h2>
                <p class="t-label-sm muted">Batas atas umur key baru</p>
              </div>
              <span class="icon-tile icon-tile--sm"><Icon name="key" size={18} /></span>
            </div>
            <div class="setting-card__rows">
              <div class="setting">
                <label class="setting__label" for="set-durasi-input">Durasi maksimal</label>
                <div class="number-box">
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
                <p class="setting__hint">
                  Key baru kedaluwarsa otomatis setelah {form.durasi_maksimal_key} hari.
                </p>
              </div>
            </div>
          </section>

          <section class="setting-card" aria-labelledby="set-kuota">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-kuota">Kuota Harian</h2>
                <p class="t-label-sm muted">Track per alamat IP dan batas atas per key</p>
              </div>
              <span class="icon-tile icon-tile--sm icon-tile--info"><Icon name="monitoring" size={18} /></span>
            </div>
            <div class="setting-card__rows">
              <div class="setting">
                <label class="setting__label" for="set-kuota-ip">Kuota per IP</label>
                <div class="number-box">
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
                  <span class="number-box__unit">track / hari</span>
                </div>
                <p class="setting__hint">Fairness: satu alamat tidak bisa menghabiskan katalog.</p>
              </div>

              <div class="setting">
                <label class="setting__label" for="set-kuota-key">Kuota maksimal per key</label>
                <div class="number-box">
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
                  <span class="number-box__unit">track / hari</span>
                </div>
                <p class="setting__hint">Batas atas kalau admin memberi kuota khusus ke satu key.</p>
              </div>
            </div>
          </section>
        </div>

        <div class="stack-24 col-5">
          <section class="setting-card" aria-labelledby="set-budget">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-budget">Budget Server</h2>
                <p class="t-label-sm muted">Batas total byte yang boleh dikirim per hari</p>
              </div>
              <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="speed" size={18} /></span>
            </div>
            <div class="setting-card__rows">
              <div class="setting">
                <label class="setting__label" for="set-budget-input">Budget harian</label>
                <div class="number-box">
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
                <p class="setting__hint">Kalau habis, request baru ditolak 403 sampai 00:00 WIB.</p>
              </div>

              <div class="setting-meter">
                <div class="meter__head">
                  <span class="meter__label">Terpakai hari ini</span>
                  <span class="meter__value">{gb(budgetUsed)} / {gb(budgetTotal)} GB</span>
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
            </div>
          </section>

          <section class="setting-card" aria-labelledby="set-teknis">
            <div class="setting-card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="set-teknis">Batasan Teknis</h2>
                <p class="t-label-sm muted">Perlindungan dasar di lapisan HTTP</p>
              </div>
              <span class="icon-tile icon-tile--sm"><Icon name="shield_lock" size={18} /></span>
            </div>
            <div class="setting-card__rows">
              <div class="setting">
                <label class="setting__label" for="set-slots">Stream bersamaan</label>
                <div class="number-box">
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
                  <span class="number-box__unit">stream</span>
                </div>
                <p class="setting__hint">Per alamat IP, dihitung per track.</p>
              </div>

              <div class="setting">
                <label class="setting__label" for="set-buat">Pembuatan key</label>
                <div class="number-box">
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
                  <span class="number-box__unit">per jam</span>
                </div>
                <p class="setting__hint">Per akun per jam, mencegah spam key.</p>
              </div>
            </div>
          </section>
        </div>
      </div>

      <section class="setting-card" aria-labelledby="set-akses" style="margin-top:20px">
        <div class="setting-card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="set-akses">Izin Akses per Tier</h2>
            <p class="t-label-sm muted">Stream & unduhan katalog Global. Vault pribadi milik sendiri selalu boleh.</p>
          </div>
          <span class="icon-tile icon-tile--sm"><Icon name="shield_lock" size={18} /></span>
        </div>
        <div class="setting-card__rows">
          {#each [['stream_free','Stream — Free'],['stream_pro','Stream — Pro'],['stream_premium','Stream — Premium'],['download_free','Download — Free'],['download_pro','Download — Pro'],['download_premium','Download — Premium'],['allow_registration','Pendaftaran akun publik dibuka']] as [key, label]}
            <label class="setting__label" style="display:flex;align-items:center;gap:10px">
              <input
                type="checkbox"
                checked={Number(form[key as keyof ApiSettingsValues]) === 1}
                onchange={(e) => { form[key as keyof ApiSettingsValues] = e.currentTarget.checked ? 1 : 0; }}
              />
              <span>{label}</span>
            </label>
          {/each}
        </div>
      </section>

      <button type="submit" class="btn btn--primary btn--block only-mobile cta-end" disabled={saving}>
        <Icon name="check" size={15} />
        <span>{saving ? 'Menyimpan...' : 'Simpan Perubahan'}</span>
      </button>
    </form>
  {/if}
</AppShell>
