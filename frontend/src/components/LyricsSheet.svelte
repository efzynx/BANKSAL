<script lang="ts">
  import CompanionPlayerSheet from './CompanionPlayerSheet.svelte';
  import Icon from './Icon.svelte';
  import { tr } from '../lib/i18n.svelte';
  import { player, activeLyricLineIndex, seekTo } from '../lib/player.svelte';

  let lyricsListEl: HTMLDivElement | undefined = $state();
  let activeIdx = $derived(activeLyricLineIndex());
  let plainLines = $derived(
    !player.lyricsSynced && player.lyricsText
      ? player.lyricsText.split('\n').map((l) => l.trim()).filter(Boolean)
      : [],
  );

  $effect(() => {
    if (!player.lyricsOpen || activeIdx < 0 || !lyricsListEl) return;
    const node = lyricsListEl.querySelector<HTMLElement>(`[data-lyric-idx="${activeIdx}"]`);
    if (node && typeof node.scrollIntoView === 'function') {
      node.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  });

  function closeLyrics() {
    player.lyricsOpen = false;
  }

  function switchToQueue() {
    player.lyricsOpen = false;
    player.queueOpen = true;
  }
</script>

<CompanionPlayerSheet
  open={player.lyricsOpen}
  ariaLabel={tr('Track lyrics', 'Lirik lagu')}
  emptyTitle={tr('Lyrics', 'Lirik')}
  switchTarget="queue"
  onClose={closeLyrics}
  onSwitch={switchToQueue}
>
  <div class="lyrics-sheet__body" bind:this={lyricsListEl}>
    {#if player.lyricsLoading}
      <p class="muted" style="text-align:center;margin:auto;">{tr('Loading lyrics...', 'Memuat lirik...')}</p>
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
        <p class="t-title-md">{tr('No lyrics available', 'Lirik belum tersedia')}</p>
        <p class="t-body-md muted">
          {tr('This track has no embedded lyrics tag or companion .lrc file yet.', 'Track ini belum memiliki tag lirik tertanam atau file .lrc pendamping.')}
        </p>
      </div>
    {/if}
  </div>
</CompanionPlayerSheet>
