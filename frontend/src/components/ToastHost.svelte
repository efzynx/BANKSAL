<script lang="ts">
  import Icon from './Icon.svelte';
  import {
    toastState,
    dismissToast,
    pauseDismiss,
    scheduleDismiss,
    type ToastItem,
  } from '../lib/toast.svelte';

  function iconFor(kind: ToastItem['kind']): string {
    switch (kind) {
      case 'success':
        return 'check_circle';
      case 'error':
        return 'error';
      case 'warning':
        return 'warning';
      default:
        return 'shield_lock';
    }
  }

  function popoverAction(node: HTMLElement) {
    if (typeof node.showPopover === 'function') {
      try {
        node.showPopover();
      } catch {
        // Ignore if already open or unsupported in test DOM.
      }
    }
    return {
      destroy() {
        if (typeof node.hidePopover === 'function') {
          try {
            node.hidePopover();
          } catch {
            // Ignore already hidden.
          }
        }
      },
    };
  }

  function handleDismiss(id: number, idx: number, event: MouseEvent) {
    const btn = event.currentTarget as HTMLElement | null;
    const region = btn?.closest('.toast-region');
    dismissToast(id);
    // Pindahkan fokus ke toast berikutnya bila masih ada.
    queueMicrotask(() => {
      const nextClose = region?.querySelectorAll<HTMLButtonElement>('.toast-popover__close');
      if (nextClose && nextClose.length > 0) {
        const target = nextClose[Math.min(idx, nextClose.length - 1)];
        target?.focus();
      }
    });
  }
</script>

<!-- Region konsisten untuk toast + fallback ARIA live region -->
<div class="toast-region" role="region" aria-label="Notifikasi">
  <p class="sr-only">Pengumuman notifikasi</p>
  <div class="sr-only" aria-live="polite" aria-atomic="true">
    {toastState.announcement}
  </div>

  {#each toastState.items as item, idx (item.id)}
    <div
      class="toast-popover toast-popover--{item.kind}"
      role="group"
      popover="manual"
      use:popoverAction
      onmouseenter={() => pauseDismiss(item.id)}
      onmouseleave={() => !item.persistent && scheduleDismiss(item.id, 3000)}
      onfocusin={() => pauseDismiss(item.id)}
      onfocusout={() => !item.persistent && scheduleDismiss(item.id, 3000)}
    >
      <Icon name={iconFor(item.kind)} size={16} class="icon--{item.kind}" />
      <span class="toast-popover__text">{item.text}</span>
      <button
        type="button"
        class="toast-popover__close"
        aria-label="Tutup notifikasi"
        onclick={(e) => handleDismiss(item.id, idx, e)}
      >
        <Icon name="close" size={14} />
      </button>
    </div>
  {/each}
</div>
