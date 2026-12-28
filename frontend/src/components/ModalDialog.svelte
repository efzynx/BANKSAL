<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import { flushDeferredToasts } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    open: boolean;
    title: string;
    subtitle?: string;
    icon?: string;
    iconTone?: 'default' | 'success' | 'error';
    size?: 'sm' | 'md' | 'lg';
    lightDismiss?: boolean;
    dismissible?: boolean;
    onClose: () => void;
    children: Snippet;
  }

  let {
    open,
    title,
    subtitle = '',
    icon = '',
    iconTone = 'default',
    size = 'md',
    lightDismiss = true,
    dismissible = true,
    onClose,
    children,
  }: Props = $props();

  let dialogEl: HTMLDialogElement | undefined = $state();
  const titleId = `dlg-title-${Math.random().toString(36).slice(2, 9)}`;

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
      el.close();
    }
  });

  // Fallback light-dismiss bagi browser tanpa HTMLDialogElement.prototype.closedBy (Safari).
  $effect(() => {
    const el = dialogEl;
    if (!el || !lightDismiss || !dismissible) return;
    if (typeof HTMLDialogElement !== 'undefined' && 'closedBy' in HTMLDialogElement.prototype) {
      return;
    }

    let pressedOutside = false;
    const isOutside = (e: PointerEvent) => {
      const r = el.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    const onDown = (e: PointerEvent) => {
      pressedOutside = isOutside(e);
    };
    const onUp = (e: PointerEvent) => {
      if (pressedOutside && isOutside(e)) {
        el.close();
      }
      pressedOutside = false;
    };
    el.addEventListener('pointerdown', onDown);
    el.addEventListener('pointerup', onUp);
    return () => {
      el.removeEventListener('pointerdown', onDown);
      el.removeEventListener('pointerup', onUp);
    };
  });

  function handleCancel(e: Event) {
    if (!dismissible) {
      e.preventDefault();
    }
  }

  function handleClose() {
    if (!dismissible && open) {
      const el = dialogEl;
      if (el && !el.open) {
        if (typeof el.showModal === 'function') {
          el.showModal();
        } else {
          el.setAttribute('open', '');
        }
      }
      return;
    }
    if (dialogEl) {
      dialogEl.returnValue = '';
    }
    onClose();
    queueMicrotask(() => flushDeferredToasts());
  }

  let closedByAttrs = $derived<Record<string, unknown>>({
    closedby: !dismissible ? 'none' : lightDismiss ? 'any' : 'closerequest',
  });
</script>

<!-- Native modal <dialog>: tidak memakai role="dialog" atau aria-modal manual -->
<dialog
  bind:this={dialogEl}
  class="modal"
  class:modal--sm={size === 'sm'}
  class:modal--md={size === 'md'}
  aria-labelledby={titleId}
  oncancel={handleCancel}
  onclose={handleClose}
  {...closedByAttrs}
>
  <div class="modal__head">
    {#if icon}
      <span
        class="icon-tile"
        class:icon-tile--success={iconTone === 'success'}
        class:icon-tile--error={iconTone === 'error'}
      >
        <Icon name={icon} size={18} />
      </span>
    {/if}
    <div class="modal__text">
      <h1 class="t-title-lg" id={titleId}>{title}</h1>
      {#if subtitle}
        <p class="t-body-md muted">{subtitle}</p>
      {/if}
    </div>
    <button
      type="button"
      class="icon-btn icon-btn--ghost modal__close"
      aria-label={tr('Close dialog', 'Tutup dialog')}
      disabled={!dismissible}
      onclick={() => {
        if (dismissible) dialogEl?.close();
      }}
    >
      <Icon name="close" size={16} />
    </button>
  </div>

  <div class="modal__body">
    {@render children()}
  </div>
</dialog>
