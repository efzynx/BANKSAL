<script lang="ts">
  import Icon from './Icon.svelte';

  interface Props {
    kind?: 'success' | 'error' | 'warning' | 'info';
    text: string;
  }

  let { kind = 'info', text }: Props = $props();

  let iconName = $derived.by(() => {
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
  });
</script>

<div class="alert alert--{kind}" role={kind === 'error' ? 'alert' : 'status'}>
  <Icon name={iconName} size={16} />
  <span class="alert__text">{text}</span>
</div>
