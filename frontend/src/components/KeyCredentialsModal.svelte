<script lang="ts">
  import ModalDialog from './ModalDialog.svelte';
  import Alert from './Alert.svelte';
  import Icon from './Icon.svelte';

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
  title="API Key Terbit"
  subtitle="Satu key baru aktif dan siap dipakai addon."
  icon="check_circle"
  iconTone="success"
  size="md"
  lightDismiss={false}
  {onClose}
>
  <Alert kind="success" text="Key terbit. Salin sekarang — API key tidak bisa dilihat lagi." />

  <div class="cred">
    <div class="cred__head"><span class="panel__label">API Key</span></div>
    <div class="cred__row">
      <code class="cred__value">{plain}</code>
      <button
        type="button"
        class="icon-btn icon-btn--lg"
        aria-label="Salin API key"
        onclick={copyKey}
      >
        <Icon name={copied ? 'check' : 'content_copy'} size={15} />
      </button>
    </div>
  </div>

  <div class="spread">
    <span class="t-label-sm">{name}</span>
    <span class="t-label-sm muted">Berlaku {days} hari</span>
  </div>

  <p class="t-label-sm muted">
    Simpan sekarang. Key tidak bisa dilihat lagi setelah dialog ini ditutup.
  </p>

  <div class="modal__footer">
    <button type="button" class="btn btn--secondary" onclick={onClose}>Tutup</button>
    <button type="button" class="btn btn--primary" onclick={copyKey}>
      <Icon name={copied ? 'check' : 'content_copy'} size={15} />
      <span>{copied ? 'Tersalin' : 'Salin Key'}</span>
    </button>
  </div>
</ModalDialog>
