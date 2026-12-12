<script lang="ts">
  interface Props {
    label: string;
    tone?: 'success' | 'warning' | 'error' | 'neutral';
    small?: boolean;
  }

  let { label, tone = 'neutral', small = false }: Props = $props();
</script>

<span class="badge badge--{tone}" class:badge--sm={small}>{label}</span>
