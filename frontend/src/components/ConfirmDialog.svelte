<script lang="ts">
  import ModalDialog from './ModalDialog.svelte';
  import Icon from './Icon.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    open: boolean;
    title: string;
    message: string;
    details?: Array<{ label: string; value: string }>;
    confirmLabel?: string;
    cancelLabel?: string;
    destructive?: boolean;
    busy?: boolean;
    onConfirm: () => void | Promise<void>;
    onCancel: () => void;
  }

  let {
    open,
    title,
    message,
    details = [],
    confirmLabel = tr('Confirm', 'Konfirmasi'),
    cancelLabel = tr('Cancel', 'Batal'),
    destructive = true,
    busy = false,
    onConfirm,
    onCancel,
  }: Props = $props();
</script>

<ModalDialog
  {open}
  {title}
  subtitle={message}
  icon={destructive ? 'warning' : 'shield_lock'}
  iconTone={destructive ? 'error' : 'default'}
  size="sm"
  onClose={onCancel}
>
  {#if details.length > 0}
    <dl class="modal__detail">
      {#each details as row}
        <div class="detail-row">
          <dt>{row.label}</dt>
          <dd class="t-mono-md">{row.value}</dd>
        </div>
      {/each}
    </dl>
  {/if}

  <div class="modal__footer">
    <!-- Aksi aman (Batal) mendapat autofocus pada konfirmasi destruktif -->
    <!-- svelte-ignore a11y_autofocus -->
    <button type="button" class="btn btn--secondary" autofocus disabled={busy} onclick={onCancel}>
      {cancelLabel}
    </button>
    <button
      type="button"
      class="btn"
      class:btn--destructive={destructive}
      class:btn--primary={!destructive}
      disabled={busy}
      onclick={onConfirm}
    >
      <Icon name={destructive ? 'delete_forever' : 'check'} size={15} />
      <span>{busy ? tr('Processing...', 'Memproses...') : confirmLabel}</span>
    </button>
  </div>
</ModalDialog>
