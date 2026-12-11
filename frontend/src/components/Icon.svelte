<script lang="ts">
  import { ICONS } from '../lib/icons';

  interface Props {
    name: string;
    size?: number;
    filled?: boolean;
    class?: string;
  }

  let { name, size = 16, filled = false, class: className = '' }: Props = $props();

  let icon = $derived.by(() => {
    if (filled && ICONS[`${name}__fill`]) {
      return ICONS[`${name}__fill`];
    }
    return ICONS[name] ?? null;
  });

  let width = $derived(icon ? Math.round((icon.w * size) / 24) : size);
  let height = $derived(icon ? Math.round((icon.h * size) / 24) : size);
</script>

{#if icon}
  <svg
    class="icon {className}"
    xmlns="http://www.w3.org/2000/svg"
    viewBox="0 0 {icon.w} {icon.h}"
    {width}
    {height}
    aria-hidden="true"
    focusable="false"
  >
    <path fill="currentColor" d={icon.d} />
  </svg>
{/if}
