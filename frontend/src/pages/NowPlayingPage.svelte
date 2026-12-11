<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { formatAudioSpecs, formatBytes, formatDuration } from '../lib/format';
  import {
    player,
    togglePlay,
    nextTrack,
    prevTrack,
    seekTo,
    setVolume,
    toggleMute,
    toggleShuffle,
    cycleRepeat,
    toggleTrackFavorite,
  } from '../lib/player.svelte';
  import { isTrackOffline, saveTrackOffline, removeTrackOffline } from '../lib/offline.svelte';
  import { navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';

  type ArtViewMode = 'disc' | 'sleeve';
  const ART_MODE_KEY = 'banksal_now_art_view';

  function loadArtView(): ArtViewMode {
    if (typeof window === 'undefined') return 'disc';
    try {
      const saved = window.localStorage.getItem(ART_MODE_KEY);
      if (saved === 'sleeve' || saved === 'disc') return saved;
    } catch {
      // Abaikan jika localStorage tidak tersedia.
    }
    return 'disc';
  }

  let artView = $state<ArtViewMode>(loadArtView());

  function setArtView(mode: ArtViewMode) {
    artView = mode;
    if (typeof window !== 'undefined') {
      try {
        window.localStorage.setItem(ART_MODE_KEY, mode);
      } catch {
        // Abaikan jika penyimpanan dibatasi.
      }
    }
  }

  let cur = $derived(player.current);
  let coverSrc = $derived(cur?.cover_url ? apiAssetUrl(cur.cover_url) : '');
  let cached = $derived(cur ? isTrackOffline(cur.id) : false);
  let seekMax = $derived(Math.max(1, player.duration || cur?.duration || 1));
  let effectiveVol = $derived(player.muted ? 0 : player.volume);

  let khzText = $derived.by(() => {
    if (!cur?.sample_rate) return '';
    return Number.isInteger(cur.sample_rate / 1000)
      ? `${cur.sample_rate / 1000} kHz`
      : `${(cur.sample_rate / 1000).toFixed(1)} kHz`;
  });

  let kbpsText = $derived.by(() => {
    if (!cur?.bitrate || cur.bitrate <= 0) return '';
    const kbps = cur.bitrate > 10000 ? Math.round(cur.bitrate / 1000) : Math.round(cur.bitrate);
    return `${kbps} kbps`;
  });

  function onSeek(ev: Event) {
    seekTo(Number((ev.currentTarget as HTMLInputElement).value));
  }

  function onVol(ev: Event) {
    setVolume(Number((ev.currentTarget as HTMLInputElement).value));
  }

  async function handleOfflineToggle() {
    if (!cur) return;
    if (cached) {
      await removeTrackOffline(cur.id);
      showToast('Dihapus dari cache offline.', 'info');
    } else {
      try {
        await saveTrackOffline(cur);
        showToast('Track disimpan untuk putar offline.', 'success');
      } catch (err) {
        showToast(err instanceof Error ? err.message : 'Gagal menyimpan offline.', 'error');
      }
    }
  }
</script>

<AppShell nav="player" active="now">
  <div class="now-stage">
    {#if coverSrc}
      <div class="now-aura" aria-hidden="true">
        <img class="now-aura__img" src={coverSrc} alt="" />
      </div>
    {:else}
      <div class="now-aura now-aura--ambient" aria-hidden="true"></div>
    {/if}

    {#if !cur}
      <section class="card now-empty">
        <div class="dap-disc-well now-empty__well">
          <div class="dap-disc">
            <div class="album-card__fallback"><Icon name="album" size={48} /></div>
            <span class="dap-disc__spindle" aria-hidden="true"></span>
          </div>
        </div>
        <h1 class="t-headline-md">Belum ada lagu diputar</h1>
        <p class="t-body-md muted">
          Pilih album atau track lossless dari Pustaka untuk menghidupkan panggung pemutar Hi-Fi.
        </p>
        <div class="form-actions" style="justify-content:center;">
          <button type="button" class="btn btn--primary" onclick={() => navigate('/player')}>
            <Icon name="library_music" size={16} />
            <span>Jelajah Pustaka</span>
          </button>
        </div>
      </section>
    {:else}
      <section class="dap-chassis" aria-label="Deck Now Playing">
        <!-- Zona 1: Turntable & Album Artwork Bay -->
        <div class="dap-bay">
          <div class="dap-header">
            <div class="dap-header__pills">
              <span class="spec-pill" class:spec-pill--vault={cur.scope === 'personal'}>
                {cur.scope === 'personal' ? 'VAULT PRIBADI' : 'KATALOG GLOBAL'}
              </span>
              {#if player.fromOfflineCache}
                <span class="spec-pill spec-pill--offline">OFFLINE</span>
              {/if}
            </div>

            <div class="dap-art-switch" role="group" aria-label="Tampilan sampul">
              <button
                type="button"
                class="dap-art-switch__btn"
                aria-pressed={artView === 'disc'}
                onclick={() => setArtView('disc')}
              >
                <Icon name="album" size={14} />
                <span>Piringan</span>
              </button>
              <button
                type="button"
                class="dap-art-switch__btn"
                aria-pressed={artView === 'sleeve'}
                onclick={() => setArtView('sleeve')}
              >
                <Icon name="library_music" size={14} />
                <span>Sampul</span>
              </button>
            </div>
          </div>

          <div class="dap-disc-well" class:dap-disc-well--sleeve={artView === 'sleeve'}>
            {#if artView === 'disc'}
              <div class="dap-disc" class:dap-disc--playing={player.playing}>
                {#if coverSrc}
                  <img src={coverSrc} alt={`Sampul ${cur.album || cur.title}`} />
                {:else}
                  <div class="album-card__fallback">
                    <Icon name="album" size={64} />
                  </div>
                {/if}
                <span class="dap-disc__grooves" aria-hidden="true"></span>
                <span class="dap-disc__spindle" aria-hidden="true"></span>
              </div>
            {:else}
              <div class="dap-sleeve">
                {#if coverSrc}
                  <img src={coverSrc} alt={`Sampul ${cur.album || cur.title}`} />
                {:else}
                  <div class="album-card__fallback">
                    <Icon name="album" size={64} />
                  </div>
                {/if}
              </div>
            {/if}

            <div
              class="dap-eq-badge"
              class:dap-eq-badge--active={player.playing}
              aria-hidden="true"
            >
              <span class="dap-eq-bar"></span>
              <span class="dap-eq-bar"></span>
              <span class="dap-eq-bar"></span>
              <span class="dap-eq-bar"></span>
            </div>
          </div>

          <div class="dap-bay__foot">
            <span class="dap-signal-state">
              <span
                class="dap-signal-dot"
                class:dap-signal-dot--live={player.playing}
                aria-hidden="true"
              ></span>
              <span>{player.playing ? 'SEDANG DIPUTAR' : 'SIAGA / JEDA'}</span>
            </span>
            {#if player.queue.length > 1 && player.queueIndex >= 0}
              <span class="dap-bay__pos">
                TREK {String(player.queueIndex + 1).padStart(2, '0')} / {String(player.queue.length).padStart(2, '0')}
              </span>
            {/if}
          </div>
        </div>

        <!-- Zona 2 & 3 (Kolom Kanan Desktop: Layar Info + Konsol Kontrol Taktil) -->
        <div class="dap-console-col">
          <div class="dap-display">
            <div class="dap-track-info">
              <h1 class="dap-track-info__title">{cur.title}</h1>
              <p class="dap-track-info__artist">{cur.artist}</p>
              {#if cur.album || cur.year}
                <p class="dap-track-info__album">
                  {cur.album}{cur.album && cur.year ? ' · ' : ''}{cur.year || ''}
                </p>
              {/if}
              <p class="dap-track-info__specs dap-track-info__specs--compact">
                {formatAudioSpecs(cur)}
              </p>
            </div>

            <dl class="dap-telemetry" aria-label="Spesifikasi sinyal audio">
              <div class="dap-telemetry__cell">
                <dt>Format</dt>
                <dd>{(cur.codec || 'FLAC').toUpperCase()}</dd>
              </div>
              {#if cur.bit_depth || khzText}
                <div class="dap-telemetry__cell">
                  <dt>Resolusi</dt>
                  <dd>
                    {cur.bit_depth ? `${cur.bit_depth}-bit` : ''}{cur.bit_depth && khzText ? ' / ' : ''}{khzText}
                  </dd>
                </div>
              {/if}
              {#if kbpsText}
                <div class="dap-telemetry__cell">
                  <dt>Bitrate</dt>
                  <dd>{kbpsText}</dd>
                </div>
              {/if}
              {#if cur.size_bytes > 0}
                <div class="dap-telemetry__cell">
                  <dt>Berkas</dt>
                  <dd>{formatBytes(cur.size_bytes)}</dd>
                </div>
              {/if}
            </dl>
          </div>

          <div class="dap-deck">
            {#if player.error}
              <p class="t-label-sm dap-error">{player.error}</p>
            {/if}

            <!-- Recessed Progress Groove -->
            <div class="dap-groove-wrap">
              <input
                type="range"
                class="dap-groove"
                aria-label="Posisi lagu"
                aria-valuetext={`${formatDuration(player.currentTime)} dari ${formatDuration(player.duration || cur.duration)}`}
                min={0}
                max={seekMax}
                step={0.25}
                value={player.currentTime}
                style={`--attr-min:0;--attr-max:${seekMax};--control-value:${player.currentTime};`}
                oninput={onSeek}
              />
              <div class="dap-time-row">
                <span>{formatDuration(player.currentTime)}</span>
                <span>{formatDuration(player.duration || cur.duration)}</span>
              </div>
            </div>

            <!-- Physical Round Extruded/Inset Transport Controls -->
            <div class="dap-controls">
              <button
                type="button"
                class="tactile-round tactile-round--sm"
                class:tactile-round--active={player.shuffle}
                aria-label="Acak antrean"
                aria-pressed={player.shuffle}
                onclick={toggleShuffle}
              >
                <Icon name="shuffle" size={18} />
              </button>
              <button
                type="button"
                class="tactile-round"
                aria-label="Lagu sebelumnya"
                onclick={() => void prevTrack()}
              >
                <Icon name="skip_previous" size={22} />
              </button>
              <button
                type="button"
                class="tactile-round tactile-round--play"
                aria-label={player.playing ? 'Jeda' : 'Putar'}
                onclick={() => void togglePlay()}
              >
                <Icon name={player.playing ? 'pause' : 'play'} size={28} />
              </button>
              <button
                type="button"
                class="tactile-round"
                aria-label="Lagu berikutnya"
                onclick={() => void nextTrack()}
              >
                <Icon name="skip_next" size={22} />
              </button>
              <button
                type="button"
                class="tactile-round tactile-round--sm"
                class:tactile-round--active={player.repeat !== 'off'}
                aria-label={`Mode ulang: ${player.repeat}`}
                onclick={cycleRepeat}
              >
                <Icon name={player.repeat === 'one' ? 'repeat_one' : 'repeat'} size={18} />
              </button>
            </div>

            <div class="dap-utility-row">
              <div class="dap-utility-actions">
                <button
                  type="button"
                  class="tactile-icon-btn"
                  class:tactile-icon-btn--active={cur.favorite}
                  aria-label="Favorit"
                  aria-pressed={cur.favorite}
                  onclick={() => void toggleTrackFavorite(cur)}
                >
                  <Icon name={cur.favorite ? 'favorite' : 'favorite_border'} size={18} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn"
                  class:tactile-icon-btn--vault={cached}
                  aria-label={cached ? 'Hapus cache offline' : 'Simpan offline'}
                  aria-pressed={cached}
                  onclick={() => void handleOfflineToggle()}
                >
                  <Icon name={cached ? 'offline_pin' : 'download'} size={18} />
                </button>
                <button
                  type="button"
                  class="dap-utility-btn"
                  class:dap-utility-btn--active={player.lyricsOpen}
                  aria-label="Tampilkan lirik"
                  aria-pressed={player.lyricsOpen}
                  onclick={() => (player.lyricsOpen = !player.lyricsOpen)}
                >
                  <Icon name="lyrics" size={16} />
                  <span>Lirik</span>
                </button>
                <button
                  type="button"
                  class="dap-utility-btn"
                  class:dap-utility-btn--active={player.queueOpen}
                  aria-label="Tampilkan antrean"
                  aria-pressed={player.queueOpen}
                  onclick={() => (player.queueOpen = !player.queueOpen)}
                >
                  <Icon name="queue_music" size={16} />
                  <span>Antrean{#if player.queue.length > 0} ({player.queue.length}){/if}</span>
                </button>
              </div>

              <div class="dap-utility-volume">
                <button
                  type="button"
                  class="tactile-icon-btn"
                  aria-label={player.muted ? 'Nyalakan suara' : 'Bisukan suara'}
                  onclick={toggleMute}
                >
                  <Icon name={player.muted || player.volume === 0 ? 'volume_off' : 'volume_up'} size={17} />
                </button>
                <input
                  type="range"
                  class="dap-groove"
                  aria-label="Volume"
                  aria-valuetext={`${Math.round(effectiveVol * 100)} persen`}
                  min={0}
                  max={1}
                  step={0.02}
                  value={effectiveVol}
                  style={`--attr-min:0;--attr-max:1;--control-value:${effectiveVol};`}
                  oninput={onVol}
                />
                <span class="dap-vol-pct">{Math.round(effectiveVol * 100)}%</span>
              </div>
            </div>
          </div>
        </div>
      </section>
    {/if}
  </div>
</AppShell>
