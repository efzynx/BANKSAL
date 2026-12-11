<script lang="ts">
  import Icon from './Icon.svelte';

  interface Props {
    icon?: string;
    title: string;
    text: string;
    compact?: boolean;
    actionLabel?: string;
    actionIcon?: string;
    onAction?: () => void;
  }

  let {
    icon = 'inbox',
    title,
    text,
    compact = false,
    actionLabel,
    actionIcon = 'add',
    onAction,
  }: Props = $props();
</script>

<div class="empty" class:empty--compact={compact}>
  <span class="icon-tile">
    <Icon name={icon} size={20} />
  </span>
  <h3 class="t-title-md">{title}</h3>
  <p class="t-body-md muted">{text}</p>
  {#if actionLabel && onAction}
    <button type="button" class="btn btn--primary btn--sm" onclick={onAction}>
      <Icon name={actionIcon} size={15} />
      <span>{actionLabel}</span>
    </button>
  {/if}
</div>
