<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import KeyCredentialsModal from '../components/KeyCredentialsModal.svelte';
  import { api, ApiError, type ApiKey, type ApiLimits, type ApiUserUsage } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { gb, rp } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';

  type KeyFilter = 'all' | 'aktif' | 'dicabut';

  let loading = $state(true);
  let errorMsg = $state('');
  let keys = $state<ApiKey[]>([]);
  let usage = $state<ApiUserUsage>({
    tracks_today: 0,
    bytes_today: 0,
    key_count: 0,
    active_count: 0,
  });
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
  let expiryChoice = $state<string>('never');
  let nameError = $state('');
  let creating = $state(false);
  let filter = $state<KeyFilter>('all');

  let issued = $state<{ plain: string; name: string; days: number } | null>(null);
  let revokeTarget = $state<ApiKey | null>(null);
  let revoking = $state(false);

  let activeCount = $derived(keys.filter((k) => k.status === 'aktif').length);
  let filteredKeys = $derived.by(() => {
    if (filter === 'aktif') return keys.filter((k) => k.status === 'aktif');
    if (filter === 'dicabut') return keys.filter((k) => k.revoked);
    return keys;
  });

  let allowNeverExpire = $derived(limits.allow_never_expire !== false);
  let effectiveMaxDays = $derived(Math.max(1, limits.user_max_days ?? limits.days ?? 30));

  let expiryOptions = $derived.by(() => {
    const max = effectiveMaxDays;
    const opts: Array<{ value: string; label: string }> = [];
    if (allowNeverExpire) {
      opts.push({ value: 'never', label: tr('Never expire (recommended)', 'Tanpa kedaluwarsa (disarankan)') });
    }
    const daySet = new Set<number>();
    for (const d of [7, 30, 90, 365]) {
      if (d <= max) daySet.add(d);
    }
    daySet.add(max);
    for (const d of Array.from(daySet).sort((a, b) => a - b)) {
      const label = d === 365 ? tr('1 year', '1 tahun') : tr(`${d} days`, `${d} hari`);
      opts.push({ value: String(d), label });
    }
    return opts;
  });

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const data = await api.listKeys({ scope: 'mine' });
      keys = data.keys;
      limits = data.limits;
      if (data.usage) usage = data.usage;
      const allowNever = data.limits.allow_never_expire !== false;
      const maxDays = Math.max(1, data.limits.user_max_days ?? data.limits.days ?? 30);
      if (!allowNever && expiryChoice === 'never') {
        expiryChoice = String(maxDays);
      } else if (expiryChoice !== 'never' && Number(expiryChoice) > maxDays) {
        expiryChoice = String(maxDays);
      }
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : tr('Failed to load BitChord addon keys.', 'Gagal memuat daftar key addon BitChord.');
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
      nameError = tr('Addon label is required.', 'Label addon wajib diisi.');
      return;
    }
    if ([...trimmed].length > 40) {
      nameError = tr('Addon label must be 40 characters or fewer.', 'Label addon maksimal 40 karakter.');
      return;
    }

    nameError = '';
    creating = true;
    try {
      const payload =
        expiryChoice === 'never'
          ? { name: trimmed, never_expire: true }
          : { name: trimmed, never_expire: false, days: Number(expiryChoice) };
      const res = await api.createKey(payload);
      nameInput = '';
      keys = [res.key, ...keys];
      usage = {
        ...usage,
        key_count: keys.length,
        active_count: keys.filter((k) => k.status === 'aktif').length,
      };
      issued = { plain: res.plain, name: res.key.name, days: res.key.days_total || 0 };
    } catch (err) {
      if (err instanceof ApiError) {
        nameError = err.detail || err.message;
      } else {
        nameError = tr('Failed to issue BitChord addon key.', 'Gagal menerbitkan key addon BitChord.');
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
      usage = {
        ...usage,
        active_count: keys.filter((k) => k.status === 'aktif').length,
      };
      revokeTarget = null;
      showToast(tr('BitChord addon key revoked.', 'Key addon BitChord dicabut.'), 'success');
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : tr('Unable to revoke API key.', 'Key tidak bisa dicabut.'), 'error');
    } finally {
      revoking = false;
    }
  }

  async function copyKeyHint(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      showToast(tr('Key identifier copied.', 'Penanda key disalin.'), 'success');
    } catch {
      showToast(tr('Clipboard unavailable.', 'Clipboard tidak tersedia.'), 'error');
    }
  }
</script>

<AppShell nav="saya" active="saya_key">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('BitChord Addon Keys', 'API Key Addon BitChord')}</h1>
      <p class="t-body-lg muted">
        {tr(
          `Manage bks_live_* keys strictly for account @${session.user?.username}.`,
          `Kelola key bks_live_* khusus untuk akun @${session.user?.username}.`,
        )}
      </p>
    </div>
  </div>

  <Subnav kind="member" active="saya_key" />

  <div class="keys-notice" role="note">
    <Icon name="vpn_key" size={16} />
    <p class="t-body-sm muted">
      <strong>{tr('BitChord addon only:', 'Khusus addon BitChord:')}</strong>
      {tr(
        'bks_live_* keys are only for the BitChord manifest URL. banksal-player signs in automatically, and OpenSubsonic clients use the App Password in Vault.',
        'key bks_live_* hanya untuk URL manifest BitChord. banksal-player login otomatis, sedangkan klien OpenSubsonic memakai App Password di Vault.',
      )}
    </p>
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  <div class="portal-split" style="margin-bottom:20px;">
    <section class="card card--roomy" id="buat-key" aria-labelledby="buat-key-title">
      <div class="card__head">
        <div class="card__title-group">
          <span class="icon-tile"><Icon name="add" size={18} /></span>
          <div class="card__text">
            <h2 class="t-title-lg" id="buat-key-title">{tr('Issue Addon Key', 'Terbitkan Key Addon')}</h2>
            <p class="t-body-md muted">
              {tr('Shown once on creation. Quotas automatically follow your account tier.', 'Ditampilkan sekali saat terbit. Kuota otomatis mengikuti tier akun Anda.')}
            </p>
          </div>
        </div>
      </div>

      <form class="stack gap-16" onsubmit={handleCreate} novalidate>
        <div class="field">
          <label class="field__label" for="key-nama">{tr('Addon Label', 'Label Addon')}</label>
          <input
            class="input"
            id="key-nama"
            name="nama"
            type="text"
            bind:value={nameInput}
            placeholder={tr('e.g. BitChord Living Room', 'Contoh: BitChord Ruang Tamu')}
            autocomplete="off"
            autocorrect="off"
            spellcheck="false"
            maxlength={40}
            required
            aria-invalid={nameError ? 'true' : undefined}
            aria-describedby={nameError ? 'key-nama-err' : 'key-nama-hint'}
          />
          {#if nameError}
            <span class="field__error" id="key-nama-err" role="alert">{nameError}</span>
          {/if}
          <span class="field__hint" id="key-nama-hint">
            {tr('Use a recognizable device or client label so you can revoke it easily if needed.', 'Gunakan label perangkat yang mudah dikenali agar mudah dicabut bila diperlukan.')}
          </span>
        </div>

        <div class="field">
          <label class="field__label" for="key-expiry">{tr('Key Expiration', 'Masa Aktif Key')}</label>
          <select class="select" id="key-expiry" bind:value={expiryChoice}>
            {#each expiryOptions as opt (opt.value)}
              <option value={opt.value}>{opt.label}</option>
            {/each}
          </select>
          <span class="field__hint">
            {tr(
              'When your tier changes or expires, key limits adjust automatically without replacing the addon URL.',
              'Saat tier berubah atau habis, batas key otomatis ikut berubah tanpa perlu mengganti URL addon.',
            )}
          </span>
        </div>

        <div class="form-actions">
          <button type="submit" class="btn btn--primary" disabled={creating}>
            <Icon name="check" size={15} />
            <span>{creating ? tr('Issuing...', 'Menerbitkan...') : tr('Issue BitChord Key', 'Terbitkan Key BitChord')}</span>
          </button>
        </div>
      </form>
    </section>

    <section class="card" aria-labelledby="policy-summary-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="policy-summary-title">{tr('Usage & Policy', 'Pemakaian & Kebijakan')}</h2>
          <p class="t-body-md muted">{tr('Daily counters reset at 00:00 WIB.', 'Hitungan harian direset pukul 00.00 WIB.')}</p>
        </div>
      </div>

      <div class="keys-stat-grid">
        <div class="keys-stat">
          <span class="t-label-sm muted">{tr('Active Keys', 'Key Aktif')}</span>
          <strong class="keys-stat__val">{rp(activeCount)}</strong>
        </div>
        <div class="keys-stat">
          <span class="t-label-sm muted">{tr('Total Issued', 'Total Terbit')}</span>
          <strong class="keys-stat__val">{rp(keys.length)}</strong>
        </div>
        <div class="keys-stat">
          <span class="t-label-sm muted">{tr('Tracks Today', 'Track Hari Ini')}</span>
          <strong class="keys-stat__val">{rp(usage.tracks_today)}</strong>
        </div>
        <div class="keys-stat">
          <span class="t-label-sm muted">{tr('Data Today', 'Data Hari Ini')}</span>
          <strong class="keys-stat__val">{gb(usage.bytes_today)} GB</strong>
        </div>
      </div>

      <ul class="keys-policy-list t-body-md muted">
        <li><Icon name="check" size={14} /> {tr(`Rate limit: ${rp(limits.keys_per_hour)} new keys per hour.`, `Batas pembuatan: ${rp(limits.keys_per_hour)} key baru per jam.`)}</li>
        <li><Icon name="check" size={14} /> {tr('Never-expiring keys stay active until revoked manually.', 'Key tanpa kedaluwarsa aktif sampai Anda cabut manual.')}</li>
        <li><Icon name="check" size={14} /> {tr('Personal Vault tracks are never exposed through BitChord addon keys.', 'Lagu Vault pribadi tidak pernah bisa diakses melalui addon BitChord.')}</li>
      </ul>
    </section>
  </div>

  <section class="card" aria-labelledby="daftar-key-title">
    <div class="card__head">
      <div class="card__text">
        <h2 class="t-title-lg" id="daftar-key-title">{tr('Issued Keys', 'Daftar Key')}</h2>
        <p class="t-body-md muted">
          {tr(
            `${rp(activeCount)} active of ${rp(keys.length)} total. Only the hash and 6-character hint are stored.`,
            `${rp(activeCount)} aktif dari ${rp(keys.length)} key. Hanya hash dan 6 karakter hint yang disimpan.`,
          )}
        </p>
      </div>

      <div class="keys-filter" role="group" aria-label={tr('Filter keys by status', 'Filter key berdasarkan status')}>
        <button type="button" class="keys-filter__btn" class:is-active={filter === 'all'} onclick={() => (filter = 'all')}>
          {tr('All', 'Semua')} ({keys.length})
        </button>
        <button type="button" class="keys-filter__btn" class:is-active={filter === 'aktif'} onclick={() => (filter = 'aktif')}>
          {tr('Active', 'Aktif')} ({activeCount})
        </button>
        <button type="button" class="keys-filter__btn" class:is-active={filter === 'dicabut'} onclick={() => (filter = 'dicabut')}>
          {tr('Revoked', 'Dicabut')} ({keys.filter((k) => k.revoked).length})
        </button>
      </div>
    </div>

    {#if loading}
      <div class="loading-shell">{tr('Loading BitChord addon keys...', 'Memuat key addon BitChord...')}</div>
    {:else if filteredKeys.length > 0}
      <div class="keys-redesign-grid">
        {#each filteredKeys as k (k.id)}
          <article class="kcard" class:is-revoked={k.revoked}>
            <div class="kcard__head">
              <div style="min-width:0;">
                <h3 class="kcard__name">{k.name}</h3>
                <div class="kcard__key-row">
                  <code class="cell-key">{k.masked}</code>
                  <button
                    type="button"
                    class="icon-btn icon-btn--ghost"
                    title={tr('Copy identifier', 'Salin penanda')}
                    aria-label={tr(`Copy key identifier for ${k.name}`, `Salin penanda key ${k.name}`)}
                    onclick={() => void copyKeyHint(k.copy_value)}
                  >
                    <Icon name="content_copy" size={14} />
                  </button>
                </div>
              </div>
              <Badge label={k.status_label} tone={k.tone} small />
            </div>

            <dl class="kcard__meta">
              <div>
                <dt>{tr('Expires', 'Kedaluwarsa')}</dt>
                <dd>
                  {#if k.never_expire || k.expires_at === 0}
                    {tr('Never', 'Selamanya')}
                  {:else}
                    {k.expires_label}
                    {#if !k.revoked && k.days_left > 0}
                      <span class="muted">({k.days_left}d)</span>
                    {/if}
                  {/if}
                </dd>
              </div>
              <div>
                <dt>{tr('Quota', 'Kuota')}</dt>
                <dd>{k.quota_text}</dd>
              </div>
              <div>
                <dt>{tr('Created', 'Dibuat')}</dt>
                <dd>{k.created}</dd>
              </div>
            </dl>

            <footer class="kcard__foot">
              {#if k.revoked}
                <span class="t-label-sm muted">{tr('No longer usable', 'Tidak dapat digunakan')}</span>
              {:else}
                <button type="button" class="btn btn--secondary btn--sm" onclick={() => (revokeTarget = k)}>
                  <Icon name="key_off" size={14} />
                  <span>{tr('Revoke Key', 'Cabut Key')}</span>
                </button>
              {/if}
            </footer>
          </article>
        {/each}
      </div>
    {:else}
      <EmptyState
        icon="inbox"
        title={filter === 'all' ? tr('No BitChord addon keys yet', 'Belum ada key addon BitChord') : tr('No matching keys', 'Tidak ada key yang cocok')}
        text={filter === 'all'
          ? tr('Issue a key above when you want to add BANKSAL to BitChord.', 'Terbitkan key di atas saat Anda ingin memasang BANKSAL di BitChord.')
          : tr('Switch the filter above to view all issued keys.', 'Ganti filter di atas untuk melihat seluruh key yang pernah dibuat.')}
      />
    {/if}
  </section>

  <KeyCredentialsModal
    open={Boolean(issued)}
    plain={issued?.plain ?? ''}
    name={issued?.name ?? ''}
    days={issued?.days ?? 0}
    onClose={() => (issued = null)}
  />

  <ConfirmDialog
    open={Boolean(revokeTarget)}
    title={tr('Revoke BitChord addon key?', 'Cabut key addon BitChord?')}
    message={tr(
      `The addon key "${revokeTarget?.name ?? ''}" will stop working immediately in BitChord. This action cannot be undone by members.`,
      `Key addon "${revokeTarget?.name ?? ''}" akan langsung berhenti bekerja di BitChord. Tindakan ini tidak dapat dibatalkan oleh member.`,
    )}
    confirmLabel={tr('Revoke Key', 'Cabut Key')}
    destructive
    busy={revoking}
    onConfirm={confirmRevoke}
    onCancel={() => {
      if (!revoking) revokeTarget = null;
    }}
  />
</AppShell>

<style>
  .keys-notice {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    border-radius: 10px;
    border: 1px solid var(--border);
    border-left: 3px solid var(--accent);
    background: var(--inset-90);
    color: var(--accent);
    margin-bottom: 18px;
  }
  .keys-notice p {
    margin: 0;
    line-height: 1.45;
  }
  .keys-notice strong {
    color: var(--ink);
  }
  .keys-stat-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
    margin-bottom: 16px;
  }
  .keys-stat {
    padding: 12px 14px;
    border-radius: 12px;
    border: 1px solid var(--border);
    background: var(--inset-90);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .keys-stat__val {
    font-size: 1.35rem;
    font-weight: 700;
    color: var(--ink);
  }
  .keys-policy-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .keys-policy-list li {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .keys-filter {
    display: inline-flex;
    gap: 4px;
    padding: 4px;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: var(--inset-90);
    flex-wrap: wrap;
  }
  .keys-filter__btn {
    padding: 6px 12px;
    border: 0;
    border-radius: 7px;
    background: transparent;
    color: var(--soft);
    font-size: 12px;
    font-weight: 600;
    cursor: pointer;
  }
  .keys-filter__btn.is-active {
    background: var(--accent);
    color: var(--on-primary, #16130d);
  }
  .keys-redesign-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 270px), 1fr));
    gap: 14px;
  }
  .kcard {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 16px;
    border-radius: 16px;
    border: 1px solid var(--border);
    background: var(--inset-90);
  }
  .kcard.is-revoked {
    opacity: 0.72;
  }
  .kcard__head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
  }
  .kcard__name {
    margin: 0 0 4px;
    font-size: 1rem;
    font-weight: 700;
    color: var(--ink);
    word-break: break-word;
  }
  .kcard__key-row {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .kcard__meta {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 8px;
    margin: 0;
  }
  .kcard__meta dt {
    font-size: 11px;
    color: var(--soft);
    margin-bottom: 2px;
  }
  .kcard__meta dd {
    margin: 0;
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink);
  }
  .kcard__foot {
    margin-top: auto;
    padding-top: 10px;
    border-top: 1px solid var(--border);
    display: flex;
    justify-content: flex-end;
  }
  @media (max-width: 520px) {
    .keys-stat-grid {
      grid-template-columns: 1fr;
    }
    .keys-notice {
      align-items: flex-start;
    }
    .kcard__meta {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
