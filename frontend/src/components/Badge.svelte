<script lang="ts">
  interface Props {
    label: string;
    tone?: 'success' | 'warning' | 'error' | 'neutral';
    small?: boolean;
  }

  let { label, tone = 'neutral', small = false }: Props = $props();
</script>

<span class="badge badge--{tone}" class:badge--sm={small}>
  <span class="badge__dot" aria-hidden="true"></span>
  <span>{label}</span>
</span>
