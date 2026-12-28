<script lang="ts">
  import Icon from './Icon.svelte';
  import {
    toastState,
    dismissToast,
    pauseDismiss,
    scheduleDismiss,
    type ToastItem,
  } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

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
        // Abaikan bila sudah terbuka atau tidak didukung DOM uji.
      }
    }
    return {
      destroy() {
        if (typeof node.hidePopover === 'function') {
          try {
            node.hidePopover();
          } catch {
            // Abaikan bila sudah tertutup.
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

<!-- Fallback ARIA live region selalu hadir di DOM agar screen reader menerima pembaruan -->
<div class="sr-only" aria-live="polite" aria-atomic="true">
  {toastState.announcement}
</div>

{#if toastState.items.length > 0}
  <div
    class="toast-region"
    role="region"
    aria-label={tr('Notifications', 'Notifikasi')}
    popover="manual"
    use:popoverAction
  >
    {#each toastState.items as item, idx (item.id)}
      <div
        class="toast-popover toast-popover--{item.kind}"
        role="group"
        onmouseenter={() => pauseDismiss(item.id)}
        onmouseleave={() => !item.persistent && scheduleDismiss(item.id, 3000)}
        onfocusin={() => pauseDismiss(item.id)}
        onfocusout={() => !item.persistent && scheduleDismiss(item.id, 3000)}
      >
        <span class="toast-popover__icon">
          <Icon name={iconFor(item.kind)} size={16} class="icon--{item.kind}" />
        </span>
        <span class="toast-popover__text">{item.text}</span>
        <button
          type="button"
          class="toast-popover__close"
          aria-label={tr('Dismiss notification', 'Tutup notifikasi')}
          onclick={(e) => handleDismiss(item.id, idx, e)}
        >
          <Icon name="close" size={14} />
        </button>
      </div>
    {/each}
  </div>
{/if}
