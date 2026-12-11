<script lang="ts">
  import Icon from './Icon.svelte';
  import { formatDuration } from '../lib/format';
  import { player, playTrack, removeFromQueue, clearQueue } from '../lib/player.svelte';

  let dialogEl: HTMLDialogElement | undefined = $state();

  $effect(() => {
    const el = dialogEl;
    if (!el) return;
    if (player.queueOpen) {
      if (!el.open) {
        if (typeof el.showModal === 'function') {
          el.showModal();
        } else {
          el.setAttribute('open', '');
        }
      }
    } else if (el.open) {
      el.close();
    }
  });

  function handleClose() {
    player.queueOpen = false;
  }

  let closedByAttrs = $derived<Record<string, unknown>>({ closedby: 'any' });
</script>

<dialog
  bind:this={dialogEl}
  class="queue-drawer"
  aria-label="Antrean putar"
  onclose={handleClose}
  {...closedByAttrs}
>
  <div class="lyrics-sheet__head">
    <div>
      <h2 class="t-title-lg">Antrean Putar</h2>
      <p class="t-label-sm muted">{player.queue.length} lagu dalam daftar</p>
    </div>
    <div style="display:flex;align-items:center;gap:6px;">
      {#if player.queue.length > 1}
        <button
          type="button"
          class="btn btn--ghost"
          style="padding:6px 10px;font-size:12px;"
          onclick={clearQueue}
        >
          Bersihkan
        </button>
      {/if}
      <button
        type="button"
        class="tactile-round tactile-round--sm"
        aria-label="Tutup antrean"
        onclick={() => (player.queueOpen = false)}
      >
        <Icon name="close" size={16} />
      </button>
    </div>
  </div>

  <div class="queue-drawer__list">
    {#if player.queue.length === 0}
      <p class="muted" style="padding:20px;text-align:center;">Belum ada lagu di antrean.</p>
    {:else}
      {#each player.queue as item, idx (`${item.id}-${idx}`)}
        <div
          class="track-row"
          class:track-row--active={idx === player.queueIndex}
          style="grid-template-columns:minmax(0,1fr) auto auto;"
        >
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
            aria-label={`Hapus ${item.title} dari antrean`}
            onclick={() => removeFromQueue(idx)}
          >
            <Icon name="close" size={14} />
          </button>
        </div>
      {/each}
    {/if}
  </div>
</dialog>
