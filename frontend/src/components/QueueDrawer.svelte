<script lang="ts">
  import CompanionPlayerSheet from './CompanionPlayerSheet.svelte';
  import Icon from './Icon.svelte';
  import { formatDuration } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';
  import { player, playTrack, removeFromQueue, clearQueue } from '../lib/player.svelte';

  function closeQueue() {
    player.queueOpen = false;
  }

  function switchToLyrics() {
    player.queueOpen = false;
    player.lyricsOpen = true;
  }
</script>

<CompanionPlayerSheet
  open={player.queueOpen}
  ariaLabel={tr('Playback queue', 'Antrean putar')}
  emptyTitle={tr('Play Queue', 'Antrean Putar')}
  switchTarget="lyrics"
  onClose={closeQueue}
  onSwitch={switchToLyrics}
>
  {#snippet headerAction()}
    {#if player.queue.length > 1}
      <button
        type="button"
        class="btn btn--ghost companion-clear-btn"
        onclick={clearQueue}
      >
        {tr('Clear', 'Bersihkan')}
      </button>
    {/if}
  {/snippet}

  <div class="queue-drawer__list album-detail-list">
    {#if player.queue.length === 0}
      <p class="muted" style="padding:28px 16px;text-align:center;">{tr('Your queue is empty.', 'Belum ada lagu di antrean.')}</p>
    {:else}
      {#each player.queue as item, idx (`${item.id}-${idx}`)}
        {@const isCurrent = idx === player.queueIndex}
        <div
          class="track-row track-row--numbered"
          class:track-row--active={isCurrent}
        >
          <button
            type="button"
            class="album-track-num"
            aria-label={tr(`Play queue item ${idx + 1}: ${item.title}`, `Putar antrean ${idx + 1}: ${item.title}`)}
            onclick={() => void playTrack(item, player.queue)}
          >
            {#if isCurrent && player.playing}
              <Icon name="pause" size={14} />
            {:else}
              <span>{idx + 1}</span>
            {/if}
          </button>
          <button
            type="button"
            class="track-row__meta"
            onclick={() => void playTrack(item, player.queue)}
          >
            <div class="track-row__title">{item.title}</div>
            <div class="track-row__sub">{item.artist}</div>
          </button>
          <span class="track-row__dur">{formatDuration(item.duration)}</span>
          <button
            type="button"
            class="tactile-icon-btn"
            aria-label={tr(`Remove ${item.title} from queue`, `Hapus ${item.title} dari antrean`)}
            onclick={() => removeFromQueue(idx)}
          >
            <Icon name="close" size={15} />
          </button>
        </div>
      {/each}
    {/if}
  </div>
</CompanionPlayerSheet>
