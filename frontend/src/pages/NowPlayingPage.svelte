<script lang="ts">
  import NowPlayingDeck from '../components/NowPlayingDeck.svelte';
  import { navigate } from '../lib/router.svelte';

  function handleCloseStandalone() {
    if (typeof window !== 'undefined' && window.history.length > 1) {
      window.history.back();
      return;
    }
    navigate('/app/player');
  }
</script>

<div class="now-standalone">
  <NowPlayingDeck onClose={handleCloseStandalone} />
</div>
