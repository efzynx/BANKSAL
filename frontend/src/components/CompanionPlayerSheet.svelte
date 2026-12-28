<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import { apiAssetUrl } from '../lib/api';
  import { player, togglePlay, toggleTrackFavorite } from '../lib/player.svelte';
  import { isTrackOffline, saveTrackOffline, removeTrackOffline } from '../lib/offline.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    open: boolean;
    ariaLabel: string;
    emptyTitle: string;
    switchTarget: 'lyrics' | 'queue';
    onClose: () => void;
    onSwitch: () => void;
    headerAction?: Snippet;
    children: Snippet;
  }

  let {
    open,
    ariaLabel,
    emptyTitle,
    switchTarget,
    onClose,
    onSwitch,
    headerAction,
    children,
  }: Props = $props();

  let dialogEl: HTMLDialogElement | undefined = $state();

  $effect(() => {
    const el = dialogEl;
    if (!el) return;
    if (open) {
      if (!el.open) {
        if (typeof el.showModal === 'function') {
          el.showModal();
        } else {
          el.setAttribute('open', '');
        }
      }
    } else if (el.open) {
      if (typeof el.close === 'function') {
        el.close();
      } else {
        el.removeAttribute('open');
      }
    }
  });

  let cur = $derived(player.current);
  let coverSrc = $derived(cur?.cover_url ? apiAssetUrl(cur.cover_url) : '');
  let cached = $derived(cur ? isTrackOffline(cur.id) : false);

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

  let closedByAttrs = $derived<Record<string, unknown>>({ closedby: 'any' });
</script>

<dialog
  bind:this={dialogEl}
  class="companion-sheet"
  aria-label={ariaLabel}
  onclose={onClose}
  {...closedByAttrs}
>
  {#if open}
    <header class="companion-head">
      <button
        type="button"
        class="now-topbar__btn"
        aria-label={tr(`Close ${ariaLabel.toLowerCase()}`, `Tutup ${ariaLabel.toLowerCase()}`)}
        onclick={onClose}
      >
        <Icon name="chevron_left" size={20} />
      </button>

      <span class="companion-head__eyebrow">
        {cur ? `${cur.artist}${cur.album ? ` · ${cur.album}` : ''}` : emptyTitle}
      </span>

      <div class="companion-head__right">
        {@render headerAction?.()}
      </div>
    </header>

    {#if cur}
      <div class="companion-hero">
        <button
          type="button"
          class="tactile-round companion-hero__btn"
          class:tactile-round--active={cur.favorite}
          aria-label={cur.favorite ? tr('Remove from favorites', 'Hapus dari favorit') : tr('Add to favorites', 'Tambah ke favorit')}
          aria-pressed={cur.favorite}
          onclick={() => void toggleTrackFavorite(cur)}
        >
          <Icon name={cur.favorite ? 'favorite' : 'favorite_border'} size={18} />
        </button>

        <div class="companion-hero__cover">
          {#if coverSrc}
            <img src={coverSrc} alt={tr(`Cover ${cur.album || cur.title}`, `Sampul ${cur.album || cur.title}`)} />
          {:else}
            <div class="album-card__fallback">
              <Icon name="album" size={40} />
            </div>
          {/if}
        </div>

        <button
          type="button"
          class="tactile-round companion-hero__btn"
          class:tactile-round--active={cached}
          aria-label={cached ? tr('Remove offline copy', 'Hapus cache offline lagu') : tr('Download for offline', 'Unduh lagu offline')}
          aria-pressed={cached}
          onclick={() => void handleOfflineToggle()}
        >
          <Icon name={cached ? 'offline_pin' : 'download'} size={18} />
        </button>
      </div>
    {/if}

    <div class="companion-body">
      {@render children()}
    </div>

    {#if cur}
      <div class="companion-mini-bar">
        <button
          type="button"
          class="companion-mini-bar__track"
          title={tr('Return to now playing', 'Kembali ke tampilan putar utama')}
          onclick={onClose}
        >
          <span class="companion-mini-bar__thumb">
            {#if coverSrc}
              <img src={coverSrc} alt="" />
            {:else}
              <Icon name="music_note" size={16} />
            {/if}
          </span>
          <span class="companion-mini-bar__title">{cur.title}</span>
        </button>

        <div class="companion-mini-bar__actions">
          <button
            type="button"
            class="tactile-icon-btn"
            aria-label={switchTarget === 'lyrics' ? tr('Open lyrics', 'Buka lirik lagu') : tr('Open play queue', 'Buka antrean putar')}
            onclick={onSwitch}
          >
            <Icon name={switchTarget === 'lyrics' ? 'lyrics' : 'queue_music'} size={18} />
          </button>
          <button
            type="button"
            class="tactile-icon-btn companion-mini-bar__play"
            aria-label={player.playing ? tr('Pause track', 'Jeda lagu') : tr('Play track', 'Putar lagu')}
            onclick={() => void togglePlay()}
          >
            <Icon name={player.playing ? 'pause' : 'play'} size={19} />
          </button>
        </div>
      </div>
    {/if}
  {/if}
</dialog>
