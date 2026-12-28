<script lang="ts">
  import Icon from './Icon.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { formatAudioSpecs, formatBytes, formatDuration } from '../lib/format';
  import {
    player,
    activeLyricLineIndex,
    togglePlay,
    playTrack,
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
  import { themeState, toggleTheme, toggleDepthAura } from '../lib/theme.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    onClose: () => void;
  }

  let { onClose }: Props = $props();

  type DesktopTab = 'queue' | 'lyrics';
  const menuId = $props.id();

  let wheelMode = $state<'transport' | 'utility'>('transport');
  let desktopTab = $state<DesktopTab>('queue');
  let fallbackMenuOpen = $state(false);
  let menuPopoverEl: HTMLElement | undefined = $state();
  let desktopLyricsEl: HTMLDivElement | undefined = $state();
  let arcScrubbing = false;

  $effect(() => {
    if (!player.nowOpen) {
      wheelMode = 'transport';
      fallbackMenuOpen = false;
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

  function handleMenuButtonClick() {
    if (typeof HTMLElement === 'undefined' || !Object.hasOwn(HTMLElement.prototype, 'popover')) {
      fallbackMenuOpen = !fallbackMenuOpen;
    }
  }

  let cur = $derived(player.current);
  let coverSrc = $derived(cur?.cover_url ? apiAssetUrl(cur.cover_url) : '');
  let cached = $derived(cur ? isTrackOffline(cur.id) : false);
  let seekMax = $derived(Math.max(1, player.duration || cur?.duration || 1));
  let progressRatio = $derived(Math.min(1, Math.max(0, player.currentTime / seekMax)));
  let effectiveVol = $derived(player.muted ? 0 : player.volume);
  let activeLyricIdx = $derived(activeLyricLineIndex());

  let plainLines = $derived(
    !player.lyricsSynced && player.lyricsText
      ? player.lyricsText.split('\n').map((l) => l.trim()).filter(Boolean)
      : [],
  );

  // Koordinat arc progress radial untuk Turntable desktop (-78° ke +78°, R=328 di viewBox 680x680)
  let arcKnob = $derived.by(() => {
    const rad = ((-78 + 156 * progressRatio) * Math.PI) / 180;
    return {
      x: 340 + 328 * Math.cos(rad),
      y: 340 + 328 * Math.sin(rad),
    };
  });

  $effect(() => {
    if (desktopTab !== 'lyrics' || activeLyricIdx < 0 || !desktopLyricsEl) return;
    const node = desktopLyricsEl.querySelector<HTMLElement>(`[data-dlyric-idx="${activeLyricIdx}"]`);
    if (node && typeof node.scrollIntoView === 'function') {
      node.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  });

  function onSeek(ev: Event) {
    seekTo(Number((ev.currentTarget as HTMLInputElement).value));
  }

  function onVol(ev: Event) {
    setVolume(Number((ev.currentTarget as HTMLInputElement).value));
  }

  function seekFromArcEvent(ev: PointerEvent, svgEl: SVGSVGElement) {
    const rect = svgEl.getBoundingClientRect();
    if (!rect.width || !rect.height) return;
    const cx = rect.left + rect.width / 2;
    const cy = rect.top + rect.height / 2;
    const deg = (Math.atan2(ev.clientY - cy, ev.clientX - cx) * 180) / Math.PI;
    const clamped = Math.max(-78, Math.min(78, deg));
    const ratio = (clamped + 78) / 156;
    seekTo(ratio * seekMax);
  }

  function onArcPointerDown(ev: PointerEvent) {
    const svg = ev.currentTarget as SVGSVGElement;
    arcScrubbing = true;
    if (typeof svg.setPointerCapture === 'function') {
      try {
        svg.setPointerCapture(ev.pointerId);
      } catch {
        // Abaikan jika browser tidak mengizinkan pointer capture.
      }
    }
    seekFromArcEvent(ev, svg);
  }

  function onArcPointerMove(ev: PointerEvent) {
    if (!arcScrubbing) return;
    seekFromArcEvent(ev, ev.currentTarget as SVGSVGElement);
  }

  function onArcPointerUp() {
    arcScrubbing = false;
  }

  async function handleOfflineToggle() {
    if (!cur) return;
    if (cached) {
      await removeTrackOffline(cur.id);
      showToast(tr('Removed from offline cache.', 'Dihapus dari cache offline.'), 'info');
    } else {
      try {
        await saveTrackOffline(cur);
        showToast(tr('Track saved for offline playback.', 'Track disimpan untuk putar offline.'), 'success');
      } catch (err) {
        showToast(err instanceof Error ? err.message : tr('Failed to save offline.', 'Gagal menyimpan offline.'), 'error');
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
    navigate('/app/player');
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

  let trackPosStr = $derived(
    player.queueIndex >= 0 ? `${String(player.queueIndex + 1).padStart(2, '0')}.` : '01.',
  );
</script>

<div class="now-stage">
  {#if themeState.depthAura}
    {#if coverSrc}
      <div class="now-aura" aria-hidden="true">
        <img class="now-aura__img" src={coverSrc} alt="" />
      </div>
    {:else}
      <div class="now-aura now-aura--ambient" aria-hidden="true"></div>
    {/if}
  {/if}

  {#if !cur}
    <header class="now-topbar">
      <button
        type="button"
        class="now-topbar__btn"
        aria-label={tr('Close player', 'Tutup pemutar')}
        onclick={onClose}
      >
        <span class="now-topbar__back-circle">
          <Icon name="chevron_left" size={20} />
        </span>
        <span class="now-topbar__back-text">{tr('Library', 'Pustaka')}</span>
      </button>
      <span></span>
      <span></span>
    </header>

    <section class="card now-empty">
      <div class="dap-disc-well now-empty__well">
        <div class="dap-disc">
          <div class="album-card__fallback"><Icon name="album" size={48} /></div>
          <span class="dap-disc__spindle" aria-hidden="true"></span>
        </div>
      </div>
      <h1 class="t-headline-md">{tr('Nothing playing yet', 'Belum ada lagu diputar')}</h1>
      <p class="t-body-md muted">{tr('Select an album or track from your Library to begin listening.', 'Pilih album atau lagu dari Pustaka untuk mulai memutar.')}</p>
      <div class="form-actions" style="justify-content:center;">
        <button type="button" class="btn btn--primary" onclick={handleBrowseLibrary}>
          <Icon name="library_music" size={16} />
          <span>{tr('Browse Library', 'Jelajah Pustaka')}</span>
        </button>
      </div>
    </section>
  {:else}
    <section
      class="dap-chassis"
      aria-label={tr('Now Playing Deck', 'Deck Now Playing')}
    >
      <!-- Mobile Topbar / Desktop Stage Topbar -->
      <header class="now-topbar">
        <button
          type="button"
          class="now-topbar__btn"
          aria-label={tr('Close player', 'Tutup pemutar')}
          onclick={onClose}
        >
          <span class="now-topbar__back-circle">
            <Icon name="chevron_left" size={20} />
          </span>
          <span class="now-topbar__back-text">{tr('Library', 'Pustaka')}</span>
        </button>

        <div class="now-topbar__context">
          <span class="now-topbar__album">{cur.artist} · {cur.album || 'Single'}</span>
        </div>

        <div class="now-topbar__right">
          <button
            type="button"
            class="now-topbar__theme-btn"
            onclick={toggleTheme}
          >
            <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={14} />
            <span>{themeState.resolved === 'dark' ? 'Retro Sage' : 'Hi-Fi Dark'}</span>
          </button>

          <div class="now-topbar__menu-wrap">
            <button
              type="button"
              class="now-topbar__btn now-topbar__btn--icon-only"
              aria-label={tr('Player options', 'Opsi pemutar')}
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
              <div class="now-menu-popover__specs">
                <span class="t-label-sm muted">
                  {cur.scope === 'personal' ? tr('Personal Vault', 'Vault Pribadi') : tr('Global Catalog', 'Katalog Global')}
                  {#if player.fromOfflineCache} · Offline{/if}
                </span>
                <strong>{formatAudioSpecs(cur)}</strong>
                {#if cur.size_bytes > 0}
                  <span class="t-label-sm muted">{formatBytes(cur.size_bytes)}</span>
                {/if}
              </div>

              <button type="button" class="now-menu-popover__item" onclick={toggleTheme}>
                <Icon name={themeState.resolved === 'dark' ? 'light_mode' : 'dark_mode'} size={16} />
                <span>{themeState.resolved === 'dark' ? 'Retro Sage' : 'Hi-Fi Dark'}</span>
              </button>

              <button
                type="button"
                class="now-menu-popover__item"
                aria-pressed={themeState.depthAura}
                onclick={toggleDepthAura}
              >
                <Icon name="album" size={16} />
                <span>{tr('Depth aura', 'Latar kedalaman')}</span>
                <span class="now-menu-popover__status">{themeState.depthAura ? tr('On', 'Aktif') : tr('Off', 'Mati')}</span>
              </button>

              <button type="button" class="now-menu-popover__item" onclick={handleBrowseLibrary}>
                <Icon name="library_music" size={16} />
                <span>{tr('Browse Library', 'Jelajah Pustaka')}</span>
              </button>
            </div>
          </div>
        </div>
      </header>

      <!-- Kolom Kiri Desktop: Half-bleed Turntable Platter / Mobile: Squircle Cover -->
      <div class="dap-bay">
        <div class="turntable-stage">
          <div class="dap-disc-well">
            <div class="dap-disc" class:dap-disc--playing={player.playing}>
              {#if coverSrc}
                <img src={coverSrc} alt={tr(`Cover ${cur.album || cur.title}`, `Sampul ${cur.album || cur.title}`)} />
              {:else}
                <div class="album-card__fallback">
                  <Icon name="album" size={64} />
                </div>
              {/if}
              <span class="dap-disc__grooves" aria-hidden="true"></span>
              <span class="dap-disc__spindle" aria-hidden="true"></span>
            </div>

            <div class="dap-sleeve">
              {#if coverSrc}
                <img src={coverSrc} alt={tr(`Cover ${cur.album || cur.title}`, `Sampul ${cur.album || cur.title}`)} />
              {:else}
                <div class="album-card__fallback">
                  <Icon name="album" size={64} />
                </div>
              {/if}
            </div>
          </div>

          <!-- Tonearm logam di desktop -->
          <div
            class="turntable-tonearm"
            class:turntable-tonearm--engaged={player.playing}
            aria-hidden="true"
          >
            <div class="turntable-tonearm__pivot"></div>
            <svg viewBox="0 0 80 260" fill="none" class="turntable-tonearm__wand">
              <path
                d="M 24 24 L 34 176 L 60 232"
                stroke="currentColor"
                stroke-width="5.5"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
            <div class="turntable-tonearm__headshell"></div>
          </div>

          <!-- Radial Arc Progress interaktif di tepi luar vinyl (Desktop) -->
          <svg
            class="turntable-arc-svg"
            viewBox="0 0 680 680"
            aria-hidden="true"
            onpointerdown={onArcPointerDown}
            onpointermove={onArcPointerMove}
            onpointerup={onArcPointerUp}
            onpointercancel={onArcPointerUp}
          >
            <path
              class="turntable-arc-track"
              d="M 408.2 19.2 A 328 328 0 0 1 408.2 660.8"
              fill="none"
              pathLength="1000"
            />
            <path
              class="turntable-arc-fill"
              d="M 408.2 19.2 A 328 328 0 0 1 408.2 660.8"
              fill="none"
              pathLength="1000"
              stroke-dasharray="1000"
              stroke-dashoffset={1000 * (1 - progressRatio)}
            />
            <circle
              class="turntable-arc-knob"
              cx={arcKnob.x}
              cy={arcKnob.y}
              r="7.5"
            />
          </svg>
        </div>

        <!-- Slider Volume Vertikal di Samping Kanan Vinyl (Desktop W02) -->
        <div class="dap-utility-volume">
          <div class="turntable-vol-slot">
            <input
              type="range"
              class="dap-groove dap-groove--vol"
              aria-label="Volume"
              aria-valuetext={tr(`${Math.round(effectiveVol * 100)} percent`, `${Math.round(effectiveVol * 100)} persen`)}
              min={0}
              max={1}
              step={0.02}
              value={effectiveVol}
              style={`--attr-min:0;--attr-max:1;--control-value:${effectiveVol};`}
              oninput={onVol}
            />
          </div>
          <button
            type="button"
            class="tactile-icon-btn"
            aria-label={player.muted ? tr('Unmute audio', 'Nyalakan suara') : tr('Mute audio', 'Bisukan suara')}
            onclick={toggleMute}
          >
            <Icon name={player.muted || player.volume === 0 ? 'volume_off' : 'volume_up'} size={17} />
          </button>
          <span class="dap-vol-pct">{Math.round(effectiveVol * 100)}%</span>
        </div>
      </div>

      <!-- Kolom Kanan Desktop: Artis Monumental + Info Ringkas + Tab ANTREAN / LIRIK + Mobile Click-Wheel -->
      <div class="dap-console-col">
        <div class="dap-display">
          <div class="turntable-artist" aria-hidden="true">{cur.artist}</div>
          <div class="dap-track-info">
            <h1 class="dap-track-info__title">{cur.title}</h1>
            <p class="dap-track-info__artist">{cur.artist}</p>
            <p class="dap-track-info__meta-line">
              {cur.album || 'Single'} · {formatAudioSpecs(cur)}
            </p>
          </div>
          {#if player.error}
            <p class="t-label-sm dap-error">{player.error}</p>
          {/if}
        </div>

        <!-- Inline Queue / Synced Lyrics Tabs (Desktop) -->
        <div class="turntable-tabs-panel">
          <div class="turntable-tabs" role="tablist" aria-label={tr('Playback panel', 'Panel putar')}>
            <button
              type="button"
              role="tab"
              class="turntable-tab"
              aria-selected={desktopTab === 'queue'}
              onclick={() => (desktopTab = 'queue')}
            >
              {tr('QUEUE', 'ANTREAN')}{#if player.queue.length > 0} ({player.queue.length}){/if}
            </button>
            <button
              type="button"
              role="tab"
              class="turntable-tab"
              aria-selected={desktopTab === 'lyrics'}
              onclick={() => (desktopTab = 'lyrics')}
            >
              {tr('LYRICS', 'LIRIK')}
            </button>
          </div>

          <div class="turntable-tab-body">
            {#if desktopTab === 'queue'}
              {#if player.queue.length === 0}
                <p class="muted t-body-md">{tr('Your queue is empty.', 'Belum ada lagu di antrean.')}</p>
              {:else}
                <div class="turntable-queue-list">
                  {#each player.queue as item, idx (`${item.id}-${idx}`)}
                    {@const isCur = idx === player.queueIndex}
                    <button
                      type="button"
                      class="track-row track-row--numbered turntable-queue-row"
                      class:track-row--active={isCur}
                      onclick={() => void playTrack(item, player.queue)}
                    >
                      <span class="album-track-num">
                        {#if isCur && player.playing}
                          <Icon name="pause" size={14} />
                        {:else}
                          {idx + 1}.
                        {/if}
                      </span>
                      <span class="track-row__cover">
                        {#if item.cover_url}
                          <img src={apiAssetUrl(item.cover_url)} alt="" loading="lazy" />
                        {:else}
                          <Icon name="music_note" size={16} />
                        {/if}
                      </span>
                      <span class="track-row__meta">
                        <span class="track-row__title">{item.title}</span>
                        <span class="track-row__sub">{item.album || item.artist}</span>
                      </span>
                      <span class="track-row__dur">{formatDuration(item.duration)}</span>
                    </button>
                  {/each}
                </div>
              {/if}
            {:else}
              <div class="turntable-lyrics-list" bind:this={desktopLyricsEl}>
                {#if player.lyricsLoading}
                  <p class="muted t-body-md">{tr('Loading lyrics...', 'Memuat lirik...')}</p>
                {:else if player.lyricsSynced && player.lyricsLines.length > 0}
                  {#each player.lyricsLines as line, idx (`${line.time_ms}-${idx}`)}
                    <button
                      type="button"
                      class="lyric-line turntable-lyric-line"
                      class:lyric-line--active={idx === activeLyricIdx}
                      data-dlyric-idx={idx}
                      onclick={() => seekTo(line.time_ms / 1000)}
                    >
                      <span class="turntable-lyric-line__ts">{formatDuration(line.time_ms / 1000)}</span>
                      <span>{line.text || '···'}</span>
                    </button>
                  {/each}
                {:else if plainLines.length > 0}
                  {#each plainLines as line, idx (idx)}
                    <p class="lyric-line lyric-line--plain">{line}</p>
                  {/each}
                {:else}
                  <p class="muted t-body-md">{tr('No lyrics available for this track.', 'Lirik belum tersedia untuk lagu ini.')}</p>
                {/if}
              </div>
            {/if}
          </div>
        </div>
      </div>

      <!-- Bawah Desktop (Bottom Transport Bar) / Bawah Mobile (Seek + Click-Wheel) -->
      <div class="dap-deck">
          <div class="dap-bottom-meta">
            <span class="dap-bottom-meta__num">{trackPosStr}</span>
            <span class="dap-bottom-meta__thumb">
              {#if coverSrc}
                <img src={coverSrc} alt="" />
              {:else}
                <Icon name="music_note" size={16} />
              {/if}
            </span>
            <span class="dap-bottom-meta__text">
              <strong>{cur.title}</strong>
              <span>{cur.artist}{cur.album ? ` · ${cur.album}` : ''}</span>
            </span>
          </div>

          <div class="dap-groove-wrap">
            <input
              type="range"
              class="dap-groove"
              aria-label={tr('Track position', 'Posisi lagu')}
              aria-valuetext={`${formatDuration(player.currentTime)} / ${formatDuration(player.duration || cur.duration)}`}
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

          <div class="dap-controls-surface" data-wheel-mode={wheelMode}>
            <div class="dap-controls">
              <button
                type="button"
                class="tactile-round tactile-round--sm wheel-transport wheel-shuffle"
                class:tactile-round--active={player.shuffle}
                aria-label={tr('Shuffle queue', 'Acak antrean')}
                aria-pressed={player.shuffle}
                onclick={toggleShuffle}
              >
                <Icon name="shuffle" size={18} />
              </button>
              <button
                type="button"
                class="tactile-round wheel-transport wheel-prev"
                aria-label={tr('Previous track', 'Lagu sebelumnya')}
                onclick={() => void prevTrack()}
              >
                <Icon name="skip_previous" size={22} />
              </button>
              <button
                type="button"
                class="click-wheel__hub"
                aria-label={wheelMode === 'utility' ? tr('Back to playback controls', 'Kembali ke kontrol putar') : tr('Open quick actions', 'Buka menu aksi cepat')}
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
                aria-label={player.playing ? tr('Pause', 'Jeda') : tr('Play', 'Putar')}
                onclick={() => void togglePlay()}
              >
                <Icon name={player.playing ? 'pause' : 'play'} size={26} />
              </button>
              <button
                type="button"
                class="tactile-round wheel-transport wheel-next"
                aria-label={tr('Next track', 'Lagu berikutnya')}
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
                  aria-label={tr('Favorite', 'Favorit')}
                  aria-pressed={cur.favorite}
                  onclick={() => void toggleTrackFavorite(cur)}
                >
                  <Icon name={cur.favorite ? 'favorite' : 'favorite_border'} size={18} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn wheel-util wheel-util--offline"
                  class:tactile-icon-btn--vault={cached}
                  aria-label={cached ? tr('Remove offline copy', 'Hapus cache offline') : tr('Save offline', 'Simpan offline')}
                  aria-pressed={cached}
                  onclick={() => void handleOfflineToggle()}
                >
                  <Icon name={cached ? 'offline_pin' : 'download'} size={18} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn wheel-util wheel-util--repeat"
                  class:tactile-icon-btn--active={player.repeat !== 'off'}
                  aria-label={tr(`Repeat mode: ${player.repeat}`, `Mode ulang: ${player.repeat}`)}
                  aria-pressed={player.repeat !== 'off'}
                  onclick={cycleRepeat}
                >
                  <Icon name={player.repeat === 'one' ? 'repeat_one' : 'repeat'} size={18} />
                </button>
                <button
                  type="button"
                  class="dap-utility-btn wheel-util wheel-util--lyrics"
                  class:dap-utility-btn--active={player.lyricsOpen}
                  aria-label={tr('Show lyrics', 'Tampilkan lirik')}
                  aria-pressed={player.lyricsOpen}
                  onclick={openLyricsFromDeck}
                >
                  <Icon name="lyrics" size={16} />
                  <span class="wheel-util-label">{tr('Lyrics', 'Lirik')}</span>
                </button>
                <button
                  type="button"
                  class="dap-utility-btn wheel-util wheel-util--queue"
                  class:dap-utility-btn--active={player.queueOpen}
                  aria-label={tr('Show queue', 'Tampilkan antrean')}
                  aria-pressed={player.queueOpen}
                  onclick={openQueueFromDeck}
                >
                  <Icon name="queue_music" size={16} />
                  <span class="wheel-util-label">{tr('Queue', 'Antrean')}{#if player.queue.length > 0} ({player.queue.length}){/if}</span>
                </button>
              </div>
            </div>
          </div>
        </div>
    </section>
  {/if}
</div>
