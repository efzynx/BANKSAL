<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import { api, ApiError, type ApiEvent, type ApiStatsResponse } from '../lib/api';
  import { setUptime } from '../lib/session.svelte';
  import { linkClick } from '../lib/router.svelte';
  import { rp, rk, gb } from '../lib/format';

  let loading = $state(true);
  let errorMsg = $state('');
  let stats = $state<ApiStatsResponse | null>(null);
  let events = $state<ApiEvent[]>([]);

  async function load() {
    loading = true;
    errorMsg = '';
    try {
      const [s, ev] = await Promise.all([api.getStats(), api.getEvents(50)]);
      stats = s;
      events = ev.events;
      if (s.uptime) setUptime(s.uptime);
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.message : 'Gagal memuat ringkasan admin.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void load();
  });
</script>

<AppShell nav="admin" active="ringkasan">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">
        <span class="only-desktop">Ringkasan Admin &amp; Penggunaan</span>
        <span class="only-mobile">Admin Panel</span>
      </h1>
      <p class="t-body-lg muted">
        <span class="only-desktop">Pantau key aktif, pemakaian per alamat IP, dan budget server hari ini.</span>
        <span class="only-mobile">Key, pemakaian IP &amp; budget.</span>
      </p>
    </div>
    <a
      class="btn btn--primary only-desktop"
      href="/admin/key?dialog=tambah"
      onclick={(e) => linkClick(e, '/admin/key?dialog=tambah')}
    >
      <Icon name="add" size={15} />
      <span>Tambah API Key</span>
    </a>
  </div>

  <Subnav kind="admin" active="ringkasan" />

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading || !stats}
    <div class="loading-shell">Memuat ringkasan server...</div>
  {:else}
    <div class="kpi-row">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">
            <span class="only-desktop">Total API Key</span>
            <span class="only-mobile">Total Key</span>
          </span>
          <span class="icon-tile icon-tile--sm"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(stats.keys.total)}</span>
        <div class="kpi__delta">
          <span class="success-ink">{rp(stats.keys.active)} aktif</span>
          <span class="muted">· {rp(stats.keys.revoked)} dicabut</span>
          {#if stats.keys.expired > 0}
            <span class="warning-ink only-desktop">· {rp(stats.keys.expired)} kedaluwarsa</span>
          {/if}
        </div>
      </div>

      <div class="kpi only-desktop">
        <div class="kpi__head">
          <span class="kpi__label">Track Hari Ini</span>
          <span class="icon-tile icon-tile--sm icon-tile--info"><Icon name="query_stats" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(stats.today.tracks)}</span>
        <div class="kpi__delta">
          <span class="muted">{rp(stats.today.unique_ips)} alamat IP unik</span>
        </div>
      </div>

      <div class="kpi kpi--wide">
        <div class="kpi__head">
          <span class="kpi__label">Budget Hari Ini</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="speed" size={16} /></span>
        </div>
        <span class="kpi__value">
          {gb(stats.today.budget_used)} / {gb(stats.today.budget_total)} GB
        </span>
        <div
          class="track"
          role="progressbar"
          aria-label="Budget hari ini"
          aria-valuenow={stats.today.budget_pct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span class="track__fill track__fill--tertiary" style="width:{stats.today.budget_pct}%"></span>
        </div>
        <div class="kpi__delta">
          <span class="tertiary-ink">{stats.today.budget_pct}% terpakai</span>
          <span class="muted">· pulih 00:00 WIB</span>
        </div>
      </div>
    </div>

    <div class="grid-12">
      <section class="card col-7" aria-labelledby="chart-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="chart-title">Tren Track Harian</h2>
            <p class="t-body-md muted">Track yang diputar seluruh addon dalam 7 hari terakhir.</p>
          </div>
          {#if stats.has_traffic}
            <span class="pill">
              <span class="only-desktop">Puncak: {rp(stats.peak)} track</span>
              <span class="only-mobile">7 Hari</span>
            </span>
          {:else}
            <span class="pill only-mobile">7 Hari</span>
          {/if}
        </div>

        {#if stats.has_traffic}
          <div
            class="chart"
            role="img"
            aria-label={`Grafik track per hari selama 7 hari terakhir, puncak ${rp(stats.peak)} track`}
          >
            {#each stats.series as pt}
              <div class="chart__col">
                <span class="chart__value">{rk(pt.value)}</span>
                <div class="chart__bar-slot">
                  <span
                    class="chart__bar chart__bar--{pt.tone || 'muted'}"
                    style="--bar-h:{pt.bar}%"
                  ></span>
                </div>
                <span class="chart__day" class:chart__day--today={pt.today}>{pt.label}</span>
              </div>
            {/each}
          </div>
        {:else}
          <EmptyState
            icon="bar_chart"
            title="Belum ada track hari ini"
            text="Grafik dan daftar IP muncul setelah addon dipakai."
            compact
          />
        {/if}
      </section>

      <section class="card col-5" aria-labelledby="topip-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="topip-title">
              <span class="only-desktop">IP Paling Aktif Hari Ini</span>
              <span class="only-mobile">IP Paling Aktif</span>
            </h2>
            <p class="t-body-md muted only-desktop">
              Batas {rp(stats.limits.tracks_per_ip)} track per alamat per hari.
            </p>
          </div>
          <span class="accent-ink only-desktop"><Icon name="monitoring" size={18} /></span>
          <span class="pill only-mobile">cap {rp(stats.limits.tracks_per_ip)}/hari</span>
        </div>

        {#if stats.top_ips.length > 0}
          <ul class="ip-list stack gap-16">
            {#each stats.top_ips as ip (ip.full)}
              <li class="ip-row">
                <div class="ip-row__head">
                  <span class="ip-row__id" title={`Hash IP: ${ip.full}`}>{ip.id}</span>
                  <span class="ip-row__value">{rp(ip.tracks)} / {rp(ip.cap)}</span>
                </div>
                <div
                  class="track track--thick"
                  role="progressbar"
                  aria-label={`Pemakaian track alamat ${ip.id}`}
                  aria-valuenow={ip.pct}
                  aria-valuemin={0}
                  aria-valuemax={100}
                >
                  <span class="track__fill track__fill--{ip.tone}" style="width:{ip.pct}%"></span>
                </div>
              </li>
            {/each}
          </ul>
          <p class="t-label-sm faint">
            Alamat ditampilkan sebagai hash — IP mentah tidak pernah disimpan.
          </p>
        {:else}
          <EmptyState
            icon="bar_chart"
            title="Belum ada track hari ini"
            text="Grafik dan daftar IP muncul setelah addon dipakai."
            compact
          />
        {/if}
      </section>
    </div>

    <div class="grid-12">
      <section class="card col-12" aria-labelledby="events-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="events-title">Aktivitas terakhir</h2>
            <p class="t-body-md muted">
              50 event terakhir: key, akun, dan impor pustaka. Disimpan 90 hari.
            </p>
          </div>
          <span class="pill">{events.length} event</span>
        </div>

        {#if events.length > 0}
          <ul class="stack">
            {#each events as ev (ev.id)}
              <li class="event-row">
                <div class="event-row__main">
                  <Badge label={ev.kind} tone={ev.tone} small />
                  {#if ev.detail}<span class="t-body-md">{ev.detail}</span>{/if}
                  {#if ev.actor}<span class="t-label-sm muted">oleh {ev.actor}</span>{/if}
                </div>
                <span class="t-label-sm muted nowrap">{ev.at} WIB</span>
              </li>
            {/each}
          </ul>
        {:else}
          <EmptyState
            icon="inbox"
            title="Belum ada aktivitas"
            text="Event muncul setelah key atau akun dibuat, diubah, atau dicabut."
            compact
          />
        {/if}
      </section>
    </div>
  {/if}
</AppShell>
