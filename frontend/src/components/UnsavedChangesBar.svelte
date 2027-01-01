<script lang="ts">
  import Icon from './Icon.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    changedCount: number;
    saving?: boolean;
    form?: string;
    onDiscard: () => void;
  }

  let { changedCount, saving = false, form, onDiscard }: Props = $props();
</script>

<div class="set-save-bar" role="status" aria-live="polite">
  <div class="set-save-bar__info">
    <span class="set-dirty-dot" aria-hidden="true"></span>
    <span>
      {tr(
        `You have unsaved changes (${changedCount}).`,
        `Ada perubahan yang belum disimpan (${changedCount}).`,
      )}
    </span>
  </div>
  <div class="set-save-bar__actions">
    <button type="button" class="btn btn--secondary btn--sm" onclick={onDiscard} disabled={saving}>
      {tr('Discard', 'Batalkan')}
    </button>
    <button type="submit" class="btn btn--primary btn--sm" {form} disabled={saving}>
      <Icon name="check" size={14} />
      <span>{saving ? tr('Saving...', 'Menyimpan...') : tr('Save', 'Simpan')}</span>
    </button>
  </div>
</div>
