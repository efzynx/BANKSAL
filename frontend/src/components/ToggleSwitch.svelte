<script lang="ts">
  interface Props {
    checked: boolean;
    id?: string;
    label?: string;
    ariaLabel?: string;
    stateText?: string;
    disabled?: boolean;
    onchange?: (checked: boolean) => void;
  }

  let {
    checked = $bindable(false),
    id,
    label,
    ariaLabel,
    stateText,
    disabled = false,
    onchange,
  }: Props = $props();

  const hasNativeSwitch =
    typeof HTMLInputElement !== 'undefined' && 'switch' in HTMLInputElement.prototype;
  const switchAttr = { switch: true } as Record<string, unknown>;

  function handleChange(event: Event) {
    const next = (event.currentTarget as HTMLInputElement).checked;
    checked = next;
    onchange?.(next);
  }
</script>

<label class="toggle-switch" class:is-disabled={disabled} class:is-on={checked} for={id}>
  {#if label}
    <span class="toggle-switch__label">{label}</span>
  {/if}
  <span class="toggle-switch__control">
    <input
      {id}
      type="checkbox"
      class="toggle-switch__input"
      role={!hasNativeSwitch ? 'switch' : undefined}
      aria-checked={!hasNativeSwitch ? checked : undefined}
      aria-label={ariaLabel}
      checked={checked}
      {disabled}
      onchange={handleChange}
      {...switchAttr}
    />
    <span class="toggle-switch__track" aria-hidden="true">
      <span class="toggle-switch__thumb"></span>
    </span>
    {#if stateText}
      <span class="toggle-switch__state" aria-hidden="true">{stateText}</span>
    {/if}
  </span>
</label>
