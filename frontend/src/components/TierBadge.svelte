<script lang="ts">
  interface Props {
    tier?: string | null;
  }
  let { tier }: Props = $props();
  let normalized = $derived((tier || 'free').toLowerCase());
  let label = $derived(normalized === 'premium' ? 'Premium' : normalized === 'pro' ? 'Pro' : '');
</script>

{#if label}
  <span class="tier-badge" class:tier-badge--premium={normalized === 'premium'} class:tier-badge--pro={normalized === 'pro'}>
    <span class="tier-badge__gem" aria-hidden="true"></span>
    <span>{label}</span>
  </span>
{/if}

<style>
  .tier-badge {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 10px 3px 8px;
    border-radius: 999px;
    font-size: 0.68rem;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    vertical-align: middle;
    border: 1px solid transparent;
    line-height: 1.4;
  }
  .tier-badge__gem {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    transform: rotate(45deg);
    flex: none;
  }
  .tier-badge--pro {
    background: rgba(112, 160, 255, 0.12);
    border-color: rgba(112, 160, 255, 0.35);
    color: #7aa7ff;
  }
  .tier-badge--pro .tier-badge__gem {
    background: linear-gradient(135deg, #a9c6ff, #5d8cff);
  }
  .tier-badge--premium {
    background: linear-gradient(135deg, rgba(255, 214, 123, 0.2), rgba(196, 133, 44, 0.16));
    border-color: rgba(255, 214, 123, 0.55);
    color: #ffd67b;
    box-shadow: 0 2px 10px rgba(255, 200, 88, 0.18), inset 0 1px 0 rgba(255, 255, 255, 0.22);
  }
  .tier-badge--premium .tier-badge__gem {
    background: linear-gradient(135deg, #fff1c2, #f2b544 60%, #b77712);
    box-shadow: 0 0 6px rgba(255, 214, 123, 0.6);
  }
</style>
