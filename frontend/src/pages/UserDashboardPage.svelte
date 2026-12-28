<script lang="ts">
  import { onMount } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import TierBadge from '../components/TierBadge.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import { api, ApiError, type ApiMeOverview, type ApiActiveTokenSummary } from '../lib/api';
  import { session, signOut } from '../lib/session.svelte';
  import { linkClick, navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { formatBytes, gb, pct, rp } from '../lib/format';
  import { dateLocale, tr } from '../lib/i18n.svelte';

  type Period = 'day' | 'week' | 'month' | 'year';

  let period = $state<Period>('week');
  let loading = $state(true);
  let errorMsg = $state('');
  let overview = $state<ApiMeOverview | null>(null);
  let revokeTokTarget = $state<ApiActiveTokenSummary | null>(null);
  let revokingTok = $state(false);
  let reqSeq = 0;

  function browserTz(): { tz?: string; tz_offset: number } {
    let tz: string | undefined;
    try {
      tz = Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
    } catch {
      tz = undefined;
    }
    return { tz, tz_offset: -new Date().getTimezoneOffset() };
  }

  function formatListenTime(ms: number): string {
    const mins = Math.round(Math.max(0, ms) / 60_000);
    if (mins < 60) return `${rp(mins)} ${tr('min', 'mnt')}`;
    const hrs = Math.floor(mins / 60);
    const rem = mins % 60;
    return rem > 0 ? `${rp(hrs)}h ${rem}m` : `${rp(hrs)}h`;
  }

  function formatDate(unix?: number): string {
    if (!unix || unix <= 0) return tr('Never', 'Selamanya');
    return new Date(unix * 1000).toLocaleDateString(dateLocale(), {
      day: 'numeric',
      month: 'short',
      year: 'numeric',
    });
  }

  function formatRelative(unix?: number): string {
    if (!unix || unix <= 0) return tr('Never used', 'Belum dipakai');
    const diff = Math.max(0, Math.floor(Date.now() / 1000) - unix);
    if (diff < 60) return tr('Just now', 'Baru saja');
    if (diff < 3600) return tr(`${Math.floor(diff / 60)}m ago`, `${Math.floor(diff / 60)} mnt lalu`);
    if (diff < 86400) return tr(`${Math.floor(diff / 3600)}h ago`, `${Math.floor(diff / 3600)} jam lalu`);
    return formatDate(unix);
  }

  function formatSourceLabel(src: string): string {
    switch (src) {
      case 'desktop':
        return 'Desktop Player';
      case 'android':
        return 'Android Player';
      case 'pwa':
        return 'Web / PWA';
      case 'web':
        return 'Web Console';
      case 'opensubsonic':
        return 'OpenSubsonic';
      case 'addon':
        return 'BitChord Addon';
      case 'native':
        return 'Legacy Player';
      default:
        return src || tr('Unknown', 'Tidak diketahui');
    }
  }

  function subStatusTone(status: string): 'success' | 'warning' | 'error' | 'neutral' {
    switch (status) {
      case 'active':
        return 'success';
      case 'grace':
        return 'warning';
      case 'expired':
        return 'error';
      default:
        return 'neutral';
    }
  }

  function subStatusLabel(status: string): string {
    switch (status) {
      case 'active':
        return tr('Active', 'Aktif');
      case 'grace':
        return tr('Grace Period', 'Masa Tenggang');
      case 'expired':
        return tr('Expired', 'Kedaluwarsa');
      default:
        return status;
    }
  }

  async function load(nextPeriod: Period = period) {
    const mySeq = ++reqSeq;
    loading = true;
    errorMsg = '';
    try {
      const tzInfo = browserTz();
      const res = await api.getMeOverview({ period: nextPeriod, ...tzInfo });
      if (mySeq !== reqSeq) return;
      overview = res;
    } catch (err) {
      if (mySeq !== reqSeq) return;
      errorMsg =
        err instanceof ApiError
          ? err.detail || err.message
          : tr('Failed to load account dashboard.', 'Gagal memuat dashboard akun.');
    } finally {
      if (mySeq === reqSeq) loading = false;
    }
  }

  function pickPeriod(p: Period) {
    period = p;
    void load(p);
  }

  onMount(() => {
    void load(period);
    const id = window.setInterval(() => void load(period), 60_000);
    return () => window.clearInterval(id);
  });

  async function confirmRevokeToken() {
    if (!revokeTokTarget || revokingTok) return;
    revokingTok = true;
    try {
      await api.revokeApiToken(revokeTokTarget.id);
      revokeTokTarget = null;
      showToast(tr('Device session token revoked.', 'Token sesi perangkat dicabut.'), 'success');
      void load(period);
    } catch (err) {
      showToast(
        err instanceof ApiError ? err.detail || err.message : tr('Failed to revoke token.', 'Gagal mencabut token.'),
        'error',
      );
    } finally {
      revokingTok = false;
    }
  }

  async function handleLogout() {
    await signOut();
    navigate('/masuk', { replace: true });
  }

  let vaultPct = $derived(
    overview && !overview.vault.unlimited
      ? pct(overview.vault.used_bytes, overview.vault.quota_bytes || 1)
      : 0,
  );
  let periodLabels = $derived([
    { id: 'day' as const, label: tr('Today', 'Hari ini') },
    { id: 'week' as const, label: tr('7 days', '7 hari') },
    { id: 'month' as const, label: tr('30 days', '30 hari') },
    { id: 'year' as const, label: tr('1 year', '1 tahun') },
  ]);
</script>

<AppShell nav="saya" active="saya">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">
        {tr('Hello,', 'Halo,')} {session.user?.display || session.user?.username}
        <TierBadge tier={session.user?.tier} />
      </h1>
      <p class="t-body-lg muted">
        {tr('Listening activity, tier validity, active devices, and BitChord addon keys for', 'Aktivitas dengar, masa berlaku tier, perangkat aktif, dan key addon BitChord untuk')}
        <span class="cell-key">@{session.user?.username}</span>
        {#if session.user?.id}
          · <span class="cell-key" title={tr('Permanent User ID', 'User ID permanen')}>ID {session.user.id}</span>
        {/if}.
      </p>
    </div>
    <div style="display:flex;gap:8px;flex-wrap:wrap;">
      <a class="btn btn--primary" href="/app/paket" onclick={(e) => linkClick(e, '/app/paket')}>
        <Icon name="verified_user" size={15} />
        <span>{tr('Plans & Support', 'Paket & Donasi')}</span>
      </a>
      <a class="btn btn--secondary" href="/app/saya/pengaturan" onclick={(e) => linkClick(e, '/app/saya/pengaturan')}>
        <Icon name="tune" size={15} />
        <span>{tr('Settings', 'Pengaturan')}</span>
      </a>
      <button type="button" class="btn btn--ghost" onclick={handleLogout}>
        <Icon name="logout" size={15} />
        <span>{tr('Sign Out', 'Keluar')}</span>
      </button>
    </div>
  </div>

  <Subnav kind="member" active="saya" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading && !overview}
    <div class="loading-shell">{tr('Loading dashboard...', 'Memuat dashboard...')}</div>
  {:else if overview}
    <div class="udash-toolbar">
      <div class="udash-period" role="group" aria-label={tr('Listening stats period', 'Periode statistik dengar')}>
        {#each periodLabels as p (p.id)}
          <button
            type="button"
            class="udash-period__btn"
            class:is-active={period === p.id}
            onclick={() => pickPeriod(p.id)}
          >
            {p.label}
          </button>
        {/each}
      </div>
      <span class="t-label-sm muted">
        {tr('Auto-refreshes every 60s · Only your account data is visible here.', 'Refresh otomatis tiap 60 detik · Hanya menampilkan data akun Anda.')}
      </span>
    </div>

    <div class="kpi-row kpi-row--4" style="margin-bottom:20px;">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Playtime', 'Durasi Putar')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="graphic_eq" size={16} /></span>
        </div>
        <span class="kpi__value">{formatListenTime(overview.stats.total_listen_ms)}</span>
        <span class="t-label-sm muted">{rp(overview.stats.total_plays)} {tr('plays', 'putar')} · {overview.stats.hires_pct}% Hi-Res</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Active Devices', 'Perangkat Aktif')}</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="monitoring" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(overview.active_devices.length)}</span>
        <span class="t-label-sm muted">{tr('Active in the last 5 minutes', 'Aktif dalam 5 menit terakhir')}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Active Credentials', 'Kredensial Aktif')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(overview.active_tokens_count + overview.usage.active_keys)}</span>
        <span class="t-label-sm muted">
          {rp(overview.active_tokens_count)} {tr('player tokens', 'token player')} · {rp(overview.usage.active_keys)} {tr('addon keys', 'key addon')}
        </span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Vault Storage', 'Penyimpanan Vault')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="cloud" size={16} /></span>
        </div>
        <span class="kpi__value">{formatBytes(overview.vault.used_bytes)}</span>
        <span class="t-label-sm muted">
          {#if overview.vault.unlimited}
            {tr('Unlimited', 'Tanpa batas')}
          {:else}
            {tr(`of ${formatBytes(overview.vault.quota_bytes)}`, `dari ${formatBytes(overview.vault.quota_bytes)}`)} ({vaultPct}%)
          {/if}
        </span>
      </div>
    </div>

    <div class="portal-split" style="margin-bottom:20px;">
      <section class="card" aria-labelledby="tier-status-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="tier-status-title">{tr('Tier & Quota Status', 'Status Tier & Kuota')}</h2>
            <p class="t-body-md muted">{tr('Addon key limits follow your tier automatically on upgrade or downgrade.', 'Batas key addon otomatis mengikuti tier saat naik atau turun.')}</p>
          </div>
          <a class="btn btn--secondary btn--sm" href="/app/paket" onclick={(e) => linkClick(e, '/app/paket')}>
            {tr('Manage Plan', 'Kelola Paket')}
          </a>
        </div>
        <div class="udash-meta-grid">
          <div class="udash-meta-item">
            <span class="t-label-sm muted">{tr('Current Tier', 'Tier Saat Ini')}</span>
            <div style="margin-top:4px;"><span class={`tier-chip tier-chip--${overview.tier.badge_color || 'neutral'}`}>{overview.tier.name}</span></div>
          </div>
          <div class="udash-meta-item">
            <span class="t-label-sm muted">{tr('Validity', 'Masa Berlaku')}</span>
            <div class="t-title-md" style="margin-top:4px;">
              {#if overview.subscription?.is_current_tier}
                {formatDate(overview.subscription.current_period_end)}
                <span class="t-label-sm muted">({Math.max(0, overview.subscription.days_left)} {tr('days left', 'hari lagi')})</span>
              {:else if overview.tier.source === 'manual'}
                {tr('Managed by admin', 'Diatur admin')}
              {:else}
                {tr('No expiry (Free)', 'Tanpa batas (Gratis)')}
              {/if}
            </div>
            {#if overview.subscription && !overview.subscription.is_current_tier}
              <div class="t-label-sm muted" style="margin-top:2px;">
                {tr(`Previous plan ended ${formatDate(overview.subscription.current_period_end)}`, `Paket sebelumnya berakhir ${formatDate(overview.subscription.current_period_end)}`)}
              </div>
            {/if}
          </div>
          <div class="udash-meta-item">
            <span class="t-label-sm muted">{tr('Subscription Status', 'Status Langganan')}</span>
            <div style="margin-top:4px;">
              {#if overview.subscription?.is_current_tier}
                <Badge label={subStatusLabel(overview.subscription.status)} tone={subStatusTone(overview.subscription.status)} small />
              {:else}
                <Badge label={overview.tier.source === 'manual' ? tr('Manual', 'Manual') : tr('Active', 'Aktif')} tone="neutral" small />
              {/if}
            </div>
          </div>
          <div class="udash-meta-item">
            <span class="t-label-sm muted">BYO R2</span>
            <div style="margin-top:4px;">
              <Badge label={overview.tier.byo_active ? tr('Enabled', 'Aktif') : tr('Locked', 'Terkunci')} tone={overview.tier.byo_active ? 'success' : 'neutral'} small />
            </div>
          </div>
        </div>
        {#if !overview.vault.unlimited}
          <div style="margin-top:16px;">
            <div class="ip-row__head" style="margin-bottom:6px;">
              <span class="t-label-sm muted">{tr('Personal Vault Usage', 'Pemakaian Vault Pribadi')}</span>
              <span class="t-label-sm">{formatBytes(overview.vault.used_bytes)} / {formatBytes(overview.vault.quota_bytes)}</span>
            </div>
            <div class="track track--thick">
              <span class="track__fill track__fill--primary" style={`width:${Math.min(100, Math.max(0, vaultPct))}%`}></span>
            </div>
          </div>
        {/if}
      </section>

      <section class="card" aria-labelledby="active-devices-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="active-devices-title">{tr('Active Devices & Live Activity', 'Perangkat Aktif & Pemutaran Live')}</h2>
            <p class="t-body-md muted">{tr('Concurrent players and BitChord addon keys used by your account appear side by side.', 'Player dan key addon BitChord yang aktif bersamaan pada akun Anda tampil berdampingan.')}</p>
          </div>
          <span class="pill">{rp(overview.active_devices.length)} {tr('active', 'aktif')}</span>
        </div>

        {#if overview.active_devices.length > 0}
          <ul class="udash-list">
            {#each overview.active_devices as dev (`${dev.source_client}:${dev.credential_kind}:${dev.credential_id || dev.device_label}`)}
              <li class="udash-row">
                <div class="udash-row__main">
                  <div class="udash-row__title">
                    <span class="udash-dot" class:is-live={dev.active_stream} aria-hidden="true"></span>
                    <span>{formatSourceLabel(dev.source_client)}</span>
                    {#if dev.credential_kind === 'addon_key'}
                      <span class="cell-key">{dev.credential_hint ? `bks_live_${dev.credential_hint}…` : dev.device_label}</span>
                    {:else if dev.credential_kind === 'token' && dev.device_label && dev.device_label !== dev.source_client}
                      <span class="t-label-sm muted">· {dev.device_label}</span>
                    {/if}
                  </div>
                  <div class="t-label-sm muted">
                    {#if dev.track_title}
                      {dev.track_title}{dev.track_artist ? ` · ${dev.track_artist}` : ''}
                    {:else}
                      {tr('Connected', 'Terhubung')}
                    {/if}
                  </div>
                </div>
                <span class="t-label-sm muted nowrap">
                  {dev.active_stream ? tr('Playing now', 'Sedang memutar') : formatRelative(dev.last_active_at)}
                </span>
              </li>
            {/each}
          </ul>
        {:else}
          <EmptyState
            icon="graphic_eq"
            title={tr('No active playback right now', 'Tidak ada pemutaran aktif')}
            text={tr('Devices playing via Desktop, Android, Web, OpenSubsonic, or BitChord addon will appear here in real time.', 'Perangkat yang memutar lewat Desktop, Android, Web, OpenSubsonic, atau addon BitChord akan muncul di sini.')}
          />
        {/if}
      </section>
    </div>

    <div class="portal-split" style="margin-bottom:20px;">
      <section class="card" aria-labelledby="active-tokens-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="active-tokens-title">{tr('Active Player Tokens', 'Token Player Aktif')}</h2>
            <p class="t-body-md muted">
              {tr(
                `Issued automatically when signing into banksal-player. Showing ${rp(overview.active_tokens_count)} active (${rp(overview.revoked_tokens_count)} revoked hidden).`,
                `Dibuat otomatis saat login ke banksal-player. Menampilkan ${rp(overview.active_tokens_count)} aktif (${rp(overview.revoked_tokens_count)} dicabut disembunyikan).`,
              )}
            </p>
          </div>
        </div>
        {#if overview.active_tokens.length > 0}
          <ul class="udash-list">
            {#each overview.active_tokens as tok (tok.id)}
              <li class="udash-row">
                <div class="udash-row__main">
                  <div class="udash-row__title">{tok.name}</div>
                  <div class="t-label-sm muted">
                    scope: {tok.scopes} · {tr('Last used', 'Terakhir dipakai')}: {formatRelative(tok.last_used_at)} · {tr('Expires', 'Kedaluwarsa')}: {formatDate(tok.expires_at)}
                  </div>
                </div>
                <button
                  type="button"
                  class="btn btn--secondary btn--sm"
                  onclick={() => (revokeTokTarget = tok)}
                >
                  {tr('Revoke', 'Cabut')}
                </button>
              </li>
            {/each}
          </ul>
        {:else}
          <p class="t-body-md muted">{tr('No active native player tokens on this account.', 'Belum ada token player native aktif di akun ini.')}</p>
        {/if}
      </section>

      <section class="card" aria-labelledby="listening-stats-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="listening-stats-title">{tr('My Listening Stats', 'Statistik Dengar Saya')}</h2>
            <p class="t-body-md muted">
              {rp(overview.stats.unique_tracks)} {tr('tracks', 'lagu')} · {rp(overview.stats.unique_artists)} {tr('artists', 'artis')} · {tr('Top Album', 'Album Teratas')}: {overview.stats.top_album}
            </p>
          </div>
        </div>
        {#if overview.stats.top_artists.length > 0}
          <ul class="stack gap-12" style="margin-bottom:14px;">
            {#each overview.stats.top_artists.slice(0, 4) as a (a.artist)}
              <li class="ip-row">
                <div class="ip-row__head">
                  <span class="t-body-md" style="font-weight:600;">{a.artist}</span>
                  <span class="ip-row__value">{rp(a.plays)} {tr('plays', 'putar')}</span>
                </div>
                <div class="track">
                  <span class="track__fill track__fill--primary" style={`width:${Math.max(5, Math.round(a.ratio * 100))}%`}></span>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
        {#if overview.stats.top_songs.length > 0}
          <ul class="udash-list">
            {#each overview.stats.top_songs.slice(0, 4) as s (s.id)}
              <li class="udash-row">
                <div class="udash-row__main">
                  <div class="udash-row__title">{s.title}</div>
                  <div class="t-label-sm muted">{s.artist} · {s.album}</div>
                </div>
                <span class="t-label-sm muted nowrap">{rp(s.plays)} {tr('plays', 'putar')}</span>
              </li>
            {/each}
          </ul>
        {:else}
          <p class="t-body-md muted">{tr('No listening history in this period yet.', 'Belum ada riwayat putar pada periode ini.')}</p>
        {/if}
      </section>
    </div>

    <div class="kpi-row kpi-row--4" style="margin-bottom:16px;">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Active Addon Keys', 'Key Addon Aktif')}</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(overview.usage.active_keys)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Total Addon Keys', 'Total Key Addon')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(overview.usage.key_count)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Addon Tracks Today', 'Track Addon Hari Ini')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="graphic_eq" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(overview.usage.tracks_today)}</span>
      </div>
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Addon Data Today', 'Data Addon Hari Ini')}</span>
          <span class="icon-tile icon-tile--sm"><Icon name="bar_chart" size={16} /></span>
        </div>
        <span class="kpi__value">{gb(overview.usage.bytes_today)} GB</span>
      </div>
    </div>

    <section class="card" class:card--flush={overview.keys.length > 0} aria-labelledby="saya-key-title">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg" id="saya-key-title">{tr('My BitChord Addon Keys', 'Key Addon BitChord Saya')}</h2>
          <p class="t-body-md muted">
            {tr(`${rp(overview.usage.active_keys)} active of ${rp(overview.usage.key_count)} keys · Used only for the BitChord addon. Resets at 00:00 WIB.`, `${rp(overview.usage.active_keys)} aktif dari ${rp(overview.usage.key_count)} key · Khusus untuk addon BitChord. Reset 00.00 WIB.`)}
          </p>
        </div>
        <a class="btn btn--secondary btn--sm" href="/app/saya/key" onclick={(e) => linkClick(e, '/app/saya/key')}>
          {tr('Manage Keys', 'Kelola Key')}
        </a>
      </div>

      {#if overview.keys.length > 0}
        <table class="keys-table">
          <caption>{tr('BitChord addon keys', 'Key addon BitChord')}</caption>
          <thead>
            <tr>
              <th scope="col">{tr('Addon Name', 'Nama Addon')}</th>
              <th scope="col">Key</th>
              <th scope="col">Status</th>
              <th scope="col">{tr('Expires', 'Kedaluwarsa')}</th>
              <th scope="col">{tr('Quota', 'Kuota')}</th>
            </tr>
          </thead>
          <tbody>
            {#each overview.keys as k (k.id)}
              <tr>
                <td><span class="cell-name">{k.name}</span></td>
                <td><span class="cell-key">{k.masked}</span></td>
                <td><Badge label={k.status_label} tone={k.tone} /></td>
                <td><span class="t-body-md">{k.expires_label}</span></td>
                <td><span class="t-label-sm muted">{k.quota_text}</span></td>
              </tr>
            {/each}
          </tbody>
        </table>

        <ul class="keys-cards">
          {#each overview.keys as k (k.id)}
            <li class="key-card">
              <div class="key-card__head">
                <span class="key-card__name">{k.name}</span>
                <Badge label={k.status_label} tone={k.tone} small />
              </div>
              <span class="key-card__key">{k.masked}</span>
              <div class="key-card__foot">
                <span class="t-label-sm muted">{k.expires_label} · {k.quota_text}</span>
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <EmptyState
          icon="inbox"
          title={tr('No BitChord addon keys yet', 'Belum ada key addon BitChord')}
          text={tr('Create a key only if you want to connect the BitChord external addon. banksal-player and OpenSubsonic do not use this key.', 'Buat key hanya jika Anda ingin memasang addon eksternal BitChord. banksal-player dan OpenSubsonic tidak memakai key ini.')}
          actionLabel={tr('Create Addon Key', 'Buat Key Addon')}
          actionIcon="add"
          onAction={() => navigate('/app/saya/key')}
        />
      {/if}
    </section>
  {/if}

  <ConfirmDialog
    open={Boolean(revokeTokTarget)}
    title={tr('Revoke device token?', 'Cabut token perangkat?')}
    message={tr(
      `The device "${revokeTokTarget?.name ?? ''}" will be signed out immediately and must log in again to access your account.`,
      `Perangkat "${revokeTokTarget?.name ?? ''}" akan langsung keluar dan wajib login ulang untuk mengakses akun Anda.`,
    )}
    confirmLabel={tr('Revoke Token', 'Cabut Token')}
    destructive
    busy={revokingTok}
    onConfirm={confirmRevokeToken}
    onCancel={() => {
      if (!revokingTok) revokeTokTarget = null;
    }}
  />
</AppShell>

<style>
  .udash-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    margin-bottom: 16px;
  }
  .udash-period {
    display: inline-flex;
    gap: 4px;
    padding: 4px;
    border-radius: 12px;
    border: 1px solid var(--border);
    background: var(--inset-90);
  }
  .udash-period__btn {
    padding: 6px 14px;
    border: 0;
    border-radius: 8px;
    background: transparent;
    color: var(--soft);
    font-size: 12.5px;
    font-weight: 600;
    cursor: pointer;
  }
  .udash-period__btn.is-active {
    background: var(--accent);
    color: var(--on-primary, #16130d);
  }
  .udash-meta-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  .udash-meta-item {
    padding: 12px;
    border-radius: 12px;
    border: 1px solid var(--border);
    background: var(--inset-90);
  }
  .udash-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .udash-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border-radius: 12px;
    border: 1px solid var(--border);
    background: var(--inset-90);
  }
  .udash-row__main {
    min-width: 0;
    flex: 1;
  }
  .udash-row__title {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink);
  }
  .udash-dot {
    inline-size: 8px;
    block-size: 8px;
    border-radius: 50%;
    background: var(--placeholder);
    flex-shrink: 0;
  }
  .udash-dot.is-live {
    background: var(--success, #56d4a0);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--success, #56d4a0) 25%, transparent);
  }
  @media (max-width: 640px) {
    .udash-meta-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
