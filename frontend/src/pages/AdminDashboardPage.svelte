<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Subnav from '../components/Subnav.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import R2UsageCard from '../components/R2UsageCard.svelte';
  import { api, ApiError, type ApiEvent, type ApiStatsResponse } from '../lib/api';
  import { setUptime } from '../lib/session.svelte';
  import { linkClick } from '../lib/router.svelte';
  import { rp, rk, gb } from '../lib/format';
  import { dateLocale, tr } from '../lib/i18n.svelte';

  type PeriodId = 'day' | 'week' | 'month' | 'year' | 'all';

  let loading = $state(true);
  let errorMsg = $state('');
  let staleError = $state('');
  let lastUpdatedAt = $state<number | null>(null);
  let stats = $state<ApiStatsResponse | null>(null);
  let events = $state<ApiEvent[]>([]);
  let period = $state<PeriodId>('week');
  let reqSeq = 0;

  function clientTz(): { tz?: string; tz_offset: number } {
    const tzOffset = -new Date().getTimezoneOffset();
    let tz: string | undefined;
    try {
      tz = Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
    } catch {
      tz = undefined;
    }
    return { tz, tz_offset: tzOffset };
  }

  function formatListenTime(ms: number): string {
    const totalMin = Math.floor(Math.max(0, ms) / 60000);
    if (totalMin < 60) {
      return `${rp(totalMin)} ${tr('min', 'mnt')}`;
    }
    const hrs = Math.floor(totalMin / 60);
    const remMin = totalMin % 60;
    if (remMin === 0) return `${rp(hrs)} ${tr('hr', 'jam')}`;
    return `${rp(hrs)}${tr('h', 'j')} ${remMin}${tr('m', 'm')}`;
  }

  function formatHoursDecimal(ms: number): string {
    const hrs = Math.max(0, ms) / 3_600_000;
    if (hrs >= 10) return `${hrs.toFixed(1)} ${tr('hrs', 'jam')}`;
    return `${hrs.toFixed(2)} ${tr('hrs', 'jam')}`;
  }

  function formatSourceName(src: string): string {
    switch (src) {
      case 'desktop':
        return 'Desktop Player';
      case 'native':
        return 'Legacy Player';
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
      default:
        return src || tr('Unknown', 'Tidak diketahui');
    }
  }

  function formatClock(unixMs: number): string {
    return new Date(unixMs).toLocaleTimeString(dateLocale(), {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    });
  }

  function formatQualityBadge(codec: string, bitDepth?: number, sampleRate?: number): string {
    const c = (codec || '').toLowerCase();
    const lossless = ['', 'flac', 'alac', 'wav', 'aiff', 'aif', 'dsd', 'dsf', 'dff', 'pcm'].includes(c);
    if (lossless && ((bitDepth ?? 0) > 16 || (sampleRate ?? 0) > 48000)) {
      return `${bitDepth || 24}/${Math.round((sampleRate || 96000) / 1000)}`;
    }
    if (lossless) return (c || 'LOSSLESS').toUpperCase();
    return c.toUpperCase() || 'AUDIO';
  }

  async function load(opts?: { silent?: boolean }) {
    const mySeq = ++reqSeq;
    if (!opts?.silent) {
      loading = true;
      errorMsg = '';
    }
    try {
      const tzParams = clientTz();
      const [s, ev] = await Promise.all([
        api.getStats({ period, ...tzParams }),
        api.getEvents(50),
      ]);
      if (mySeq !== reqSeq) return;
      stats = s;
      events = ev.events;
      staleError = '';
      lastUpdatedAt = Date.now();
      if (s.uptime) setUptime(s.uptime);
    } catch (err) {
      if (mySeq !== reqSeq) return;
      const msg = err instanceof ApiError ? err.message : tr('Failed to load admin overview.', 'Gagal memuat ringkasan admin.');
      if (opts?.silent && stats) {
        staleError = msg;
      } else {
        errorMsg = msg;
      }
    } finally {
      if (mySeq === reqSeq) {
        loading = false;
      }
    }
  }

  function selectPeriod(next: PeriodId) {
    if (period === next) return;
    period = next;
    void load({ silent: Boolean(stats) });
  }

  onMount(() => {
    void load();
  });

  const refreshTimer = setInterval(() => {
    if (typeof document !== 'undefined' && document.hidden) return;
    void load({ silent: true });
  }, 60_000);

  onDestroy(() => {
    clearInterval(refreshTimer);
  });

  let pb = $derived(stats?.playback ?? null);
  let pbSeriesMax = $derived(
    pb?.series?.reduce((acc, pt) => Math.max(acc, pt.plays), 0) ?? 0,
  );
  let pbHasSeries = $derived(pbSeriesMax > 0);
  let topSongMax = $derived(pb?.top_songs?.[0]?.plays ?? 1);

  let livePoints = $derived.by(() => {
    const raw = pb?.live.history ?? [];
    if (raw.length > 0) return raw;
    if (!pb) return [];
    return [
      {
        at_unix: pb.live.updated_at,
        active_users: pb.live.active_users,
        active_streams: pb.live.active_streams,
      },
    ];
  });

  let liveChart = $derived.by(() => {
    const pts = livePoints;
    const W = 560;
    const H = 160;
    const padX = 16;
    const padTop = 18;
    const padBot = 24;
    const innerW = W - padX * 2;
    const innerH = H - padTop - padBot;
    const maxVal = Math.max(
      1,
      ...pts.map((pt) => Math.max(pt.active_users, pt.active_streams)),
    );
    const peakUsers = pts.reduce((m, pt) => Math.max(m, pt.active_users), 0);
    const peakStreams = pts.reduce((m, pt) => Math.max(m, pt.active_streams), 0);
    const spanSec = 59 * 60;
    const latestPointUnix = pts[pts.length - 1]?.at_unix ?? 0;
    const windowEnd = Math.max(pb?.live.updated_at ?? 0, latestPointUnix);
    const windowStart = windowEnd - spanSec;
    const coords = pts.map((pt) => {
      const clamped = Math.min(windowEnd, Math.max(windowStart, pt.at_unix));
      const x = windowEnd > windowStart ? padX + ((clamped - windowStart) / spanSec) * innerW : W / 2;
      const yUsers = padTop + innerH - (pt.active_users / maxVal) * innerH;
      const yStreams = padTop + innerH - (pt.active_streams / maxVal) * innerH;
      return { ...pt, x, yUsers, yStreams };
    });
    const usersLine =
      coords.length <= 1
        ? ''
        : coords.map((c, i) => `${i === 0 ? 'M' : 'L'} ${c.x.toFixed(1)} ${c.yUsers.toFixed(1)}`).join(' ');
    const usersArea =
      coords.length <= 1
        ? ''
        : `${usersLine} L ${coords[coords.length - 1].x.toFixed(1)} ${(padTop + innerH).toFixed(1)} L ${coords[0].x.toFixed(1)} ${(padTop + innerH).toFixed(1)} Z`;
    const streamsLine =
      coords.length <= 1
        ? ''
        : coords.map((c, i) => `${i === 0 ? 'M' : 'L'} ${c.x.toFixed(1)} ${c.yStreams.toFixed(1)}`).join(' ');
    const firstLabel = windowStart > 0 ? formatClock(windowStart * 1000).slice(0, 5) : '';
    const lastLabel = windowEnd > 0 ? formatClock(windowEnd * 1000).slice(0, 5) : '';
    return { W, H, padX, padTop, innerH, maxVal, peakUsers, peakStreams, coords, usersLine, usersArea, streamsLine, firstLabel, lastLabel };
  });
</script>

<AppShell nav="admin" active="ringkasan">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">{tr('Overview', 'Ringkasan')}</h1>
      <p class="t-body-md muted">
        {tr('Global playback across native players, Web, OpenSubsonic scrobbles, and deduplicated addon stream starts.', 'Statistik pemutaran global lintas player native, Web, scrobble OpenSubsonic, dan stream start addon terdeduplikasi.')}
      </p>
    </div>
    <div class="dash-head-actions">
      <a
        class="btn btn--primary only-desktop"
        href="/app/admin/key?dialog=tambah"
        onclick={(e) => linkClick(e, '/app/admin/key?dialog=tambah')}
      >
        <Icon name="add" size={15} />
        <span>{tr('New API Key', 'Tambah API Key')}</span>
      </a>
    </div>
  </div>

  <Subnav kind="admin" active="ringkasan" />

  {#if errorMsg}
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
      <div style="flex:1;min-width:220px;"><Alert kind="error" text={errorMsg} /></div>
      <button type="button" class="btn btn--secondary btn--sm" onclick={() => void load()}>
        {tr('Retry', 'Coba lagi')}
      </button>
    </div>
  {/if}

  {#if staleError}
    <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;">
      <div style="flex:1;min-width:220px;">
        <Alert
          kind="warning"
          text={tr(
            `Data may be outdated${lastUpdatedAt ? ` (last updated ${formatClock(lastUpdatedAt)})` : ''}. ${staleError}`,
            `Data mungkin belum terbaru${lastUpdatedAt ? ` (pembaruan terakhir ${formatClock(lastUpdatedAt)})` : ''}. ${staleError}`,
          )}
        />
      </div>
      <button type="button" class="btn btn--secondary btn--sm" onclick={() => void load({ silent: true })}>
        {tr('Retry', 'Coba lagi')}
      </button>
    </div>
  {/if}

  {#if loading || !stats}
    <div class="loading-shell">{tr('Loading server overview...', 'Memuat ringkasan server...')}</div>
  {:else}
    {#if pb}
      <div class="dash-period-bar">
        <div class="set-tabs" role="tablist" aria-label={tr('Playback statistics period', 'Periode statistik pemutaran')}>
          {#each [
            ['day', tr('Today', 'Hari ini')],
            ['week', tr('7 Days', '7 Hari')],
            ['month', tr('30 Days', '30 Hari')],
            ['year', tr('12 Months', '12 Bulan')],
            ['all', tr('All Time', 'Semua')],
          ] as [id, label]}
            <button
              type="button"
              role="tab"
              class="set-tab"
              class:is-active={period === id}
              aria-selected={period === id}
              onclick={() => selectPeriod(id as PeriodId)}
            >
              {label}
            </button>
          {/each}
        </div>
        <span class="t-label-sm muted">
          {tr('Auto-refresh every 1 minute', 'Refresh otomatis tiap 1 menit')}
        </span>
      </div>

      <!-- Live & Global Playback KPIs -->
      <div class="kpi-row">
        <div class="kpi">
          <div class="kpi__head">
            <span class="kpi__label">{tr('Active Now', 'Aktif Live')}</span>
            <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="monitoring" size={16} /></span>
          </div>
          <span class="kpi__value">{rp(pb.live.active_users)}</span>
          <div class="kpi__delta">
            <span class="success-ink">{rp(pb.live.active_streams)} {tr('active streams', 'stream aktif')}</span>
            <span class="muted">· {tr('last 5 min', '5 mnt terakhir')}</span>
          </div>
        </div>

        <div class="kpi">
          <div class="kpi__head">
            <span class="kpi__label">{tr('Total Plays', 'Total Putar')}</span>
            <span class="icon-tile icon-tile--sm icon-tile--info"><Icon name="query_stats" size={16} /></span>
          </div>
          <span class="kpi__value">{rp(pb.total_plays)}</span>
          <div class="kpi__delta">
            <span class="muted">
              {rp(pb.global_plays)} {tr('global', 'global')} · {rp(pb.vault_plays)} {tr('vault', 'vault')}
            </span>
          </div>
        </div>

        <div class="kpi">
          <div class="kpi__head">
            <span class="kpi__label">{tr('Listen Time', 'Waktu Dengar')}</span>
            <span class="icon-tile icon-tile--sm"><Icon name="schedule" size={16} /></span>
          </div>
          <span class="kpi__value">{formatListenTime(pb.total_listen_ms)}</span>
          <div class="kpi__delta">
            <span class="muted">
              {formatHoursDecimal(pb.total_listen_ms)} · {tr('today', 'hari ini')} {formatListenTime(pb.today_listen_ms)}
            </span>
          </div>
        </div>

        <div class="kpi">
          <div class="kpi__head">
            <span class="kpi__label">{tr('Audio Quality', 'Kualitas Audio')}</span>
            <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="high_quality" size={16} /></span>
          </div>
          <span class="kpi__value">{pb.hires_pct}% Hi-Res</span>
          <div class="kpi__delta">
            <span class="tertiary-ink">{pb.lossless_pct}% {tr('lossless', 'lossless')}</span>
            {#if pb.peak_hour >= 0}
              <span class="muted">· {tr('peak', 'puncak')} {String(pb.peak_hour).padStart(2, '0')}:00</span>
            {/if}
          </div>
        </div>
      </div>

      <!-- Secondary insight strip -->
      <div class="dash-mini-stats">
        <div>
          <span class="t-label-sm muted">{tr('Listeners', 'Pendengar')}</span>
          <strong class="cell-key">{rp(pb.unique_listeners)}</strong>
        </div>
        <div>
          <span class="t-label-sm muted">{tr('Unique Tracks', 'Lagu Unik')}</span>
          <strong class="cell-key">{rp(pb.unique_tracks)}</strong>
        </div>
        <div>
          <span class="t-label-sm muted">{tr('Unique Artists', 'Artis Unik')}</span>
          <strong class="cell-key">{rp(pb.unique_artists)}</strong>
        </div>
        <div>
          <span class="t-label-sm muted">{tr('Unique Albums', 'Album Unik')}</span>
          <strong class="cell-key">{rp(pb.unique_albums)}</strong>
        </div>
        <div>
          <span class="t-label-sm muted">{tr('Plays Today', 'Putar Hari Ini')}</span>
          <strong class="cell-key">{rp(pb.today_plays)}</strong>
        </div>
      </div>

      <!-- Live Listeners Trend + Client Sources -->
      <div class="grid-12">
        <section class="card col-7" aria-labelledby="live-listeners-title">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg" id="live-listeners-title">{tr('Live Listener Trend', 'Tren Pendengar Live')}</h2>
              <p class="t-label-sm muted">
                {tr('Realtime listener and active stream count sampled over the last 60 minutes.', 'Grafik realtime jumlah pendengar dan stream aktif selama 60 menit terakhir.')}
              </p>
            </div>
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">
              {pb.live.active_users} {tr('online', 'aktif')} · {pb.live.active_streams} {tr('streams', 'stream')}
            </span>
          </div>

          <div class="live-chart-meta">
            <div class="live-legend">
              <span class="live-legend__item"><span class="live-legend__swatch is-users"></span>{tr('Active Listeners', 'Pendengar Aktif')} ({tr('peak', 'puncak')} {rp(liveChart.peakUsers)})</span>
              <span class="live-legend__item"><span class="live-legend__swatch is-streams"></span>{tr('Active Streams', 'Stream Aktif')} ({tr('peak', 'puncak')} {rp(liveChart.peakStreams)})</span>
            </div>
            <span class="t-label-sm muted">{tr('Max scale:', 'Skala maks:')} {rp(liveChart.maxVal)}</span>
          </div>

          <div class="live-chart-wrap" role="img" aria-label={tr('Realtime active listeners line chart', 'Grafik garis pendengar aktif realtime')}>
            <svg viewBox={`0 0 ${liveChart.W} ${liveChart.H}`} preserveAspectRatio="none" class="live-chart-svg">
              <defs>
                <linearGradient id="liveUsersFill" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stop-color="var(--accent)" stop-opacity="0.28" />
                  <stop offset="100%" stop-color="var(--accent)" stop-opacity="0" />
                </linearGradient>
              </defs>
              <line x1={liveChart.padX} y1={liveChart.padTop} x2={liveChart.W - liveChart.padX} y2={liveChart.padTop} class="live-grid-line" />
              <line x1={liveChart.padX} y1={liveChart.padTop + liveChart.innerH / 2} x2={liveChart.W - liveChart.padX} y2={liveChart.padTop + liveChart.innerH / 2} class="live-grid-line" />
              <line x1={liveChart.padX} y1={liveChart.padTop + liveChart.innerH} x2={liveChart.W - liveChart.padX} y2={liveChart.padTop + liveChart.innerH} class="live-grid-line" />
              {#if liveChart.usersArea}<path d={liveChart.usersArea} fill="url(#liveUsersFill)" />{/if}
              {#if liveChart.streamsLine}<path d={liveChart.streamsLine} fill="none" class="live-line-streams" />{/if}
              {#if liveChart.usersLine}<path d={liveChart.usersLine} fill="none" class="live-line-users" />{/if}
              {#each liveChart.coords as pt (pt.at_unix)}
                <circle cx={pt.x} cy={pt.yUsers} r="3" class="live-dot-users">
                  <title>{`${formatClock(pt.at_unix * 1000)} · ${rp(pt.active_users)} ${tr('listeners', 'pendengar')} · ${rp(pt.active_streams)} ${tr('streams', 'stream')}`}</title>
                </circle>
              {/each}
            </svg>
            <div class="live-chart-axis t-label-sm muted">
              <span>{liveChart.firstLabel}</span>
              <span>{tr('60 min window', 'Jendela 60 mnt')}</span>
              <span>{liveChart.lastLabel}</span>
            </div>
          </div>
        </section>

        <section class="card col-5" aria-labelledby="sources-title">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg" id="sources-title">{tr('Client Sources', 'Sumber Klien')}</h2>
              <p class="t-label-sm muted">
                {tr('History-reporting players, OpenSubsonic scrobbles, and addon stream starts (estimated duration).', 'Player pelapor riwayat, scrobble OpenSubsonic, dan stream start addon (durasi estimasi).')}
              </p>
            </div>
          </div>

          {#if pb.sources.length > 0}
            <ul class="stack gap-16">
              {#each pb.sources as src (src.source)}
                <li class="ip-row">
                  <div class="ip-row__head">
                    <span class="t-body-md" style="font-weight:600;">{formatSourceName(src.source)}</span>
                    <span class="ip-row__value">
                      {rp(src.plays)} {tr('plays', 'putar')}
                      {#if src.listen_ms > 0} · {formatListenTime(src.listen_ms)}{/if}
                    </span>
                  </div>
                  <div class="track track--thick">
                    <span
                      class="track__fill track__fill--{src.source === 'addon' ? 'tertiary' : 'primary'}"
                      style={`width:${Math.max(4, Math.round(src.ratio * 100))}%`}
                    ></span>
                  </div>
                </li>
              {/each}
            </ul>
          {:else}
            <EmptyState
              icon="devices"
              title={tr('No playback recorded yet', 'Belum ada data pemutaran')}
              text={tr('Client source breakdown will appear once tracks are played.', 'Rincian sumber klien akan muncul setelah ada lagu yang diputar.')}
              compact
            />
          {/if}
        </section>
      </div>

      <!-- Native + OpenSubsonic Global Playback Chart -->
      {#if pb.series && pb.series.length > 0}
        <div class="grid-12">
          <section class="card col-12" aria-labelledby="pb-chart-title">
            <div class="card__head">
              <div class="card__text">
                <h2 class="t-title-lg" id="pb-chart-title">{tr('Global Playback Activity', 'Aktivitas Pemutaran Global')}</h2>
                <p class="t-label-sm muted">
                  {tr('Recorded plays and deduplicated addon stream starts. Un-scrobbled OpenSubsonic streams and pre-upgrade quota counters are excluded.', 'Pemutaran tercatat dan stream start addon terdeduplikasi. Stream OpenSubsonic tanpa scrobble dan kuota lama sebelum upgrade tidak dicampur.')}
                </p>
              </div>
              {#if pbHasSeries}
                <span class="t-label-sm muted" style="font-family:var(--font-mono);">
                  {tr('Peak', 'Puncak')} {rp(pbSeriesMax)} {tr('plays', 'putar')}
                </span>
              {/if}
            </div>

            {#if pbHasSeries}
              <div class="chart chart--compact" role="img" aria-label={tr('Global playback chart', 'Grafik pemutaran global')}>
                {#each pb.series as pt (pt.key)}
                  {@const barPct = pbSeriesMax > 0 ? Math.round((pt.plays / pbSeriesMax) * 100) : 0}
                  <div class="chart__col" title={`${pt.label}: ${rp(pt.plays)} plays · ${formatListenTime(pt.listen_ms)}`}>
                    <span class="chart__value">{pt.plays > 0 ? rk(pt.plays) : ''}</span>
                    <div class="chart__bar-slot">
                      <span
                        class="chart__bar chart__bar--{pt.plays > 0 ? 'primary' : 'muted'}"
                        style={`--bar-h:${barPct}%`}
                      ></span>
                    </div>
                    <span class="chart__day">{pt.label}</span>
                  </div>
                {/each}
              </div>
            {:else}
              <EmptyState
                icon="bar_chart"
                title={tr('No playback in this period', 'Belum ada pemutaran pada periode ini')}
                text={tr('Try selecting a wider range such as 30 Days or All Time.', 'Coba pilih rentang waktu yang lebih panjang seperti 30 Hari atau Semua.')}
                compact
              />
            {/if}
          </section>
        </div>
      {/if}

      <!-- Top Songs, Top Artists, Top Albums -->
      <div class="dash-rankings-grid">
        <section class="card" aria-labelledby="top-songs-title">
          <div class="card__head">
            <h2 class="t-title-lg" id="top-songs-title">{tr('Top Songs', 'Lagu Teratas')}</h2>
            <span class="t-label-sm muted">{pb.top_songs.length}</span>
          </div>
          {#if pb.top_songs.length > 0}
            <ol class="dash-rank-list">
              {#each pb.top_songs as song, idx (song.id)}
                <li class="dash-rank-item">
                  <span class="dash-rank-idx">{idx + 1}</span>
                  <div class="dash-rank-body">
                    <div class="dash-rank-title">{song.title}</div>
                    <div class="t-label-sm muted truncate">{song.artist} · {song.album || tr('Single', 'Single')}</div>
                    <div class="track track--thin">
                      <span class="track__fill track__fill--primary" style={`width:${Math.max(4, Math.round((song.plays / topSongMax) * 100))}%`}></span>
                    </div>
                  </div>
                  <div class="dash-rank-meta">
                    <span class="t-label-sm cell-key">{rp(song.plays)}</span>
                    <span class="dash-qual-tag">{formatQualityBadge(song.codec, song.bit_depth, song.sample_rate)}</span>
                  </div>
                </li>
              {/each}
            </ol>
          {:else}
            <EmptyState icon="music_note" title={tr('No songs yet', 'Belum ada lagu')} text={tr('Played tracks will be ranked here.', 'Lagu yang diputar akan dirangkum di sini.')} compact />
          {/if}
        </section>

        <section class="card" aria-labelledby="top-artists-title">
          <div class="card__head">
            <h2 class="t-title-lg" id="top-artists-title">{tr('Top Artists', 'Artis Teratas')}</h2>
            <span class="t-label-sm muted">{pb.top_artists.length}</span>
          </div>
          {#if pb.top_artists.length > 0}
            <ol class="dash-rank-list">
              {#each pb.top_artists as art, idx (art.artist)}
                <li class="dash-rank-item">
                  <span class="dash-rank-idx">{idx + 1}</span>
                  <div class="dash-rank-body">
                    <div class="dash-rank-title">{art.artist}</div>
                    <div class="track track--thin">
                      <span class="track__fill track__fill--tertiary" style={`width:${Math.max(4, Math.round(art.ratio * 100))}%`}></span>
                    </div>
                  </div>
                  <div class="dash-rank-meta">
                    <span class="t-label-sm cell-key">{rp(art.plays)} {tr('plays', 'putar')}</span>
                  </div>
                </li>
              {/each}
            </ol>
          {:else}
            <EmptyState icon="person" title={tr('No artists yet', 'Belum ada artis')} text={tr('Most played artists appear here.', 'Artis yang paling sering diputar muncul di sini.')} compact />
          {/if}
        </section>

        <section class="card" aria-labelledby="top-albums-title">
          <div class="card__head">
            <h2 class="t-title-lg" id="top-albums-title">{tr('Top Albums', 'Album Teratas')}</h2>
            <span class="t-label-sm muted">{pb.top_albums.length}</span>
          </div>
          {#if pb.top_albums.length > 0}
            <ol class="dash-rank-list">
              {#each pb.top_albums as alb, idx (`${alb.artist}-${alb.album}`)}
                <li class="dash-rank-item">
                  <span class="dash-rank-idx">{idx + 1}</span>
                  <div class="dash-rank-body">
                    <div class="dash-rank-title">{alb.album}</div>
                    <div class="t-label-sm muted truncate">{alb.artist} · {formatListenTime(alb.listen_ms)}</div>
                    <div class="track track--thin">
                      <span class="track__fill track__fill--primary" style={`width:${Math.max(4, Math.round(alb.ratio * 100))}%`}></span>
                    </div>
                  </div>
                  <div class="dash-rank-meta">
                    <span class="t-label-sm cell-key">{rp(alb.plays)}</span>
                  </div>
                </li>
              {/each}
            </ol>
          {:else}
            <EmptyState icon="album" title={tr('No albums yet', 'Belum ada album')} text={tr('Most played albums appear here.', 'Album yang paling sering diputar muncul di sini.')} compact />
          {/if}
        </section>
      </div>
    {/if}

    <!-- Addon / API Key / Daily Budget KPIs -->
    <div class="kpi-row">
      <div class="kpi">
        <div class="kpi__head">
          <span class="kpi__label">
            <span class="only-desktop">{tr('Total API Keys', 'Total API Key')}</span>
            <span class="only-mobile">{tr('Total Keys', 'Total Key')}</span>
          </span>
          <span class="icon-tile icon-tile--sm"><Icon name="vpn_key" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(stats.keys.total)}</span>
        <div class="kpi__delta">
          <span class="success-ink">{rp(stats.keys.active)} {tr('active', 'aktif')}</span>
          <span class="muted">· {rp(stats.keys.revoked)} {tr('revoked', 'dicabut')}</span>
          {#if stats.keys.expired > 0}
            <span class="warning-ink only-desktop">· {rp(stats.keys.expired)} {tr('expired', 'kedaluwarsa')}</span>
          {/if}
        </div>
      </div>

      <div class="kpi only-desktop">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Addon Tracks Today', 'Track Addon Hari Ini')}</span>
          <span class="icon-tile icon-tile--sm icon-tile--info"><Icon name="query_stats" size={16} /></span>
        </div>
        <span class="kpi__value">{rp(stats.today.tracks)}</span>
        <div class="kpi__delta">
          <span class="muted">{rp(stats.today.unique_ips)} {tr('unique IPs · quota-booked', 'IP unik · tercatat kuota')}</span>
        </div>
      </div>

      <div class="kpi kpi--wide">
        <div class="kpi__head">
          <span class="kpi__label">{tr('Daily Budget', 'Budget Hari Ini')}</span>
          <span class="icon-tile icon-tile--sm icon-tile--success"><Icon name="speed" size={16} /></span>
        </div>
        <span class="kpi__value">
          {gb(stats.today.budget_used)} / {gb(stats.today.budget_total)} GB
        </span>
        <div
          class="track"
          role="progressbar"
          aria-label={tr('Daily budget', 'Budget hari ini')}
          aria-valuenow={stats.today.budget_pct}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span class="track__fill track__fill--tertiary" style="width:{stats.today.budget_pct}%"></span>
        </div>
        <div class="kpi__delta">
          <span class="tertiary-ink">{stats.today.budget_pct}% {tr('used', 'terpakai')}</span>
          <span class="muted">· {tr('resets 00:00 WIB', 'reset 00:00 WIB')}</span>
        </div>
      </div>
    </div>

    {#if stats.r2_storage}
      <R2UsageCard usage={stats.r2_storage} showLink />
    {/if}

    <div class="grid-12">
      <section class="card col-7" aria-labelledby="chart-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="chart-title">{tr('Addon 7-Day Traffic', 'Trafik Addon 7 Hari')}</h2>
          </div>
          {#if stats.has_traffic}
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">
              {tr('Peak', 'Puncak')} {rp(stats.peak)}
            </span>
          {/if}
        </div>

        {#if stats.has_traffic}
          <div
            class="chart"
            role="img"
            aria-label={tr(
              `Addon tracks played per day over the last 7 days, peak ${rp(stats.peak)} tracks`,
              `Grafik track addon per hari selama 7 hari terakhir, puncak ${rp(stats.peak)} track`,
            )}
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
            title={tr('No addon tracks today', 'Belum ada track addon hari ini')}
            text={tr('Charts and active IP stats appear once the addon starts streaming.', 'Grafik dan daftar IP akan muncul setelah addon mulai digunakan.')}
            compact
          />
        {/if}
      </section>

      <section class="card col-5" aria-labelledby="topip-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="topip-title">{tr('Active Addon Clients', 'Klien Addon Aktif')}</h2>
            <p class="t-label-sm muted only-desktop">
              {tr(`Limit ${rp(stats.limits.tracks_per_ip)} tracks / IP / day`, `Batas ${rp(stats.limits.tracks_per_ip)} track / IP / hari`)}
            </p>
          </div>
          <span class="accent-ink only-desktop"><Icon name="monitoring" size={18} /></span>
        </div>

        {#if stats.top_ips.length > 0}
          <ul class="ip-list stack gap-16">
            {#each stats.top_ips as ip (ip.full)}
              <li class="ip-row">
                <div class="ip-row__head">
                  <span class="ip-row__id" title={`IP Hash: ${ip.full}`}>{ip.id}</span>
                  <span class="ip-row__value">{rp(ip.tracks)} / {rp(ip.cap)}</span>
                </div>
                <div
                  class="track track--thick"
                  role="progressbar"
                  aria-label={tr(`Track usage for ${ip.id}`, `Pemakaian track alamat ${ip.id}`)}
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
            {tr('Addresses are displayed as hashes — raw IP addresses are never stored.', 'Alamat ditampilkan sebagai hash — IP mentah tidak pernah disimpan.')}
          </p>
        {:else}
          <EmptyState
            icon="bar_chart"
            title={tr('No addon tracks today', 'Belum ada track addon hari ini')}
            text={tr('Charts and active IP stats appear once the addon starts streaming.', 'Grafik dan daftar IP akan muncul setelah addon mulai digunakan.')}
            compact
          />
        {/if}
      </section>
    </div>

    <div class="grid-12">
      <section class="card col-12" aria-labelledby="events-title">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg" id="events-title">{tr('Recent Activity', 'Aktivitas Terakhir')}</h2>
          </div>
          <span class="t-label-sm muted" style="font-family:var(--font-mono);">
            {events.length} {tr(events.length === 1 ? 'event' : 'events', 'event')}
          </span>
        </div>

        {#if events.length > 0}
          <div class="event-scroll-wrap" role="region" aria-label={tr('Recent activity log', 'Log aktivitas terakhir')}>
            <ul class="stack">
              {#each events as ev (ev.id)}
                <li class="event-row">
                  <div class="event-row__main">
                    <Badge label={ev.kind} tone={ev.tone} small />
                    {#if ev.detail}<span class="t-body-md">{ev.detail}</span>{/if}
                    {#if ev.actor}<span class="t-label-sm muted">{tr('by', 'oleh')} {ev.actor}</span>{/if}
                  </div>
                  <span class="t-label-sm muted nowrap">{ev.at} WIB</span>
                </li>
              {/each}
            </ul>
          </div>
        {:else}
          <EmptyState
            icon="inbox"
            title={tr('No recent activity', 'Belum ada aktivitas')}
            text={tr('Events appear when API keys or accounts are created, updated, or revoked.', 'Event akan muncul saat API key atau akun dibuat, diubah, atau dicabut.')}
            compact
          />
        {/if}
      </section>
    </div>
  {/if}
</AppShell>
