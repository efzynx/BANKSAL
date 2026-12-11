<script lang="ts">
  import Icon from './Icon.svelte';
  import { player, activeLyricLineIndex, seekTo } from '../lib/player.svelte';

  let dialogEl: HTMLDialogElement | undefined = $state();
  let bodyEl: HTMLDivElement | undefined = $state();

  let activeIdx = $derived(activeLyricLineIndex());
  let plainLines = $derived(
    !player.lyricsSynced && player.lyricsText
      ? player.lyricsText.split('\n').map((l) => l.trim()).filter(Boolean)
      : [],
  );

  $effect(() => {
    const el = dialogEl;
    if (!el) return;
    if (player.lyricsOpen) {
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

  // Auto-scroll lembut ke baris LRC yang aktif saat waktu putar berjalan.
  $effect(() => {
    if (!player.lyricsOpen || activeIdx < 0 || !bodyEl) return;
    const node = bodyEl.querySelector<HTMLElement>(`[data-lyric-idx="${activeIdx}"]`);
    if (node && typeof node.scrollIntoView === 'function') {
      node.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  });

  function handleClose() {
    player.lyricsOpen = false;
  }

  let closedByAttrs = $derived<Record<string, unknown>>({ closedby: 'any' });
</script>

<dialog
  bind:this={dialogEl}
  class="lyrics-sheet"
  aria-label="Lirik lagu"
  onclose={handleClose}
  {...closedByAttrs}
>
  <div class="lyrics-sheet__head">
    <div style="min-width:0;">
      <h2 class="t-title-lg" style="white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">
        {player.current?.title || 'Lirik'}
      </h2>
      <p class="t-label-sm muted">
        {player.current?.artist || ''}
        {#if player.lyricsSynced}
          · Sinkron LRC (klik baris untuk lompat waktu)
        {/if}
      </p>
    </div>
    <button
      type="button"
      class="tactile-round tactile-round--sm"
      aria-label="Tutup lirik"
      onclick={() => (player.lyricsOpen = false)}
    >
      <Icon name="close" size={16} />
    </button>
  </div>

  <div class="lyrics-sheet__body" bind:this={bodyEl}>
    {#if player.lyricsLoading}
      <p class="muted">Memuat lirik...</p>
    {:else if player.lyricsSynced && player.lyricsLines.length > 0}
      {#each player.lyricsLines as line, idx (`${line.time_ms}-${idx}`)}
        <button
          type="button"
          class="lyric-line"
          class:lyric-line--active={idx === activeIdx}
          data-lyric-idx={idx}
          onclick={() => seekTo(line.time_ms / 1000)}
        >
          {line.text || '···'}
        </button>
      {/each}
    {:else if plainLines.length > 0}
      {#each plainLines as line, idx (idx)}
        <p class="lyric-line lyric-line--plain">{line}</p>
      {/each}
    {:else}
      <div class="empty" style="margin:auto;">
        <Icon name="lyrics" size={32} />
        <p class="t-title-md">Lirik belum tersedia</p>
        <p class="t-body-md muted">
          Track ini belum memiliki tag lirik tertanam atau file .lrc pendamping.
        </p>
      </div>
    {/if}
  </div>
</dialog>
