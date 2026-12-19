<script lang="ts">
  import { onMount } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import Alert from '../components/Alert.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import {
    api,
    apiAssetUrl,
    ApiError,
    type ApiAlbumSummary,
    type ApiPlayerTrack,
    type ApiPlaylist,
    type LibraryScope,
  } from '../lib/api';
  import { formatAudioBadge, formatDuration, rp } from '../lib/format';
  import {
    player,
    playTrack,
    togglePlay,
    enqueueNext,
    toggleTrackFavorite,
  } from '../lib/player.svelte';
  import {
    offlineState,
    isTrackOffline,
    saveTrackOffline,
    saveTracksOffline,
    removeTrackOffline,
  } from '../lib/offline.svelte';
  import { showToast } from '../lib/toast.svelte';

  let scope = $state<LibraryScope>('all');
  let query = $state('');
  let sort = $state<'recent' | 'name' | 'artist' | 'year'>('recent');

  let loading = $state(true);
  let errorMsg = $state('');
  let albums = $state<ApiAlbumSummary[]>([]);
  let tracks = $state<ApiPlayerTrack[]>([]);
  let totalTracks = $state(0);

  // Detail album aktif saat user mengklik kartu album
  let selectedAlbum = $state<ApiAlbumSummary | null>(null);
  let albumTracks = $state<ApiPlayerTrack[]>([]);
  let albumLoading = $state(false);
  let savingAlbumOffline = $state(false);

  // Modal tambah lagu ke playlist
  let playlistModalOpen = $state(false);
  let playlistTargetTrack = $state<ApiPlayerTrack | null>(null);
  let playlists = $state<ApiPlaylist[]>([]);
  let newPlaylistName = $state('');

  let searchTimer: ReturnType<typeof setTimeout> | null = null;

  async function loadLibrary() {
    loading = true;
    errorMsg = '';
    try {
      const qTrim = query.trim();
      const [albRes, trkRes] = await Promise.all([
        api.listLibraryAlbums({ scope, q: qTrim || undefined, sort, limit: 24 }),
        api.listLibraryTracks({ scope, q: qTrim || undefined, limit: 60 }),
      ]);
      albums = albRes.albums ?? [];
      tracks = trkRes.tracks ?? [];
      totalTracks = trkRes.total ?? tracks.length;
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memuat pustaka audio.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    // Re-load otomatis saat scope atau sort berubah.
    void scope;
    void sort;
    selectedAlbum = null;
    void loadLibrary();
  });

  // Deep link share: /player?track=<id> → putar track tersebut lalu bersihkan query.
  let deepLinkHandled = false;
  async function handleTrackDeepLink() {
    if (deepLinkHandled) return;
    const sp = new URLSearchParams(window.location.search);
    const trackId = sp.get('track')?.trim();
    if (!trackId) return;
    deepLinkHandled = true;
    try {
      const res = await api.getLibraryTrack(trackId);
      if (res?.track) {
        await playTrack(res.track);
        showToast(`Memutar "${res.track.title}" dari tautan.`, 'info');
        sp.delete('track');
        const qs = sp.toString();
        window.history.replaceState({}, '', `${window.location.pathname}${qs ? `?${qs}` : ''}`);
      }
    } catch {
      showToast('Lagu pada tautan tidak ditemukan atau tidak dapat diakses.', 'error');
      sp.delete('track');
      const qs = sp.toString();
      window.history.replaceState({}, '', `${window.location.pathname}${qs ? `?${qs}` : ''}`);
    }
  }

  onMount(() => {
    void handleTrackDeepLink();
  });

  function onSearchInput(ev: Event) {
    query = (ev.currentTarget as HTMLInputElement).value;
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      selectedAlbum = null;
      void loadLibrary();
    }, 260);
  }

  function clearSearch() {
    query = '';
    selectedAlbum = null;
    void loadLibrary();
  }

  async function openAlbum(alb: ApiAlbumSummary) {
    selectedAlbum = alb;
    albumLoading = true;
    try {
      const res = await api.listLibraryTracks({
        scope,
        artist: alb.artist,
        album: alb.album === 'Single / Tanpa Album' ? undefined : alb.album,
        limit: 120,
      });
      albumTracks = res.tracks ?? [];
    } catch {
      showToast('Gagal memuat daftar lagu album.', 'error');
      albumTracks = [];
    } finally {
      albumLoading = false;
    }
  }

  async function handleSaveAlbumOffline() {
    if (savingAlbumOffline || albumTracks.length === 0) return;
    savingAlbumOffline = true;
    try {
      const res = await saveTracksOffline(albumTracks);
      showToast(
        res.failed > 0
          ? `${res.saved} track tersimpan offline, ${res.failed} gagal.`
          : `${res.saved} track disimpan untuk putar offline.`,
        res.failed > 0 ? 'warning' : 'success',
      );
    } finally {
      savingAlbumOffline = false;
    }
  }

  async function toggleOfflineTrack(t: ApiPlayerTrack) {
    if (isTrackOffline(t.id)) {
      await removeTrackOffline(t.id);
      showToast(`"${t.title}" dihapus dari cache offline.`, 'info');
      return;
    }
    try {
      await saveTrackOffline(t);
      showToast(`"${t.title}" tersimpan untuk putar offline.`, 'success');
    } catch (err) {
      showToast(err instanceof Error ? err.message : 'Gagal menyimpan offline.', 'error');
    }
  }

  async function openPlaylistPicker(t: ApiPlayerTrack) {
    playlistTargetTrack = t;
    playlistModalOpen = true;
    try {
      const res = await api.listPlaylists();
      playlists = res.playlists ?? [];
    } catch {
      playlists = [];
    }
  }

  async function addToPlaylist(pl: ApiPlaylist) {
    if (!playlistTargetTrack) return;
    try {
      await api.addPlaylistTrack(pl.id, playlistTargetTrack.id);
      showToast(`Ditambahkan ke playlist "${pl.name}".`, 'success');
      playlistModalOpen = false;
    } catch {
      showToast('Gagal menambahkan track ke playlist.', 'error');
    }
  }

  async function createAndAddPlaylist(ev: SubmitEvent) {
    ev.preventDefault();
    const name = newPlaylistName.trim();
    if (!name || !playlistTargetTrack) return;
    try {
      const created = await api.createPlaylist({ name });
      await api.addPlaylistTrack(created.playlist.id, playlistTargetTrack.id);
      newPlaylistName = '';
      playlistModalOpen = false;
      showToast(`Playlist "${name}" dibuat & track ditambahkan.`, 'success');
    } catch {
      showToast('Gagal membuat playlist.', 'error');
    }
  }

  function handleRowPlay(t: ApiPlayerTrack, list: ApiPlayerTrack[]) {
    if (player.current?.id === t.id) {
      void togglePlay();
    } else {
      void playTrack(t, list);
    }
  }

  let albumAllOffline = $derived(
    albumTracks.length > 0 && albumTracks.every((t) => isTrackOffline(t.id)),
  );
</script>

<AppShell nav="player" active="player">
  {#if !selectedAlbum}
    <div class="page-head">
      <div class="page-head__text">
        <h1 class="t-display-md">Pustaka</h1>
        <p class="t-label-sm muted">
          {albums.length} album · {rp(totalTracks)} lagu
        </p>
      </div>
      {#if tracks.length > 0}
        <button
          type="button"
          class="btn btn--primary"
          onclick={() => void playTrack(tracks[0], tracks)}
        >
          <Icon name="play" size={16} />
          <span>Putar semua ({rp(totalTracks)})</span>
        </button>
      {/if}
    </div>

    <div class="scope-strip">
      <div class="tactile-segment" role="group" aria-label="Filter sumber pustaka">
        <button
          type="button"
          class="tactile-segment__btn"
          aria-pressed={scope === 'all'}
          onclick={() => (scope = 'all')}
        >
          <Icon name="library_music" size={15} />
          <span>Semua</span>
        </button>
        <button
          type="button"
          class="tactile-segment__btn"
          aria-pressed={scope === 'global'}
          onclick={() => (scope = 'global')}
        >
          <Icon name="public" size={15} />
          <span>Global</span>
        </button>
        <button
          type="button"
          class="tactile-segment__btn tactile-segment__btn--vault"
          aria-pressed={scope === 'personal'}
          onclick={() => (scope = 'personal')}
        >
          <Icon name="lock" size={15} />
          <span>Vault Pribadi</span>
        </button>
      </div>

      <div class="search-pill">
        <span class="search-pill__icon"><Icon name="search" size={16} /></span>
        <input
          type="search"
          class="search-pill__input"
          placeholder="Cari judul, artis, atau album..."
          aria-label="Cari pustaka audio"
          value={query}
          oninput={onSearchInput}
        />
        {#if query}
          <button
            type="button"
            class="search-pill__clear"
            aria-label="Hapus pencarian"
            onclick={clearSearch}
          >
            <Icon name="close" size={14} />
          </button>
        {/if}
      </div>
    </div>
  {/if}

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if selectedAlbum}
    <section class="card album-detail-card">
      <div class="album-hero__topbar">
        <button
          type="button"
          class="now-topbar__btn"
          aria-label="Kembali ke Album"
          onclick={() => (selectedAlbum = null)}
        >
          <Icon name="chevron_left" size={20} />
        </button>
        <span class="album-hero__eyebrow">
          {selectedAlbum.artist} · {selectedAlbum.album}
        </span>
        <span class="track-spec-text">
          {selectedAlbum.year ? `${selectedAlbum.year} · ` : ''}{selectedAlbum.track_count} lagu
        </span>
      </div>

      <div class="album-hero__showcase">
        <button
          type="button"
          class="tactile-round album-hero__action"
          aria-label="Putar album"
          title="Putar Album"
          disabled={albumTracks.length === 0}
          onclick={() => albumTracks[0] && void playTrack(albumTracks[0], albumTracks)}
        >
          <Icon name="play" size={20} />
        </button>

        <div class="album-hero__cover">
          {#if selectedAlbum.cover_url}
            <img src={apiAssetUrl(selectedAlbum.cover_url)} alt={`Sampul ${selectedAlbum.album}`} />
          {:else}
            <div class="album-card__fallback">
              <Icon name="album" size={44} />
            </div>
          {/if}
        </div>

        <button
          type="button"
          class="tactile-round album-hero__action"
          class:tactile-round--active={albumAllOffline}
          aria-label="Simpan album offline"
          title={savingAlbumOffline ? 'Menyimpan...' : albumAllOffline ? 'Tersimpan offline' : 'Simpan Offline'}
          disabled={albumTracks.length === 0 || savingAlbumOffline}
          onclick={() => void handleSaveAlbumOffline()}
        >
          <Icon name={albumAllOffline ? 'offline_pin' : 'download'} size={19} />
        </button>
      </div>

      <div class="album-hero__meta">
        <h2 class="t-headline-md">{selectedAlbum.album}</h2>
        <p class="t-body-md muted">{selectedAlbum.artist}</p>
      </div>

      {#if albumLoading}
        <div class="loading-shell">Memuat daftar lagu album...</div>
      {:else if albumTracks.length === 0}
        <p class="muted">Tidak ada track ditemukan di album ini.</p>
      {:else}
        <div class="track-list album-detail-list">
          {#each albumTracks as t, idx (t.id)}
            {@const isCurrent = player.current?.id === t.id}
            {@const cached = isTrackOffline(t.id)}
            {@const dlPct = offlineState.downloading[t.id]}
            <div class="track-row track-row--numbered" class:track-row--active={isCurrent}>
              <button
                type="button"
                class="album-track-num"
                aria-label={`Putar track ${t.track_no || idx + 1}: ${t.title}`}
                onclick={() => handleRowPlay(t, albumTracks)}
              >
                {#if isCurrent && player.playing}
                  <Icon name="pause" size={14} />
                {:else}
                  <span>{t.track_no || idx + 1}</span>
                {/if}
              </button>
              <button
                type="button"
                class="track-row__meta"
                onclick={() => handleRowPlay(t, albumTracks)}
              >
                <div class="track-row__title">{t.title}</div>
                <div class="track-row__sub">{t.artist}</div>
              </button>
              <div class="track-row__spec-col" style="display:flex;gap:8px;align-items:center;">
                <span class="track-spec-text">{formatAudioBadge(t)}</span>
                {#if t.scope === 'personal'}
                  <span class="track-spec-text track-spec-text--vault">Vault</span>
                {/if}
              </div>
              <span class="track-row__dur">{formatDuration(t.duration)}</span>
              <div class="track-row__actions">
                <button
                  type="button"
                  class="tactile-icon-btn"
                  class:tactile-icon-btn--active={t.favorite}
                  aria-label="Favorit"
                  onclick={() => void toggleTrackFavorite(t)}
                >
                  <Icon name={t.favorite ? 'favorite' : 'favorite_border'} size={17} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn"
                  aria-label="Tambah ke playlist"
                  onclick={() => void openPlaylistPicker(t)}
                >
                  <Icon name="playlist_add" size={17} />
                </button>
                <button
                  type="button"
                  class="tactile-icon-btn"
                  class:tactile-icon-btn--vault={cached}
                  aria-label={cached ? 'Hapus dari cache offline' : 'Simpan offline'}
                  title={dlPct !== undefined ? `Mengunduh ${dlPct}%` : cached ? 'Tersimpan offline' : 'Simpan offline'}
                  onclick={() => void toggleOfflineTrack(t)}
                >
                  <Icon name={cached ? 'offline_pin' : 'download'} size={17} />
                </button>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {:else if loading}
    <div class="loading-shell">Memuat katalog lossless...</div>
  {:else if albums.length === 0 && tracks.length === 0}
    <section class="card" style="text-align:center;padding:42px 24px;">
      <div style="display:inline-grid;place-items:center;width:54px;height:54px;border-radius:18px;background:var(--base);box-shadow:var(--tactile-extrude);color:var(--accent);margin-bottom:14px;">
        <Icon name="library_music" size={24} />
      </div>
      <h2 class="t-title-lg">Belum ada lagu pada filter ini</h2>
      <p class="t-body-md muted" style="margin-top:6px;">
        {#if scope === 'personal'}
          Unggah koleksi FLAC pribadimu di halaman Vault Pribadi atau hubungkan bucket BYO R2.
        {:else if query}
          Tidak ditemukan lagu yang cocok dengan kata kunci "{query}".
        {:else}
          Indeks koleksi dari Panel Admin Penyimpanan atau unggah file FLAC pertamamu di Vault Pribadi.
        {/if}
      </p>
    </section>
  {:else}
    {#if albums.length > 0}
      <section class="stack gap-16">
        <div class="section-head">
          <div>
            <h2 class="t-title-lg">Album</h2>
            <p class="t-label-sm muted">{albums.length} album tersedia</p>
          </div>
          <div class="select-wrap" style="min-width:160px;">
            <select
              class="select"
              aria-label="Urutkan album"
              bind:value={sort}
            >
              <option value="recent">Terbaru</option>
              <option value="name">Nama Album</option>
              <option value="artist">Artis</option>
              <option value="year">Tahun</option>
            </select>
            <Icon name="expand_more" size={15} />
          </div>
        </div>

        <div class="album-grid">
        {#each albums as alb (`${alb.artist}-${alb.album}`)}
          <div
            class="album-card"
            role="button"
            tabindex="0"
            onclick={() => void openAlbum(alb)}
            onkeydown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                void openAlbum(alb);
              }
            }}
          >
            <div class="album-card__art">
              {#if alb.cover_url}
                <img src={apiAssetUrl(alb.cover_url)} alt={`Sampul ${alb.album}`} loading="lazy" />
              {:else}
                <div class="album-card__fallback">
                  <Icon name="album" size={40} />
                </div>
              {/if}
            </div>
            <div class="album-card__title">{alb.album}</div>
            <div
              class="album-card__sub"
              class:album-card__sub--vault={alb.scope === 'personal'}
            >
              {alb.artist} · {alb.scope === 'personal' ? 'Vault' : alb.year ? alb.year : `${alb.track_count} lagu`}
            </div>
          </div>
        {/each}
        </div>
      </section>
    {/if}

    {#if tracks.length > 0}
      <section class="stack gap-16">
        <div class="section-head">
          <div>
            <h2 class="t-title-lg">Track</h2>
            <p class="t-label-sm muted">Menampilkan {tracks.length} dari {rp(totalTracks)} lagu</p>
          </div>
        </div>

        <div class="track-list">
        {#each tracks as t (t.id)}
          {@const isCurrent = player.current?.id === t.id}
          {@const cached = isTrackOffline(t.id)}
          {@const dlPct = offlineState.downloading[t.id]}
          <div class="track-row" class:track-row--active={isCurrent}>
            <button
              type="button"
              class="track-row__cover"
              aria-label={`Putar ${t.title}`}
              onclick={() => handleRowPlay(t, tracks)}
            >
              {#if t.cover_url}
                <img src={apiAssetUrl(t.cover_url)} alt="" loading="lazy" />
              {:else}
                <Icon name="music_note" size={18} />
              {/if}
              <span class="track-row__play-overlay">
                <Icon name={isCurrent && player.playing ? 'pause' : 'play'} size={18} />
              </span>
            </button>

            <button
              type="button"
              class="track-row__meta"
              onclick={() => handleRowPlay(t, tracks)}
            >
              <div class="track-row__title">{t.title}</div>
              <div class="track-row__sub">
                {t.artist}{t.album ? ` · ${t.album}` : ''}
              </div>
            </button>

            <div class="track-row__spec-col" style="display:flex;gap:8px;align-items:center;">
              <span class="track-spec-text">{formatAudioBadge(t)}</span>
              {#if t.scope === 'personal'}
                <span class="track-spec-text track-spec-text--vault">Vault</span>
              {/if}
              {#if cached}
                <span class="track-spec-text track-spec-text--offline">Offline</span>
              {/if}
            </div>

            <span class="track-row__dur">{formatDuration(t.duration)}</span>

            <div class="track-row__actions">
              <button
                type="button"
                class="tactile-icon-btn"
                class:tactile-icon-btn--active={t.favorite}
                aria-label={t.favorite ? 'Hapus favorit' : 'Tandai favorit'}
                onclick={() => void toggleTrackFavorite(t)}
              >
                <Icon name={t.favorite ? 'favorite' : 'favorite_border'} size={17} />
              </button>
              <button
                type="button"
                class="tactile-icon-btn"
                title="Putar berikutnya"
                aria-label="Putar berikutnya"
                onclick={() => enqueueNext(t)}
              >
                <Icon name="queue_music" size={17} />
              </button>
              <button
                type="button"
                class="tactile-icon-btn"
                title="Tambah ke playlist"
                aria-label="Tambah ke playlist"
                onclick={() => void openPlaylistPicker(t)}
              >
                <Icon name="playlist_add" size={17} />
              </button>
              <button
                type="button"
                class="tactile-icon-btn"
                class:tactile-icon-btn--vault={cached}
                title={dlPct !== undefined ? `Mengunduh ${dlPct}%` : cached ? 'Tersimpan offline' : 'Simpan offline'}
                aria-label={cached ? 'Hapus cache offline' : 'Simpan offline'}
                onclick={() => void toggleOfflineTrack(t)}
              >
                <Icon name={cached ? 'offline_pin' : 'download'} size={17} />
              </button>
            </div>
          </div>
        {/each}
        </div>
      </section>
    {/if}
  {/if}

  <ModalDialog
    open={playlistModalOpen}
    title="Tambah ke Playlist"
    subtitle={playlistTargetTrack ? `${playlistTargetTrack.title} · ${playlistTargetTrack.artist}` : ''}
    icon="playlist_add"
    size="sm"
    onClose={() => (playlistModalOpen = false)}
  >
    <div style="display:flex;flex-direction:column;gap:12px;">
      {#if playlists.length > 0}
        <div style="display:flex;flex-direction:column;gap:6px;">
          {#each playlists as pl (pl.id)}
            <button
              type="button"
              class="btn btn--secondary"
              style="justify-content:space-between;width:100%;"
              onclick={() => void addToPlaylist(pl)}
            >
              <span>{pl.name}</span>
              <span class="t-label-sm muted">{pl.track_count} lagu</span>
            </button>
          {/each}
        </div>
      {/if}

      <form onsubmit={createAndAddPlaylist} style="display:flex;gap:8px;margin-top:4px;">
        <input
          type="text"
          class="input"
          placeholder="Nama playlist baru..."
          bind:value={newPlaylistName}
        />
        <button type="submit" class="btn btn--primary" disabled={!newPlaylistName.trim()}>
          Buat
        </button>
      </form>
    </div>
  </ModalDialog>
</AppShell>
