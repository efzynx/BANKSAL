<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { formatAudioSpecs, formatDuration } from '../lib/format';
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

  let cur = $derived(player.current);
  let coverSrc = $derived(cur?.cover_url ? apiAssetUrl(cur.cover_url) : '');
  let cached = $derived(cur ? isTrackOffline(cur.id) : false);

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
  {#if !cur}
    <section class="card" style="text-align:center;padding:56px 24px;max-width:520px;margin:28px auto;">
      <div class="dap-disc-well" style="width:156px;margin:0 auto 20px;">
        <div class="dap-disc">
          <div class="album-card__fallback"><Icon name="album" size={44} /></div>
          <span class="dap-disc__spindle" aria-hidden="true"></span>
        </div>
      </div>
      <h1 class="t-headline-md">Belum ada lagu diputar</h1>
      <p class="t-body-md muted" style="margin:8px 0 20px;">
        Pilih album atau track lossless dari Pustaka untuk menghidupkan deck pemutar Hi-Fi.
      </p>
      <button type="button" class="btn btn--primary" onclick={() => navigate('/player')}>
        <Icon name="library_music" size={16} />
        <span>Jelajah Pustaka</span>
      </button>
    </section>
  {:else}
    <div class="dap-stage">
      <!-- Hardware DAP Tactile Deck -->
      <section class="dap-chassis" aria-label="Deck Now Playing">
        <div class="dap-header">
          <span class="spec-pill" class:spec-pill--vault={cur.scope === 'personal'}>
            {cur.scope === 'personal' ? 'VAULT PRIBADI' : 'KATALOG GLOBAL'}
          </span>
          {#if player.fromOfflineCache}
            <span class="spec-pill spec-pill--offline">OFFLINE</span>
          {/if}
        </div>

        <!-- Recessed Circular Disc Window -->
        <div class="dap-disc-well">
          <div class="dap-disc" class:dap-disc--playing={player.playing}>
            {#if coverSrc}
              <img src={coverSrc} alt={`Sampul ${cur.album || cur.title}`} />
            {:else}
              <div class="album-card__fallback">
                <Icon name="album" size={56} />
              </div>
            {/if}
            <span class="dap-disc__spindle" aria-hidden="true"></span>
          </div>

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

        <div class="dap-track-info">
          <h1 class="dap-track-info__title">{cur.title}</h1>
          <p class="dap-track-info__artist">
            {cur.artist}{cur.album ? ` · ${cur.album}` : ''}
          </p>
          <p class="dap-track-info__specs">{formatAudioSpecs(cur)}</p>
        </div>

        {#if player.error}
          <p class="t-label-sm" style="color:var(--error);text-align:center;">{player.error}</p>
        {/if}

        <!-- Recessed Progress Groove -->
        <div class="dap-groove-wrap">
          <input
            type="range"
            class="dap-groove"
            aria-label="Posisi lagu"
            min={0}
            max={Math.max(1, player.duration || cur.duration || 1)}
            step={0.25}
            value={player.currentTime}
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
            <Icon name="shuffle" size={17} />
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
            <Icon name={player.repeat === 'one' ? 'repeat_one' : 'repeat'} size={17} />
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
              min={0}
              max={1}
              step={0.02}
              value={player.muted ? 0 : player.volume}
              oninput={onVol}
            />
          </div>
        </div>
      </section>
    </div>
  {/if}
</AppShell>
