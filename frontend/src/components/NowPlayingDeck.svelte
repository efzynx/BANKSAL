<script lang="ts">
  import Icon from './Icon.svelte';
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
  import { themeState, toggleTheme } from '../lib/theme.svelte';
  import { showToast } from '../lib/toast.svelte';

  interface Props {
    onClose: () => void;
  }

  let { onClose }: Props = $props();

  type ArtViewMode = 'disc' | 'sleeve';
  const ART_MODE_KEY = 'banksal_now_art_view';
  const menuId = $props.id();

  function loadInitialArtView(): { mode: ArtViewMode; explicit: boolean } {
    if (typeof window === 'undefined') return { mode: 'disc', explicit: false };
    try {
      const saved = window.localStorage.getItem(ART_MODE_KEY);
      if (saved === 'sleeve' || saved === 'disc') {
        return { mode: saved, explicit: true };
      }
    } catch {
      // Abaikan jika localStorage tidak tersedia.
    }
    return { mode: 'disc', explicit: false };
  }

  const initialArt = loadInitialArtView();
  let artView = $state<ArtViewMode>(initialArt.mode);
  let artExplicit = $state(initialArt.explicit);
  let wheelMode = $state<'transport' | 'utility'>('transport');
  let fallbackMenuOpen = $state(false);
  let menuPopoverEl: HTMLElement | undefined = $state();

  $effect(() => {
    if (!player.nowOpen) {
      wheelMode = 'transport';
    }
  });

  function toggleWheelMode() {
    wheelMode = wheelMode === 'utility' ? 'transport' : 'utility';
  }

  function openLyricsFromDeck() {
    const next = !player.lyricsOpen;
    player.queueOpen = false;
    player.lyricsOpen = next;
  }

  function openQueueFromDeck() {
    const next = !player.queueOpen;
    player.lyricsOpen = false;
    player.queueOpen = next;
  }

  function setArtView(mode: ArtViewMode) {
    artView = mode;
    artExplicit = true;
    if (typeof window !== 'undefined') {
      try {
        window.localStorage.setItem(ART_MODE_KEY, mode);
      } catch {
        // Abaikan jika penyimpanan dibatasi.
      }
    }
  }

  function handleMenuButtonClick() {
    if (typeof HTMLElement === 'undefined' || !Object.hasOwn(HTMLElement.prototype, 'popover')) {
      fallbackMenuOpen = !fallbackMenuOpen;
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

  function handleBrowseLibrary() {
    if (menuPopoverEl && typeof menuPopoverEl.hidePopover === 'function') {
      try {
        menuPopoverEl.hidePopover();
      } catch {
        // Abaikan jika sudah tertutup.
      }
    }
    fallbackMenuOpen = false;
    onClose();
    navigate('/player');
  }

  let popoverTriggerAttrs = $derived<Record<string, unknown>>(
    typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover')
      ? { popovertarget: menuId }
      : {},
  );
  let popoverSurfaceAttrs = $derived<Record<string, unknown>>(
    typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover')
      ? { popover: 'auto' }
      : {},
  );
</script>

<div class="now-stage">
  {#if coverSrc}
    <div class="now-aura" aria-hidden="true">
      <img class="now-aura__img" src={coverSrc} alt="" />
    </div>
  {:else}
    <div class="now-aura now-aura--ambient" aria-hidden="true"></div>
  {/if}

  <!-- Overlay Header Bar (menggantikan sidebar & topbar saat Main Player terbuka) -->
  <header class="now-topbar">
    <button
      type="button"
      class="now-topbar__btn"
      aria-label="Tutup pemutar"
      onclick={onClose}
    >
      <Icon name="chevron_left" size={22} />
    </button>

    <div class="now-topbar__context">
      <span class="now-topbar__album">{cur?.album || 'NOW PLAYING'}</span>
      {#if cur}
        <span class="now-topbar__badges">
          <span class="spec-pill" class:spec-pill--vault={cur.scope === 'personal'}>
            {cur.scope === 'personal' ? 'VAULT PRIBADI' : 'KATALOG GLOBAL'}
          </span>
          {#if player.fromOfflineCache}
            <span class="spec-pill spec-pill--offline">OFFLINE</span>
          {/if}
        </span>
      {/if}
    </div>

    <div class="now-topbar__menu-wrap">
      <button
        type="button"
        class="now-topbar__btn"
        aria-label="Opsi pemutar"
        onclick={handleMenuButtonClick}
        {...popoverTriggerAttrs}
      >
        <Icon name="more_vert" size={20} />
      </button>

      <div
        bind:this={menuPopoverEl}
        id={menuId}
        class="now-menu-popover"
        class:now-menu-popover--fallback-open={fallbackMenuOpen}
        {...popoverSurfaceAttrs}
      >
        {#if cur}
          <div class="now-menu-popover__specs">
            <span class="t-label-sm muted">Sinyal Audio</span>
            <strong>{formatAudioSpecs(cur)}</strong>
            {#if cur.size_bytes > 0}
              <span class="t-label-sm muted">{formatBytes(cur.size_bytes)}</span>
            {/if}
          </div>
        {/if}

        <button type="button" class="now-menu-popover__item" onclick={toggleTheme}>
          <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={16} />
          <span>{themeState.resolved === 'dark' ? 'Tema Terang Retro Sage' : 'Tema Gelap Hi-Fi'}</span>
        </button>

        <button type="button" class="now-menu-popover__item" onclick={handleBrowseLibrary}>
          <Icon name="library_music" size={16} />
          <span>Jelajah Pustaka</span>
        </button>
      </div>
    </div>
  </header>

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
        Pilih album atau track lossless dari Pustaka untuk menghidupkan deck pemutar Hi-Fi.
      </p>
      <div class="form-actions" style="justify-content:center;">
        <button type="button" class="btn btn--primary" onclick={handleBrowseLibrary}>
          <Icon name="library_music" size={16} />
          <span>Jelajah Pustaka</span>
        </button>
      </div>
    </section>
  {:else}
    <section
      class="dap-chassis"
      aria-label="Deck Now Playing"
      data-art-explicit={artExplicit ? artView : 'auto'}
    >
      <!-- Zona 1: Turntable & Album Artwork Bay (Desktop Turntable / Mobile Recessed Squircle Cover) -->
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

      <!-- Zona 2 & 3: Layar Informasi + Konsol Transport & Click-Wheel Mobile -->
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

          <!-- Transport Controls & Center Hub Toggle (Mobile Click-Wheel <-> Desktop Console) -->
          <div class="dap-controls-surface" data-wheel-mode={wheelMode}>
            <div class="dap-controls">
              <button
                type="button"
                class="tactile-round tactile-round--sm wheel-transport wheel-shuffle"
                class:tactile-round--active={player.shuffle}
                aria-label="Acak antrean"
                aria-pressed={player.shuffle}
                onclick={toggleShuffle}
              >
                <Icon name="shuffle" size={18} />
              </button>
              <button
                type="button"
                class="tactile-round wheel-transport wheel-prev"
                aria-label="Lagu sebelumnya"
                onclick={() => void prevTrack()}
              >
                <Icon name="skip_previous" size={22} />
              </button>
              <button
                type="button"
                class="click-wheel__hub"
                aria-label={wheelMode === 'utility' ? 'Kembali ke kontrol putar' : 'Buka menu aksi cepat'}
                aria-pressed={wheelMode === 'utility'}
                onclick={toggleWheelMode}
              >
                <span class="click-wheel__hub-core" aria-hidden="true">
                  {#if wheelMode === 'utility'}
                    <Icon name="chevron_left" size={16} />
                  {/if}
                </span>
              </button>
              <button
                type="button"
                class="tactile-round tactile-round--play wheel-transport wheel-play"
                aria-label={player.playing ? 'Jeda' : 'Putar'}
                onclick={() => void togglePlay()}
              >
                <Icon name={player.playing ? 'pause' : 'play'} size={28} />
              </button>
              <button
                type="button"
                class="tactile-round wheel-transport wheel-next"
                aria-label="Lagu berikutnya"
                onclick={() => void nextTrack()}
              >
                <Icon name="skip_next" size={22} />
              </button>
            </div>

            <div class="dap-utility-row">
              <div class="dap-utility-actions">
                <button
                  type="button"
                  class="tactile-icon-btn wheel-util wheel-util--fav"
                  class:tactile-icon-btn--active={cur.favorite}
                  aria-label="Favorit"
                  aria-pressed={cur.favorite}
                  onclick={() => void toggleTrackFavorite(cur)}
                >
                  <Icon name={cur.favorite ? 'favorite' : 'favorite_border'} size={18} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn wheel-util wheel-util--offline"
                  class:tactile-icon-btn--vault={cached}
                  aria-label={cached ? 'Hapus cache offline' : 'Simpan offline'}
                  aria-pressed={cached}
                  onclick={() => void handleOfflineToggle()}
                >
                  <Icon name={cached ? 'offline_pin' : 'download'} size={18} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn wheel-util wheel-util--repeat"
                  class:tactile-icon-btn--active={player.repeat !== 'off'}
                  aria-label={`Mode ulang: ${player.repeat}`}
                  aria-pressed={player.repeat !== 'off'}
                  onclick={cycleRepeat}
                >
                  <Icon name={player.repeat === 'one' ? 'repeat_one' : 'repeat'} size={18} />
                </button>
                <button
                  type="button"
                  class="dap-utility-btn wheel-util wheel-util--lyrics"
                  class:dap-utility-btn--active={player.lyricsOpen}
                  aria-label="Tampilkan lirik"
                  aria-pressed={player.lyricsOpen}
                  onclick={openLyricsFromDeck}
                >
                  <Icon name="lyrics" size={16} />
                  <span class="wheel-util-label">Lirik</span>
                </button>
                <button
                  type="button"
                  class="dap-utility-btn wheel-util wheel-util--queue"
                  class:dap-utility-btn--active={player.queueOpen}
                  aria-label="Tampilkan antrean"
                  aria-pressed={player.queueOpen}
                  onclick={openQueueFromDeck}
                >
                  <Icon name="queue_music" size={16} />
                  <span class="wheel-util-label">Antrean{#if player.queue.length > 0} ({player.queue.length}){/if}</span>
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
      </div>
    </section>
  {/if}
</div>
