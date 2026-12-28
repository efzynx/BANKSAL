<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import Alert from '../components/Alert.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import {
    api,
    apiAssetUrl,
    ApiError,
    type ApiHistoryItem,
    type ApiPlayerTrack,
    type ApiPlaylist,
  } from '../lib/api';
  import { formatAudioBadge, formatDuration } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';
  import { player, playTrack, toggleTrackFavorite } from '../lib/player.svelte';
  import { saveTracksOffline } from '../lib/offline.svelte';
  import { showToast } from '../lib/toast.svelte';

  let tab = $state<'playlists' | 'favorites' | 'history'>('playlists');
  let loading = $state(true);
  let errorMsg = $state('');

  let playlists = $state<ApiPlaylist[]>([]);
  let favorites = $state<ApiPlayerTrack[]>([]);
  let history = $state<ApiHistoryItem[]>([]);

  let selectedPlaylist = $state<ApiPlaylist | null>(null);
  let playlistTracks = $state<ApiPlayerTrack[]>([]);
  let newName = $state('');
  let newDesc = $state('');
  let creating = $state(false);
  let deleteTarget = $state<ApiPlaylist | null>(null);

  async function loadAll() {
    loading = true;
    errorMsg = '';
    try {
      const [plRes, favRes, histRes] = await Promise.all([
        api.listPlaylists(),
        api.listFavorites(200),
        api.listHistory(50),
      ]);
      playlists = plRes.playlists ?? [];
      favorites = favRes.tracks ?? [];
      history = histRes.history ?? [];
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to load collections.', 'Gagal memuat koleksi.');
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void loadAll();
  });

  async function openPlaylist(pl: ApiPlaylist) {
    try {
      const res = await api.getPlaylist(pl.id);
      selectedPlaylist = res.playlist;
      playlistTracks = res.tracks ?? [];
    } catch {
      showToast(tr('Failed to load playlist tracks.', 'Gagal memuat isi playlist.'), 'error');
    }
  }

  async function handleCreatePlaylist(ev: SubmitEvent) {
    ev.preventDefault();
    const name = newName.trim();
    if (!name || creating) return;
    creating = true;
    try {
      await api.createPlaylist({ name, description: newDesc.trim() });
      newName = '';
      newDesc = '';
      showToast(tr('Playlist created.', 'Playlist baru dibuat.'), 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to create playlist.', 'Gagal membuat playlist.'), 'error');
    } finally {
      creating = false;
    }
  }

  async function confirmDeletePlaylist() {
    if (!deleteTarget) return;
    const id = deleteTarget.id;
    deleteTarget = null;
    try {
      await api.deletePlaylist(id);
      if (selectedPlaylist?.id === id) {
        selectedPlaylist = null;
        playlistTracks = [];
      }
      showToast(tr('Playlist deleted.', 'Playlist dihapus.'), 'info');
      await loadAll();
    } catch {
      showToast(tr('Failed to delete playlist.', 'Gagal menghapus playlist.'), 'error');
    }
  }

  async function removeTrackAt(pos: number) {
    if (!selectedPlaylist) return;
    try {
      await api.removePlaylistTrack(selectedPlaylist.id, pos);
      await openPlaylist(selectedPlaylist);
      await loadAll();
    } catch {
      showToast(tr('Failed to remove track from playlist.', 'Gagal menghapus track dari playlist.'), 'error');
    }
  }

  async function handleOfflinePlaylist() {
    if (playlistTracks.length === 0) return;
    const res = await saveTracksOffline(playlistTracks);
    showToast(tr(`${res.saved} playlist tracks saved offline.`, `${res.saved} track playlist tersimpan offline.`), 'success');
  }
</script>

<AppShell nav="player" active="koleksi">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-md">{tr('Collections', 'Koleksi')}</h1>
    </div>
  </div>

  <div class="scope-strip">
    <div class="tactile-segment" role="group" aria-label={tr('Collection tabs', 'Pilih tab koleksi')}>
      <button
        type="button"
        class="tactile-segment__btn"
        aria-pressed={tab === 'playlists'}
        onclick={() => { tab = 'playlists'; selectedPlaylist = null; }}
      >
        <Icon name="queue_music" size={15} />
        <span>{tr('Playlists', 'Playlist')} ({playlists.length})</span>
      </button>
      <button
        type="button"
        class="tactile-segment__btn"
        aria-pressed={tab === 'favorites'}
        onclick={() => (tab = 'favorites')}
      >
        <Icon name="favorite" size={15} />
        <span>{tr('Favorites', 'Favorit')} ({favorites.length})</span>
      </button>
      <button
        type="button"
        class="tactile-segment__btn"
        aria-pressed={tab === 'history'}
        onclick={() => (tab = 'history')}
      >
        <Icon name="history" size={15} />
        <span>{tr('History', 'Riwayat')} ({history.length})</span>
      </button>
    </div>
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">{tr('Loading collections...', 'Memuat koleksi...')}</div>
  {:else if tab === 'playlists'}
    {#if selectedPlaylist}
      <section class="card">
        <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;margin-bottom:18px;">
          <div style="display:flex;align-items:center;gap:12px;">
            <button type="button" class="btn btn--secondary" onclick={() => (selectedPlaylist = null)}>
              {tr('All Playlists', 'Semua Playlist')}
            </button>
            <div>
              <h2 class="t-headline-md">{selectedPlaylist.name}</h2>
              {#if selectedPlaylist.description}
                <p class="t-body-md muted">{selectedPlaylist.description}</p>
              {/if}
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            {#if playlistTracks.length > 0}
              <button
                type="button"
                class="btn btn--primary"
                onclick={() => void playTrack(playlistTracks[0], playlistTracks)}
              >
                <Icon name="play" size={16} />
                <span>{tr('Play Playlist', 'Putar Playlist')}</span>
              </button>
              <button
                type="button"
                class="btn btn--secondary"
                onclick={() => void handleOfflinePlaylist()}
              >
                <Icon name="offline_pin" size={16} />
                <span>{tr('Save Offline', 'Simpan Offline')}</span>
              </button>
            {/if}
            <button
              type="button"
              class="btn btn--danger"
              onclick={() => (deleteTarget = selectedPlaylist)}
            >
              <Icon name="delete" size={15} />
              <span>{tr('Delete', 'Hapus')}</span>
            </button>
          </div>
        </div>

        {#if playlistTracks.length === 0}
          <p class="muted">{tr('This playlist is empty. Add tracks from Browse Library.', 'Playlist ini masih kosong. Tambahkan lagu dari halaman Jelajah Pustaka.')}</p>
        {:else}
          <div class="track-list">
            {#each playlistTracks as t, idx (`${t.id}-${idx}`)}
              <div class="track-row" class:track-row--active={player.current?.id === t.id}>
                <button
                  type="button"
                  class="track-row__cover"
                  onclick={() => void playTrack(t, playlistTracks)}
                >
                  {#if t.cover_url}
                    <img src={apiAssetUrl(t.cover_url)} alt="" />
                  {:else}
                    <Icon name="music_note" size={18} />
                  {/if}
                </button>
                <button
                  type="button"
                  class="track-row__meta"
                  onclick={() => void playTrack(t, playlistTracks)}
                >
                  <div class="track-row__title">{t.title}</div>
                  <div class="track-row__sub">{t.artist}</div>
                </button>
                <span class="track-spec-text track-row__spec-col">{formatAudioBadge(t)}</span>
                <span class="track-row__dur">{formatDuration(t.duration)}</span>
                <button
                  type="button"
                  class="tactile-icon-btn"
                  aria-label={tr(`Remove ${t.title} from playlist`, `Hapus ${t.title} dari playlist`)}
                  onclick={() => void removeTrackAt(idx)}
                >
                  <Icon name="close" size={15} />
                </button>
              </div>
            {/each}
          </div>
        {/if}
      </section>
    {:else}
      <div class="portal-split">
        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">{tr('Playlists', 'Playlist')}</h2>
            </div>
          </div>
          {#if playlists.length === 0}
            <p class="muted">{tr('No playlists yet. Create your first playlist on the right.', 'Belum ada playlist. Buat playlist pertama Anda di sebelah kanan.')}</p>
          {:else}
            <div class="track-list">
              {#each playlists as pl (pl.id)}
                <div class="track-row" style="grid-template-columns:minmax(0,1fr) auto auto;">
                  <button
                    type="button"
                    class="track-row__meta"
                    onclick={() => void openPlaylist(pl)}
                  >
                    <div class="track-row__title">{pl.name}</div>
                    <div class="track-row__sub">
                      {pl.track_count} {tr(pl.track_count === 1 ? 'track' : 'tracks', 'lagu')} · {formatDuration(pl.duration_ms / 1000)}
                      {pl.description ? ` · ${pl.description}` : ''}
                    </div>
                  </button>
                  <button
                    type="button"
                    class="btn btn--secondary"
                    style="padding:7px 12px;font-size:12.5px;"
                    onclick={() => void openPlaylist(pl)}
                  >
                    {tr('Open', 'Buka')}
                  </button>
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={tr(`Delete playlist ${pl.name}`, `Hapus playlist ${pl.name}`)}
                    onclick={() => (deleteTarget = pl)}
                  >
                    <Icon name="delete" size={16} />
                  </button>
                </div>
              {/each}
            </div>
          {/if}
        </section>

        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">{tr('New Playlist', 'Buat Playlist Baru')}</h2>
              <p class="t-body-md muted">{tr('Combine Global and Personal Vault tracks in one playlist.', 'Gabungkan track Global dan Vault Pribadi dalam satu playlist.')}</p>
            </div>
          </div>
          <form onsubmit={handleCreatePlaylist} class="stack gap-16">
            <label class="field">
              <span class="field__label">{tr('Playlist name', 'Nama playlist')}</span>
              <input type="text" class="input" placeholder={tr('e.g. Late Night Lossless', 'Mis. Late Night Lossless')} bind:value={newName} required />
            </label>
            <label class="field">
              <span class="field__label">{tr('Note (optional)', 'Catatan (opsional)')}</span>
              <input type="text" class="input" placeholder={tr('Relaxing 24-bit collection', 'Koleksi santai 24-bit')} bind:value={newDesc} />
            </label>
            <div class="form-actions">
              <button type="submit" class="btn btn--primary" disabled={creating || !newName.trim()}>
                <Icon name="add" size={15} />
                <span>{creating ? tr('Creating...', 'Membuat...') : tr('Create Playlist', 'Buat Playlist')}</span>
              </button>
            </div>
          </form>
        </section>
      </div>
    {/if}
  {:else if tab === 'favorites'}
    <section class="card">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg">{tr('Favorite Tracks', 'Lagu Favorit')}</h2>
          <p class="t-body-md muted">{favorites.length} {tr(favorites.length === 1 ? 'liked track' : 'liked tracks', 'lagu disukai')}</p>
        </div>
        {#if favorites.length > 0}
          <button
            type="button"
            class="btn btn--primary"
            onclick={() => void playTrack(favorites[0], favorites)}
          >
            <Icon name="play" size={16} />
            <span>{tr('Play All', 'Putar Semua')}</span>
          </button>
        {/if}
      </div>
      {#if favorites.length === 0}
        <p class="muted">{tr('No favorite tracks yet. Click the heart icon on any track to save it here.', 'Belum ada lagu favorit. Klik ikon hati pada lagu mana pun untuk menyimpannya di sini.')}</p>
      {:else}
        <div class="track-list">
          {#each favorites as t (t.id)}
            <div class="track-row" class:track-row--active={player.current?.id === t.id}>
              <button type="button" class="track-row__cover" onclick={() => void playTrack(t, favorites)}>
                {#if t.cover_url}
                  <img src={apiAssetUrl(t.cover_url)} alt="" />
                {:else}
                  <Icon name="music_note" size={18} />
                {/if}
              </button>
              <button type="button" class="track-row__meta" onclick={() => void playTrack(t, favorites)}>
                <div class="track-row__title">{t.title}</div>
                <div class="track-row__sub">{t.artist}{t.album ? ` · ${t.album}` : ''}</div>
              </button>
              <span class="track-spec-text track-row__spec-col">{formatAudioBadge(t)}</span>
              <span class="track-row__dur">{formatDuration(t.duration)}</span>
              <button
                type="button"
                class="tactile-icon-btn tactile-icon-btn--active"
                aria-label={tr('Remove from favorites', 'Hapus dari favorit')}
                onclick={async () => {
                  await toggleTrackFavorite(t);
                  favorites = favorites.filter((x) => x.id !== t.id);
                }}
              >
                <Icon name="favorite" size={17} />
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {:else}
    <section class="card">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg">{tr('Playback History', 'Riwayat Putar')}</h2>
        </div>
      </div>
      {#if history.length === 0}
        <p class="muted">{tr('No playback history yet.', 'Belum ada riwayat putar.')}</p>
      {:else}
        <div class="track-list">
          {#each history as item (item.id)}
            <div class="track-row">
              <button
                type="button"
                class="track-row__cover"
                onclick={() => void playTrack(item.track, history.map((h) => h.track))}
              >
                {#if item.track.cover_url}
                  <img src={apiAssetUrl(item.track.cover_url)} alt="" />
                {:else}
                  <Icon name="music_note" size={18} />
                {/if}
              </button>
              <button
                type="button"
                class="track-row__meta"
                onclick={() => void playTrack(item.track, history.map((h) => h.track))}
              >
                <div class="track-row__title">{item.track.title}</div>
                <div class="track-row__sub">{item.track.artist}</div>
              </button>
              <span class="track-spec-text track-row__spec-col">{item.source_client}</span>
              <span class="track-row__dur">{formatDuration(item.track.duration)}</span>
              <button
                type="button"
                class="tactile-icon-btn"
                aria-label={tr('Play again', 'Putar ulang')}
                onclick={() => void playTrack(item.track, history.map((h) => h.track))}
              >
                <Icon name="play" size={17} />
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {/if}

  <ConfirmDialog
    open={Boolean(deleteTarget)}
    title={tr('Delete playlist?', 'Hapus playlist?')}
    message={tr(
      `Playlist "${deleteTarget?.name ?? ''}" will be permanently deleted. Audio files in your library are unaffected.`,
      `Playlist "${deleteTarget?.name ?? ''}" akan dihapus permanen. File audio di pustaka tidak ikut terhapus.`,
    )}
    confirmLabel={tr('Delete Playlist', 'Hapus Playlist')}
    destructive
    onConfirm={confirmDeletePlaylist}
    onCancel={() => (deleteTarget = null)}
  />
</AppShell>
