<script lang="ts">
  import { i18n, setLang, tr, type AppLang } from '../lib/i18n.svelte';

  interface Props {
    compact?: boolean;
  }

  let { compact = false }: Props = $props();

  function pick(next: AppLang) {
    if (i18n.lang !== next) {
      setLang(next);
    }
  }
</script>

<div
  class="lang-switch"
  class:lang-switch--compact={compact}
  role="group"
  aria-label={tr('Language', 'Bahasa')}
>
  <button
    type="button"
    class="lang-switch__btn"
    class:is-active={i18n.lang === 'en'}
    aria-pressed={i18n.lang === 'en'}
    onclick={() => pick('en')}
  >
    EN
  </button>
  <button
    type="button"
    class="lang-switch__btn"
    class:is-active={i18n.lang === 'id'}
    aria-pressed={i18n.lang === 'id'}
    onclick={() => pick('id')}
  >
    ID
  </button>
</div>
