<script lang="ts">
  import ModalDialog from './ModalDialog.svelte';
  import Alert from './Alert.svelte';
  import Icon from './Icon.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    open: boolean;
    plain: string;
    name: string;
    days: number;
    onClose: () => void;
  }

  let { open, plain, name, days, onClose }: Props = $props();
  let copied = $state(false);

  $effect(() => {
    if (open) copied = false;
  });

  async function copyKey() {
    try {
      await navigator.clipboard.writeText(plain);
      copied = true;
    } catch {
      copied = false;
    }
  }
</script>

<ModalDialog
  {open}
  title={tr('API Key Issued', 'API Key Terbit')}
  subtitle={tr('Your new API key is active and ready for your addon.', 'Satu key baru aktif dan siap dipakai addon.')}
  icon="check_circle"
  iconTone="success"
  size="md"
  lightDismiss={false}
  {onClose}
>
  <Alert kind="success" text={tr('Key issued. Copy it now — it will not be shown again.', 'Key terbit. Salin sekarang — API key tidak bisa dilihat lagi.')} />

  <div class="cred">
    <div class="cred__head"><span class="panel__label">API Key</span></div>
    <div class="cred__row">
      <code class="cred__value">{plain}</code>
      <button
        type="button"
        class="icon-btn icon-btn--lg"
        aria-label={tr('Copy API key', 'Salin API key')}
        onclick={copyKey}
      >
        <Icon name={copied ? 'check' : 'content_copy'} size={15} />
      </button>
    </div>
  </div>

  <div class="spread">
    <span class="t-label-sm">{name}</span>
    <span class="t-label-sm muted">
      {days > 0 ? tr(`Valid for ${days} days`, `Berlaku ${days} hari`) : tr('Never expires', 'Tanpa kedaluwarsa')}
    </span>
  </div>

  <p class="t-label-sm muted">
    {tr('Save it somewhere safe. This key cannot be viewed again after closing this dialog.', 'Simpan sekarang. Key tidak bisa dilihat lagi setelah dialog ini ditutup.')}
  </p>

  <div class="modal__footer">
    <button type="button" class="btn btn--secondary" onclick={onClose}>{tr('Close', 'Tutup')}</button>
    <button type="button" class="btn btn--primary" onclick={copyKey}>
      <Icon name={copied ? 'check' : 'content_copy'} size={15} />
      <span>{copied ? tr('Copied', 'Tersalin') : tr('Copy Key', 'Salin Key')}</span>
    </button>
  </div>
</ModalDialog>
