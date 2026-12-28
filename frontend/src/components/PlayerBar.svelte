<script lang="ts">
  import Icon from './Icon.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { formatDuration } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';
  import {
    player,
    togglePlay,
    nextTrack,
    prevTrack,
    seekTo,
    toggleTrackFavorite,
    openNowPlaying,
  } from '../lib/player.svelte';

  let cur = $derived(player.current);
  let coverSrc = $derived(cur?.cover_url ? apiAssetUrl(cur.cover_url) : '');

  function handleSeek(ev: Event) {
    const target = ev.currentTarget as HTMLInputElement;
    seekTo(Number(target.value));
  }
</script>

{#if cur}
  <aside class="capsule-bar" aria-label={tr('Active player', 'Pemutar aktif')}>
    <button
      type="button"
      class="capsule-track"
      title={tr('Open full player', 'Buka pemutar penuh')}
      aria-label={tr(`Open full player: ${cur.title}`, `Buka pemutar utama: ${cur.title}`)}
      onclick={openNowPlaying}
    >
      <span class="capsule-track__disc" class:capsule-track__disc--playing={player.playing}>
        {#if coverSrc}
          <img src={coverSrc} alt={tr(`Cover ${cur.album || cur.title}`, `Sampul ${cur.album || cur.title}`)} />
        {:else}
          <Icon name="album" size={20} />
        {/if}
      </span>
      <span class="capsule-track__meta">
        <span class="capsule-track__title">{cur.title}</span>
        <span class="capsule-track__sub">
          {cur.artist}{player.fromOfflineCache ? ' · Offline' : ''}
        </span>
      </span>
    </button>

    <div class="capsule-transport">
      <button
        type="button"
        class="tactile-round tactile-round--sm capsule-transport__skip"
        aria-label={tr('Previous track', 'Lagu sebelumnya')}
        onclick={() => void prevTrack()}
      >
        <Icon name="skip_previous" size={18} />
      </button>
      <button
        type="button"
        class="tactile-round tactile-round--play"
        style="width:44px;height:44px;"
        aria-label={player.playing ? tr('Pause', 'Jeda') : tr('Play', 'Putar')}
        onclick={() => void togglePlay()}
      >
        <Icon name={player.playing ? 'pause' : 'play'} size={20} />
      </button>
      <button
        type="button"
        class="tactile-round tactile-round--sm capsule-transport__skip"
        aria-label={tr('Next track', 'Lagu berikutnya')}
        onclick={() => void nextTrack()}
      >
        <Icon name="skip_next" size={18} />
      </button>
    </div>

    <div class="capsule-right">
      <div class="capsule-seek">
        <span class="capsule-seek__time">{formatDuration(player.currentTime)}</span>
        <input
          type="range"
          class="dap-groove"
          aria-label={tr('Playback position', 'Posisi putar')}
          aria-valuetext={`${formatDuration(player.currentTime)} / ${formatDuration(player.duration || cur.duration)}`}
          min={0}
          max={Math.max(1, player.duration || cur.duration || 1)}
          step={0.5}
          value={player.currentTime}
          style={`--attr-min:0;--attr-max:${Math.max(1, player.duration || cur.duration || 1)};--control-value:${player.currentTime};`}
          oninput={handleSeek}
        />
        <span class="capsule-seek__time">{formatDuration(player.duration || cur.duration)}</span>
      </div>

      <button
        type="button"
        class="tactile-icon-btn"
        class:tactile-icon-btn--active={cur.favorite}
        aria-label={cur.favorite ? tr('Remove from favorites', 'Hapus dari favorit') : tr('Add to favorites', 'Tambah ke favorit')}
        onclick={() => void toggleTrackFavorite(cur)}
      >
        <Icon name={cur.favorite ? 'favorite' : 'favorite_border'} size={18} />
      </button>
      <button
        type="button"
        class="tactile-icon-btn capsule-right__extra"
        class:tactile-icon-btn--active={player.lyricsOpen}
        aria-label={tr('Toggle synchronized lyrics', 'Buka lirik sinkron')}
        onclick={() => (player.lyricsOpen = !player.lyricsOpen)}
      >
        <Icon name="lyrics" size={18} />
      </button>
      <button
        type="button"
        class="tactile-icon-btn capsule-right__extra"
        class:tactile-icon-btn--active={player.queueOpen}
        aria-label={tr('Toggle playback queue', 'Buka antrean putar')}
        onclick={() => (player.queueOpen = !player.queueOpen)}
      >
        <Icon name="queue_music" size={18} />
      </button>
    </div>
  </aside>
{/if}
