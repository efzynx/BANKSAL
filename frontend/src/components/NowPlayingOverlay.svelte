<script lang="ts">
  import NowPlayingDeck from './NowPlayingDeck.svelte';
  import { player, closeNowPlaying } from '../lib/player.svelte';
  import { tr } from '../lib/i18n.svelte';

  let dialogEl: HTMLDialogElement | undefined = $state();
  let closing = false;
  let supportsDisplayTransition: boolean | undefined;

  function canTransitionDisplay(): boolean {
    if (supportsDisplayTransition !== undefined) return supportsDisplayTransition;
    if (
      typeof window === 'undefined' ||
      typeof window.CSS?.supports !== 'function' ||
      !window.CSS.supports('transition-behavior', 'allow-discrete') ||
      !document.body
    ) {
      return false;
    }
    const probe = document.createElement('div');
    probe.style.cssText = 'transition: display 1s allow-discrete !important; display: block;';
    document.body.appendChild(probe);
    getComputedStyle(probe).display;
    probe.style.display = 'none';
    supportsDisplayTransition = getComputedStyle(probe).display === 'block';
    probe.remove();
    return supportsDisplayTransition;
  }

  function supportsTopLayerExit(): boolean {
    return (
      typeof window !== 'undefined' &&
      Boolean(window.CSS?.supports?.('overlay', 'auto')) &&
      canTransitionDisplay()
    );
  }

  async function animateAndClose(el: HTMLDialogElement) {
    if (closing || !el.open) return;
    closing = true;
    try {
      if (!supportsTopLayerExit() && typeof el.getAnimations === 'function') {
        el.setAttribute('data-closing', '');
        const anims = el.getAnimations({ subtree: true });
        if (anims.length > 0) {
          await Promise.race([
            Promise.allSettled(anims.map((a) => a.finished)),
            new Promise((r) => setTimeout(r, 450)),
          ]);
        }
        el.removeAttribute('data-closing');
      }
      if (el.open) {
        if (typeof el.close === 'function') {
          el.close();
        } else {
          el.removeAttribute('open');
        }
      }
    } finally {
      closing = false;
      closeNowPlaying();
    }
  }

  $effect(() => {
    const el = dialogEl;
    if (!el) return;
    if (player.nowOpen) {
      el.removeAttribute('data-closing');
      if (!el.open) {
        if (typeof el.showModal === 'function') {
          el.showModal();
        } else {
          el.setAttribute('open', '');
        }
      }
    } else if (el.open) {
      void animateAndClose(el);
    }
  });

  function handleCancel(event: Event) {
    event.preventDefault();
    if (dialogEl) {
      void animateAndClose(dialogEl);
    } else {
      closeNowPlaying();
    }
  }

  function handleNativeClose() {
    dialogEl?.removeAttribute('data-closing');
    closeNowPlaying();
  }

  function requestClose() {
    if (dialogEl?.open) {
      void animateAndClose(dialogEl);
    } else {
      closeNowPlaying();
    }
  }

  let closedByAttrs = $derived<Record<string, unknown>>({ closedby: 'closerequest' });
</script>

<dialog
  bind:this={dialogEl}
  class="now-overlay"
  aria-label={tr('Main player', 'Pemutar utama')}
  oncancel={handleCancel}
  onclose={handleNativeClose}
  {...closedByAttrs}
>
  {#if player.nowOpen}
    <NowPlayingDeck onClose={requestClose} />
  {/if}
</dialog>
