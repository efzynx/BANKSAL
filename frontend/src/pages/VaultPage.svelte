<script lang="ts">
  import { untrack } from 'svelte';
  import AppShell from '../components/AppShell.svelte';
  import Icon from '../components/Icon.svelte';
  import Badge from '../components/Badge.svelte';
  import Alert from '../components/Alert.svelte';
  import ConfirmDialog from '../components/ConfirmDialog.svelte';
  import ModalDialog from '../components/ModalDialog.svelte';
  import {
    api,
    apiBase,
    ApiError,
    type ApiBYOStorage,
    type ApiIndexJob,
    type ApiPersonalToken,
    type ApiPlayerTrack,
    type ApiSubsonicTokenStatus,
    type ApiVaultQuota,
  } from '../lib/api';
  import { formatAudioBadge, formatBytes, formatDuration, pct } from '../lib/format';
  import { playTrack, updatePlayerTrackMetadata } from '../lib/player.svelte';
  import { themeState, setThemePreference, setDepthAura, type ThemePreference } from '../lib/theme.svelte';
  import { loadSession } from '../lib/session.svelte';
  import { navigate } from '../lib/router.svelte';
  import { showToast } from '../lib/toast.svelte';
  import { tr } from '../lib/i18n.svelte';

  type VaultTab = 'vault' | 'byo' | 'clients';
  let tab = $state<VaultTab>('vault');

  let loading = $state(true);
  let errorMsg = $state('');

  type VaultUploadItem = {
    id: string;
    name: string;
    size: number;
    uploaded: number;
    targetLabel: string;
    storageId?: string;
    file?: File;
    speedBps?: number;
    status: 'queued' | 'uploading' | 'indexing' | 'ok' | 'failed' | 'canceled';
    error?: string;
  };

  // Vault state
  let quota = $state<ApiVaultQuota | null>(null);
  let vaultTracks = $state<ApiPlayerTrack[]>([]);
  let vaultFilter = $state<'all' | 'server' | 'byo'>('all');
  let uploadTargetId = $state('');
  let uploadTargetTouched = $state(false);
  let uploadTargetMissing = $state(false);
  let uploadingTargetLabel = $state('');
  let dragOver = $state(false);
  let byoDragOver = $state(false);
  let uploading = $state(false);
  let uploadItems = $state<VaultUploadItem[]>([]);
  let activeUploadAbort: AbortController | null = null;
  let activeUploadItemId: string | null = null;
  let activeVaultUploadId: string | null = null;
  let cancelAllRequested = false;
  const autoClearTimers = new Map<string, ReturnType<typeof setTimeout>>();
  let deleteTrackTarget = $state<ApiPlayerTrack | null>(null);
  let editTrackTarget = $state<ApiPlayerTrack | null>(null);
  let editTitle = $state('');
  let editArtist = $state('');
  let editAlbum = $state('');
  let editAlbumArtist = $state('');
  let editTrackNo = $state('');
  let editSaving = $state(false);
  let editError = $state('');
  let confirmBulkDelete = $state(false);
  let bulkDeleting = $state(false);
  let selectedIds = $state<string[]>([]);
  let bulkVisibility = $state<'private' | 'public_stream' | 'public_download'>('private');
  let visBusy = $state(false);
  let confirmPublicDownload = $state(false);
  let vaultSearch = $state('');
  let serverVaultCount = $derived(vaultTracks.filter((t) => !t.storage_id).length);
  let byoVaultCount = $derived(vaultTracks.filter((t) => Boolean(t.storage_id)).length);
  let filteredVaultTracks = $derived.by(() => {
    const q = vaultSearch.trim().toLowerCase();
    return vaultTracks.filter((t) => {
      if (vaultFilter === 'server' && t.storage_id) return false;
      if (vaultFilter === 'byo' && !t.storage_id) return false;
      if (!q) return true;
      return (
        (t.title || '').toLowerCase().includes(q) ||
        (t.artist || '').toLowerCase().includes(q) ||
        (t.album || '').toLowerCase().includes(q) ||
        (t.album_artist || '').toLowerCase().includes(q)
      );
    });
  });
  let vaultSearching = $derived(vaultSearch.trim().length > 0);
  let allSelected = $derived(
    filteredVaultTracks.length > 0 && filteredVaultTracks.every((t) => selectedIds.includes(t.id)),
  );
  let selectedHasBYO = $derived(
    vaultTracks.some((t) => selectedIds.includes(t.id) && Boolean(t.storage_id)),
  );
  $effect(() => {
    if (selectedHasBYO && bulkVisibility === 'public_stream') {
      bulkVisibility = 'private';
    }
  });

  type VaultAlbumFolder = { album: string; tracks: ApiPlayerTrack[] };
  type VaultArtistFolder = { artist: string; albums: VaultAlbumFolder[]; tracks: ApiPlayerTrack[] };

  let expandedArtists = $state<Record<string, boolean>>({});
  let expandedAlbums = $state<Record<string, boolean>>({});
  let searchCollapsedArtists = $state<Record<string, boolean>>({});
  let searchCollapsedAlbums = $state<Record<string, boolean>>({});
  let prevVaultSearch = '';

  $effect(() => {
    const q = vaultSearch.trim();
    if (q !== prevVaultSearch) {
      prevVaultSearch = q;
      searchCollapsedArtists = {};
      searchCollapsedAlbums = {};
      untrack(() => {
        const visible = new Set(filteredVaultTracks.map((t) => t.id));
        selectedIds = selectedIds.filter((id) => visible.has(id));
      });
    }
  });

  function groupVaultFolders(tracks: ApiPlayerTrack[]): VaultArtistFolder[] {
    const byArtist = new Map<string, Map<string, ApiPlayerTrack[]>>();
    for (const t of tracks) {
      const artist = (t.album_artist || t.artist || 'Unknown Artist').trim() || 'Unknown Artist';
      const album = (t.album || tr('Single / No Album', 'Single / Tanpa Album')).trim() || tr('Single / No Album', 'Single / Tanpa Album');
      if (!byArtist.has(artist)) byArtist.set(artist, new Map());
      const byAlbum = byArtist.get(artist)!;
      if (!byAlbum.has(album)) byAlbum.set(album, []);
      byAlbum.get(album)!.push(t);
    }
    return [...byArtist.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([artist, albumsMap]) => {
        const albums = [...albumsMap.entries()]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([album, albumTracks]) => ({ album, tracks: albumTracks }));
        const allTracks = albums.flatMap((a) => a.tracks);
        return { artist, albums, tracks: allTracks };
      });
  }

  let vaultFolders = $derived(groupVaultFolders(filteredVaultTracks));

  function albumKey(artist: string, album: string): string {
    return `${artist}|||${album}`;
  }

  function isArtistExpanded(name: string): boolean {
    return vaultSearching ? !searchCollapsedArtists[name] : Boolean(expandedArtists[name]);
  }

  function isAlbumExpanded(key: string): boolean {
    return vaultSearching ? !searchCollapsedAlbums[key] : Boolean(expandedAlbums[key]);
  }

  function toggleArtist(name: string) {
    if (vaultSearching) {
      searchCollapsedArtists = { ...searchCollapsedArtists, [name]: !searchCollapsedArtists[name] };
    } else {
      expandedArtists = { ...expandedArtists, [name]: !expandedArtists[name] };
    }
  }

  function toggleAlbum(key: string) {
    if (vaultSearching) {
      searchCollapsedAlbums = { ...searchCollapsedAlbums, [key]: !searchCollapsedAlbums[key] };
    } else {
      expandedAlbums = { ...expandedAlbums, [key]: !expandedAlbums[key] };
    }
  }

  function groupAllSelected(tracks: ApiPlayerTrack[]): boolean {
    return tracks.length > 0 && tracks.every((t) => selectedIds.includes(t.id));
  }

  function toggleGroup(tracks: ApiPlayerTrack[]) {
    const ids = tracks.map((t) => t.id);
    if (groupAllSelected(tracks)) {
      selectedIds = selectedIds.filter((id) => !ids.includes(id));
    } else {
      selectedIds = [...new Set([...selectedIds, ...ids])];
    }
  }

  function visLabel(v?: string): string {
    if (v === 'public_stream') return 'Stream-only';
    if (v === 'public_download') return tr('Downloadable', 'Boleh download');
    return 'Private';
  }

  function toggleSelect(id: string) {
    selectedIds = selectedIds.includes(id)
      ? selectedIds.filter((x) => x !== id)
      : [...selectedIds, id];
  }

  function toggleSelectAll() {
    const visibleIds = filteredVaultTracks.map((t) => t.id);
    if (allSelected) {
      const drop = new Set(visibleIds);
      selectedIds = selectedIds.filter((id) => !drop.has(id));
    } else {
      selectedIds = [...new Set([...selectedIds, ...visibleIds])];
    }
  }

  let vaultLoadSeq = 0;
  let vaultEditRev = 0;
  let inFlightListReqs = 0;
  const editedTracksById = new Map<string, { rev: number; track: ApiPlayerTrack }>();

  function reconcileEditedTracks(tracks: ApiPlayerTrack[], reqRev: number): ApiPlayerTrack[] {
    if (editedTracksById.size === 0 || reqRev >= vaultEditRev) return tracks;
    return tracks.map((item) => {
      const edited = editedTracksById.get(item.id);
      return edited && edited.rev > reqRev ? edited.track : item;
    });
  }

  function finishListRequest() {
    inFlightListReqs = Math.max(0, inFlightListReqs - 1);
    if (inFlightListReqs === 0) {
      editedTracksById.clear();
    }
  }

  async function reloadVaultTracksOnly() {
    const seq = ++vaultLoadSeq;
    const reqRev = vaultEditRev;
    inFlightListReqs += 1;
    try {
      const tRes = await api.listVaultTracks({ limit: 200 });
      if (seq !== vaultLoadSeq) return;
      vaultTracks = reconcileEditedTracks(tRes.tracks ?? [], reqRev);
      if (activeByoId) {
        await loadActiveByoTracks(activeByoId);
      }
    } finally {
      finishListRequest();
    }
  }

  function requestApplyVisibility() {
    if (selectedIds.length === 0 || visBusy) return;
    if (selectedHasBYO && bulkVisibility === 'public_stream') {
      bulkVisibility = 'private';
      showToast(tr('BYO R2 tracks only support Private or Public download.', 'Lagu di BYO R2 hanya mendukung Private atau Public download.'), 'error');
      return;
    }
    if (bulkVisibility === 'public_download') {
      confirmPublicDownload = true;
      return;
    }
    void applyVisibility(bulkVisibility);
  }

  async function applyVisibility(visibility: 'private' | 'public_stream' | 'public_download') {
    if (selectedIds.length === 0 || visBusy) return;
    visBusy = true;
    try {
      const res = await api.setVaultVisibility(selectedIds, visibility);
      showToast(tr(`${res.updated} tracks updated to ${visLabel(res.visibility)}.`, `${res.updated} track diubah ke ${visLabel(res.visibility)}.`), 'success');
      selectedIds = [];
      confirmPublicDownload = false;
      await reloadVaultTracksOnly();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to update visibility.', 'Gagal mengubah visibilitas.'), 'error');
    } finally {
      visBusy = false;
    }
  }

  // BYO R2 state
  let byoActive = $state(false);
  let byoStorages = $state<ApiBYOStorage[]>([]);
  let activeByoId = $state('');
  let byoBucketTracks = $state<ApiPlayerTrack[]>([]);
  let byoBucketTotal = $state(0);
  let byoBucketOffset = $state(0);
  let byoLoadedFor = $state('');
  let byoTracksLoading = $state(false);
  let byoLoadingMore = $state(false);
  let byoLoadSeq = 0;
  let showByoGuide = $state(false);
  let byoLabel = $state('');
  let byoEndpoint = $state('');
  let byoBucket = $state('');
  let byoRegion = $state('auto');
  let byoPrefix = $state('');
  let byoAccessKey = $state('');
  let byoSecretKey = $state('');
  let byoSaving = $state(false);
  let byoTestingId = $state('');
  let byoJob = $state<ApiIndexJob | null>(null);
  let byoPollTimer: ReturnType<typeof setInterval> | null = null;
  let serverQuotaEmpty = $derived(
    Boolean(quota && !quota.quota_unlimited && quota.quota_bytes <= 0),
  );
  let activeByoStorage = $derived(
    byoStorages.find((s) => s.id === activeByoId) ?? null,
  );
  let selectedUploadByo = $derived(
    uploadTargetId ? (byoStorages.find((s) => s.id === uploadTargetId) ?? null) : null,
  );
  let activeByoTracks = $derived(
    byoLoadedFor === activeByoId || byoTracksLoading
      ? byoBucketTracks
      : vaultTracks.filter((t) => t.storage_id === activeByoId),
  );
  let activeByoCount = $derived(
    activeByoStorage?.track_count !== undefined
      ? activeByoStorage.track_count
      : byoLoadedFor === activeByoId
        ? byoBucketTotal
        : activeByoTracks.length,
  );
  let activeByoBytes = $derived(
    activeByoStorage?.used_bytes !== undefined
      ? activeByoStorage.used_bytes
      : activeByoTracks.reduce((sum, t) => sum + (t.size_bytes || 0), 0),
  );
  let hasVerifiedByo = $derived(byoStorages.some((s) => s.status === 'verified'));

  function storageLabelFor(id: string): string {
    if (!id) return tr('Server Vault', 'Vault Server');
    const found = byoStorages.find((s) => s.id === id);
    return found ? `BYO R2 · ${found.label || found.bucket}` : 'BYO R2';
  }

  function preferredByoId(storages: ApiBYOStorage[]): string {
    return storages.find((s) => s.status === 'verified')?.id ?? storages[0]?.id ?? '';
  }

  function verifiedByoId(storages: ApiBYOStorage[]): string {
    return storages.find((s) => s.status === 'verified')?.id ?? '';
  }

  function setVaultFilter(next: 'all' | 'server' | 'byo') {
    if (vaultFilter === next) return;
    vaultFilter = next;
    selectedIds = [];
  }

  async function loadActiveByoTracks(id: string, append = false) {
    const seq = ++byoLoadSeq;
    if (!id) {
      byoBucketTracks = [];
      byoBucketTotal = 0;
      byoBucketOffset = 0;
      byoLoadedFor = '';
      byoTracksLoading = false;
      byoLoadingMore = false;
      return;
    }
    const offset = append ? byoBucketOffset : 0;
    const reqRev = vaultEditRev;
    inFlightListReqs += 1;
    if (append) {
      byoLoadingMore = true;
    } else {
      byoTracksLoading = true;
      byoBucketTracks = [];
      byoBucketTotal = 0;
      byoBucketOffset = 0;
    }
    try {
      const res = await api.listVaultTracks({ storage_id: id, limit: 200, offset });
      if (seq !== byoLoadSeq || activeByoId !== id) return;
      const page = reconcileEditedTracks(res.tracks ?? [], reqRev);
      byoBucketTracks = append ? [...byoBucketTracks, ...page] : page;
      byoBucketTotal = typeof res.total === 'number' ? res.total : byoBucketTracks.length;
      byoBucketOffset = offset + page.length;
      byoLoadedFor = id;
    } catch {
      if (seq !== byoLoadSeq || activeByoId !== id) return;
      if (!append) {
        const fallback = vaultTracks.filter((t) => t.storage_id === id);
        byoBucketTracks = fallback;
        byoBucketTotal = fallback.length;
        byoBucketOffset = fallback.length;
        byoLoadedFor = id;
      }
    } finally {
      finishListRequest();
      if (seq === byoLoadSeq && activeByoId === id) {
        byoTracksLoading = false;
        byoLoadingMore = false;
      }
    }
  }

  function selectActiveByo(id: string) {
    activeByoId = id;
    void loadActiveByoTracks(id);
  }

  // Clients & Credentials state
  let subsonic = $state<ApiSubsonicTokenStatus | null>(null);
  let revealedSubPass = $state('');
  let subBusy = $state(false);
  let apiTokens = $state<ApiPersonalToken[]>([]);
  let newTokenName = $state('');
  let revealedApiToken = $state('');
  let tokenBusy = $state(false);

  let usedPct = $derived(
    quota ? (quota.quota_unlimited ? 0 : pct(quota.used_bytes, Math.max(1, quota.quota_bytes))) : 0,
  );
  let subsonicServerUrl = $derived(
    apiBase() || (typeof window !== 'undefined' ? window.location.origin : ''),
  );

  async function loadAll() {
    const seq = ++vaultLoadSeq;
    const reqRev = vaultEditRev;
    inFlightListReqs += 1;
    loading = true;
    errorMsg = '';
    try {
      const [qRes, tRes, bRes, sRes, tokRes] = await Promise.all([
        api.getVaultQuota(),
        api.listVaultTracks({ limit: 200 }),
        api.listBYOStorages(),
        api.getSubsonicToken(),
        api.listApiTokens(),
      ]);
      if (seq !== vaultLoadSeq) return;
      quota = qRes;
      vaultTracks = reconcileEditedTracks(tRes.tracks ?? [], reqRev);
      byoActive = bRes.byo_active;
      byoStorages = bRes.storages ?? [];
      subsonic = sRes;
      apiTokens = tokRes.tokens ?? [];

      const validByoIds = new Set(byoStorages.map((s) => s.id));
      if (!activeByoId || !validByoIds.has(activeByoId)) {
        activeByoId = preferredByoId(byoStorages);
      }
      if (uploadTargetId && (!byoActive || !validByoIds.has(uploadTargetId))) {
        uploadTargetId = '';
        uploadTargetMissing = true;
        uploadTargetTouched = true;
        showToast(tr('The previously selected BYO R2 bucket is no longer available. Choose a new upload destination.', 'Bucket BYO R2 yang sebelumnya dipilih sudah tidak tersedia. Pilih tujuan unggah baru.'), 'warning');
      }
      if (
        !uploadTargetTouched &&
        !uploadTargetId &&
        byoActive &&
        !qRes.quota_unlimited &&
        qRes.quota_bytes <= 0
      ) {
        uploadTargetId = verifiedByoId(byoStorages);
      }
      if (activeByoId) {
        void loadActiveByoTracks(activeByoId);
      } else {
        void loadActiveByoTracks('');
      }
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to load Personal Vault.', 'Gagal memuat Vault Pribadi.');
    } finally {
      finishListRequest();
      loading = false;
    }
  }

  $effect(() => {
    void loadAll();
    return () => {
      if (byoPollTimer) {
        clearInterval(byoPollTimer);
        byoPollTimer = null;
      }
      for (const timer of autoClearTimers.values()) {
        clearTimeout(timer);
      }
      autoClearTimers.clear();
    };
  });

  function clearAutoClearTimer(id: string) {
    const existing = autoClearTimers.get(id);
    if (existing) {
      clearTimeout(existing);
      autoClearTimers.delete(id);
    }
  }

  function scheduleAutoClear(id: string) {
    clearAutoClearTimer(id);
    const timer = setTimeout(() => {
      autoClearTimers.delete(id);
      uploadItems = uploadItems.filter((it) => !(it.id === id && it.status === 'ok'));
    }, 5000);
    autoClearTimers.set(id, timer);
  }

  function cancelVaultUploads() {
    cancelAllRequested = true;
    if (activeUploadAbort) {
      activeUploadAbort.abort();
      activeUploadAbort = null;
    }
    if (activeVaultUploadId) {
      void api.cancelVaultUpload(activeVaultUploadId).catch(() => {});
      activeVaultUploadId = null;
    }
    activeUploadItemId = null;
    for (const item of uploadItems) {
      if (item.status === 'queued' || item.status === 'uploading') {
        item.status = 'canceled';
      }
    }
  }

  function cancelUploadItem(id: string) {
    const item = uploadItems.find((it) => it.id === id);
    if (!item || item.status === 'indexing') return;
    if (item.status === 'ok' || item.status === 'failed' || item.status === 'canceled') {
      clearAutoClearTimer(id);
      uploadItems = uploadItems.filter((it) => it.id !== id);
      return;
    }
    item.status = 'canceled';
    if (activeUploadItemId === id) {
      if (activeUploadAbort) {
        activeUploadAbort.abort();
        activeUploadAbort = null;
      }
      if (activeVaultUploadId) {
        void api.cancelVaultUpload(activeVaultUploadId).catch(() => {});
        activeVaultUploadId = null;
      }
      activeUploadItemId = null;
    }
  }

  function clearFinishedUploads() {
    for (const it of uploadItems) {
      if (it.status !== 'queued' && it.status !== 'uploading' && it.status !== 'indexing') {
        clearAutoClearTimer(it.id);
      }
    }
    uploadItems = uploadItems.filter((it) => it.status === 'queued' || it.status === 'uploading' || it.status === 'indexing');
  }

  function retryUploadItem(id: string) {
    if (uploading) {
      showToast(tr('Wait for the current upload to finish or cancel it first.', 'Tunggu unggahan sebelumnya selesai atau batalkan dulu.'), 'warning');
      return;
    }
    const item = uploadItems.find((it) => it.id === id);
    if (!item?.file) return;
    const retryFile = item.file;
    const retryTarget = item.storageId ?? '';
    uploadItems = uploadItems.filter((it) => it.id !== id);
    void uploadFiles([retryFile], retryTarget);
  }

  function uploadItemPercent(item: VaultUploadItem): number {
    if (item.status === 'ok') return 100;
    if (item.status === 'indexing') return 99;
    if (item.size <= 0) return 0;
    return Math.min(99, Math.round((item.uploaded * 100) / item.size));
  }

  function formatSpeed(bps?: number): string {
    if (!bps || bps <= 0) return '';
    if (bps >= 1024 * 1024) {
      return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
    }
    return `${Math.round(bps / 1024)} KB/s`;
  }

  function uploadItemLabel(item: VaultUploadItem): string {
    switch (item.status) {
      case 'queued':
        return tr('Queued', 'Antre');
      case 'uploading': {
        const spd = formatSpeed(item.speedBps);
        return spd
          ? tr(`Uploading ${uploadItemPercent(item)}% · ${spd}`, `Mengunggah ${uploadItemPercent(item)}% · ${spd}`)
          : tr(`Uploading ${uploadItemPercent(item)}%`, `Mengunggah ${uploadItemPercent(item)}%`);
      }
      case 'indexing':
        return tr('Indexing & saving...', 'Mengindeks & menyimpan...');
      case 'ok':
        return tr('Done', 'Selesai');
      case 'canceled':
        return tr('Cancelled', 'Dibatalkan');
      case 'failed':
        return item.error || tr('Failed', 'Gagal');
    }
  }

  async function uploadFiles(files: FileList | File[], explicitTargetId?: string) {
    if (uploading) {
      showToast(tr('Wait for the current upload to finish or cancel it first.', 'Tunggu unggahan sebelumnya selesai atau batalkan dulu.'), 'warning');
      return;
    }
    const list = Array.from(files).filter((f) =>
      /\.(flac|m4a|mp4|mp3|ogg|opus|wav)$/i.test(f.name),
    );
    if (list.length === 0) {
      showToast(tr('Choose supported audio files (FLAC, M4A, MP3, Opus, OGG, WAV).', 'Pilih berkas audio yang didukung (FLAC, M4A, MP3, Opus, OGG, WAV).'), 'warning');
      return;
    }
    const targetStorageId = explicitTargetId !== undefined ? explicitTargetId : uploadTargetId;
    if (explicitTargetId === undefined && uploadTargetMissing) {
      showToast(tr('Choose a new upload destination first.', 'Pilih tujuan unggah baru terlebih dahulu.'), 'warning');
      return;
    }
    if (targetStorageId && !byoActive) {
      showToast(tr('BYO R2 is not enabled for this account.', 'Fitur BYO R2 belum aktif pada akun ini.'), 'error');
      return;
    }
    if (targetStorageId && !byoStorages.some((s) => s.id === targetStorageId)) {
      showToast(tr('BYO R2 bucket not found.', 'Bucket BYO R2 tidak ditemukan.'), 'error');
      return;
    }
    const targetLabel = storageLabelFor(targetStorageId);
    uploadingTargetLabel = targetLabel;
    uploading = true;
    const queueEntries: Array<{ file: File; item: VaultUploadItem }> = list.map((f, idx) => ({
      file: f,
      item: {
        id: `${Date.now()}-${idx}-${f.name}`,
        name: f.name,
        size: f.size,
        uploaded: 0,
        targetLabel,
        storageId: targetStorageId,
        file: f,
        status: 'queued',
      },
    }));
    uploadItems = [...queueEntries.map((e) => e.item), ...uploadItems.filter((it) => it.status !== 'ok')];

    let okCount = 0;
    let failCount = 0;
    cancelAllRequested = false;
    try {
      for (let i = 0; i < queueEntries.length; i++) {
        if (cancelAllRequested) break;
        const { file } = queueEntries[i];
        const target = uploadItems.find((it) => it.id === queueEntries[i].item.id);
        if (!target || target.status === 'canceled') continue;

        target.status = 'uploading';
        target.uploaded = 0;
        const ctrl = new AbortController();
        activeUploadAbort = ctrl;
        activeUploadItemId = target.id;
        let myUploadId: string | null = null;

        try {
          const init = await api.initVaultUpload({
            filename: file.name,
            size_bytes: file.size,
            storage_id: targetStorageId || undefined,
          });
          myUploadId = init.upload_id;
          activeVaultUploadId = init.upload_id;
          if (ctrl.signal.aborted) {
            throw new DOMException('Aborted', 'AbortError');
          }
          const chunkSize = Math.min(init.chunk_size || 4 * 1024 * 1024, 4 * 1024 * 1024);
          let offset = 0;
          let speedSampleBytes = 0;
          let speedSampleAt = performance.now();

          while (offset < file.size) {
            if (ctrl.signal.aborted) {
              throw new DOMException('Aborted', 'AbortError');
            }
            const slice = file.slice(offset, Math.min(file.size, offset + chunkSize));
            const baseOffset = offset;
            let chunkDone = false;
            let lastChunkErr: unknown = null;
            for (let attempt = 0; attempt < 3; attempt++) {
              if (ctrl.signal.aborted) {
                throw new DOMException('Aborted', 'AbortError');
              }
              try {
                await api.uploadVaultChunk(init.upload_id, offset, slice, {
                  signal: ctrl.signal,
                  onProgress: (loaded) => {
                    const nextBytes = Math.min(file.size, baseOffset + loaded);
                    target.uploaded = nextBytes;
                    const now = performance.now();
                    const dtMs = now - speedSampleAt;
                    if (dtMs >= 350 && nextBytes > speedSampleBytes) {
                      const inst = ((nextBytes - speedSampleBytes) * 1000) / dtMs;
                      target.speedBps = target.speedBps ? target.speedBps * 0.6 + inst * 0.4 : inst;
                      speedSampleBytes = nextBytes;
                      speedSampleAt = now;
                    }
                  },
                });
                chunkDone = true;
                break;
              } catch (chunkErr) {
                if (chunkErr instanceof DOMException && chunkErr.name === 'AbortError') {
                  throw chunkErr;
                }
                if (
                  chunkErr instanceof ApiError &&
                  chunkErr.status === 409 &&
                  chunkErr.code === 'offset mismatch' &&
                  chunkErr.received === baseOffset + slice.size
                ) {
                  chunkDone = true;
                  break;
                }
                const retryable =
                  !(chunkErr instanceof ApiError) ||
                  chunkErr.status === 0 ||
                  chunkErr.status === 408 ||
                  (chunkErr.status === 409 && chunkErr.code === 'upload busy') ||
                  chunkErr.status >= 500;
                lastChunkErr = chunkErr;
                if (!retryable || attempt === 2) break;
                target.uploaded = baseOffset;
                target.speedBps = 0;
                speedSampleBytes = baseOffset;
                speedSampleAt = performance.now();
                await new Promise((res) => setTimeout(res, 500 * (attempt + 1)));
              }
            }
            if (!chunkDone) throw lastChunkErr;
            offset += slice.size;
            target.uploaded = Math.min(file.size, offset);
          }

          target.speedBps = 0;
          target.status = 'indexing';
          await api.completeVaultUpload(init.upload_id);
          if (activeVaultUploadId === myUploadId) activeVaultUploadId = null;
          myUploadId = null;
          target.uploaded = file.size;
          target.file = undefined;
          target.status = 'ok';
          scheduleAutoClear(target.id);
          okCount++;
        } catch (err) {
          if (myUploadId) {
            void api.cancelVaultUpload(myUploadId).catch(() => {});
            if (activeVaultUploadId === myUploadId) activeVaultUploadId = null;
          }
          if (err instanceof DOMException && err.name === 'AbortError') {
            target.speedBps = 0;
            target.status = 'canceled';
            if (cancelAllRequested) break;
            continue;
          }
          target.speedBps = 0;
          target.status = 'failed';
          target.error = err instanceof ApiError ? err.detail || err.message : tr('Upload failed', 'Unggahan gagal');
          failCount++;
        } finally {
          if (activeUploadAbort === ctrl) activeUploadAbort = null;
          if (activeUploadItemId === target.id) activeUploadItemId = null;
        }
      }

      if (okCount > 0) {
        showToast(tr(`${okCount} files uploaded & indexed to ${targetLabel}.`, `${okCount} berkas berhasil diunggah & diindeks ke ${targetLabel}.`), 'success');
        await loadAll();
        void loadSession();
      } else if (failCount > 0) {
        showToast(tr(`${failCount} files failed to upload to ${targetLabel}.`, `${failCount} berkas gagal diunggah ke ${targetLabel}.`), 'error');
      }
    } finally {
      uploading = false;
      uploadingTargetLabel = '';
      cancelAllRequested = false;
      activeUploadAbort = null;
      activeUploadItemId = null;
      activeVaultUploadId = null;
    }
  }

  function onDrop(ev: DragEvent) {
    ev.preventDefault();
    dragOver = false;
    if (uploading) {
      showToast(tr('Wait for the current upload to finish or cancel it first.', 'Tunggu unggahan sebelumnya selesai atau batalkan dulu.'), 'warning');
      return;
    }
    if (ev.dataTransfer?.files?.length) {
      void uploadFiles(ev.dataTransfer.files);
    }
  }

  function onByoDrop(ev: DragEvent) {
    ev.preventDefault();
    byoDragOver = false;
    if (uploading) {
      showToast(tr('Wait for the current upload to finish or cancel it first.', 'Tunggu unggahan sebelumnya selesai atau batalkan dulu.'), 'warning');
      return;
    }
    if (ev.dataTransfer?.files?.length && activeByoId) {
      void uploadFiles(ev.dataTransfer.files, activeByoId);
    }
  }

  function onFilePick(ev: Event) {
    const inp = ev.currentTarget as HTMLInputElement;
    if (inp.files?.length) {
      void uploadFiles(inp.files);
      inp.value = '';
    }
  }

  function onByoFilePick(ev: Event) {
    const inp = ev.currentTarget as HTMLInputElement;
    if (inp.files?.length && activeByoId) {
      void uploadFiles(inp.files, activeByoId);
      inp.value = '';
    }
  }

  function openEditTrack(track: ApiPlayerTrack) {
    editTrackTarget = track;
    editTitle = track.title ?? '';
    editArtist = track.artist ?? '';
    editAlbum = track.album ?? '';
    editAlbumArtist = track.album_artist ?? '';
    editTrackNo = track.track_no && track.track_no > 0 ? String(track.track_no) : '';
    editError = '';
  }

  function closeEditTrack() {
    if (editSaving) return;
    editTrackTarget = null;
    editError = '';
  }

  async function submitEditTrack(ev: SubmitEvent) {
    ev.preventDefault();
    if (!editTrackTarget || editSaving) return;
    const target = editTrackTarget;
    const title = editTitle.trim();
    const artist = editArtist.trim();
    const album = editAlbum.trim();
    const albumArtist = editAlbumArtist.trim();
    const trackNoRaw = editTrackNo.trim();

    if (!title) {
      editError = tr('Track title is required.', 'Judul lagu wajib diisi.');
      return;
    }
    if ([...title].length > 300) {
      editError = tr('Track title must be at most 300 characters.', 'Judul lagu maksimal 300 karakter.');
      return;
    }
    if (!artist) {
      editError = tr('Artist name is required.', 'Nama artis wajib diisi.');
      return;
    }
    if ([...artist].length > 300) {
      editError = tr('Artist name must be at most 300 characters.', 'Nama artis maksimal 300 karakter.');
      return;
    }
    if ([...album].length > 300) {
      editError = tr('Album name must be at most 300 characters.', 'Nama album maksimal 300 karakter.');
      return;
    }
    if ([...albumArtist].length > 300) {
      editError = tr('Album Artist must be at most 300 characters.', 'Album Artist maksimal 300 karakter.');
      return;
    }

    let trackNo: number | undefined;
    if (trackNoRaw) {
      if (!/^\d+$/.test(trackNoRaw)) {
        editError = tr('Track number must be a positive whole number.', 'Nomor track harus berupa angka bulat positif.');
        return;
      }
      const parsed = Number.parseInt(trackNoRaw, 10);
      if (!Number.isFinite(parsed) || parsed < 1 || parsed > 9999) {
        editError = tr('Track number must be between 1 and 9999.', 'Nomor track harus antara 1 dan 9999.');
        return;
      }
      trackNo = parsed;
    }

    const patch: {
      title?: string;
      artist?: string;
      album?: string;
      album_artist?: string;
      track_no?: number | null;
    } = { title, artist, album };

    const prevArtist = (target.artist ?? '').trim();
    const prevAlbumArtist = (target.album_artist ?? '').trim();
    if (
      albumArtist !== prevAlbumArtist ||
      (albumArtist !== '' && albumArtist !== prevArtist)
    ) {
      patch.album_artist = albumArtist;
    }
    if (trackNo !== undefined) {
      patch.track_no = trackNo;
    } else if (target.track_no && target.track_no > 0) {
      patch.track_no = null;
    }

    editSaving = true;
    editError = '';
    try {
      const res = await api.updateVaultTrack(target.id, patch);
      const nextTrack: ApiPlayerTrack = res?.track
        ? res.track
        : {
            ...target,
            title,
            artist,
            album,
            album_artist:
              patch.album_artist !== undefined
                ? patch.album_artist || undefined
                : artist !== prevArtist
                  ? artist
                  : target.album_artist,
            track_no: patch.track_no === null ? undefined : (trackNo ?? target.track_no),
          };
      const nextRev = ++vaultEditRev;
      if (inFlightListReqs > 0) {
        editedTracksById.set(nextTrack.id, { rev: nextRev, track: nextTrack });
      }
      vaultTracks = vaultTracks.map((item) => (item.id === target.id ? nextTrack : item));
      byoBucketTracks = byoBucketTracks.map((item) => (item.id === target.id ? nextTrack : item));
      updatePlayerTrackMetadata(nextTrack);
      editTrackTarget = null;
      showToast(tr('Vault track metadata updated.', 'Metadata track Vault diperbarui.'), 'success');
    } catch (err) {
      editError = err instanceof ApiError ? err.detail || err.message : tr('Failed to update track metadata.', 'Gagal memperbarui metadata track.');
    } finally {
      editSaving = false;
    }
  }

  async function confirmDeleteVaultTrack() {
    if (!deleteTrackTarget) return;
    const id = deleteTrackTarget.id;
    deleteTrackTarget = null;
    try {
      await api.deleteVaultTracks([id]);
      showToast(tr('Private track deleted and quota updated.', 'Track pribadi dihapus & kuota diperbarui.'), 'info');
      await loadAll();
      void loadSession();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to delete track.', 'Gagal menghapus track.'), 'error');
    }
  }

  async function confirmDeleteSelectedVaultTracks() {
    if (selectedIds.length === 0 || bulkDeleting) return;
    bulkDeleting = true;
    const ids = [...selectedIds];
    const deletedIds = new Set<string>();
    confirmBulkDelete = false;
    let deleted = 0;
    try {
      for (let i = 0; i < ids.length; i += 100) {
        const batch = ids.slice(i, i + 100);
        const res = await api.deleteVaultTracks(batch);
        deleted += res.deleted ?? 0;
        for (const id of batch) deletedIds.add(id);
      }
      selectedIds = selectedIds.filter((id) => !deletedIds.has(id));
      showToast(tr(`${deleted} private tracks deleted and quota updated.`, `${deleted} track pribadi dihapus & kuota diperbarui.`), 'info');
      await loadAll();
      void loadSession();
    } catch (err) {
      if (deletedIds.size > 0) {
        selectedIds = selectedIds.filter((id) => !deletedIds.has(id));
        const detail = err instanceof ApiError ? err.detail || err.message : tr('Failed to delete some tracks.', 'Gagal menghapus sebagian track.');
        showToast(tr(`${deleted} tracks deleted, then stopped: ${detail}`, `${deleted} track dihapus, lalu berhenti: ${detail}`), 'warning');
        await loadAll();
        void loadSession();
      } else {
        showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to delete selected tracks.', 'Gagal menghapus track terpilih.'), 'error');
      }
    } finally {
      bulkDeleting = false;
    }
  }

  async function handleSaveBYO(ev: SubmitEvent) {
    ev.preventDefault();
    if (byoSaving) return;
    byoSaving = true;
    try {
      await api.putBYOStorage({
        label: byoLabel.trim() || byoBucket.trim(),
        endpoint: byoEndpoint.trim(),
        bucket: byoBucket.trim(),
        region: byoRegion.trim() || 'auto',
        prefix: byoPrefix.trim(),
        access_key: byoAccessKey.trim(),
        secret_key: byoSecretKey.trim(),
      });
      byoLabel = '';
      byoEndpoint = '';
      byoBucket = '';
      byoPrefix = '';
      byoAccessKey = '';
      byoSecretKey = '';
      showToast(tr('BYO R2 credentials saved encrypted with AES-256-GCM.', 'Kredensial BYO R2 disimpan terenkripsi AES-256-GCM.'), 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to save BYO R2.', 'Gagal menyimpan BYO R2.'), 'error');
    } finally {
      byoSaving = false;
    }
  }

  async function handleTestBYO(id: string) {
    byoTestingId = id;
    try {
      await api.testBYOStorage(id);
      showToast(tr('BYO R2 bucket connection verified.', 'Koneksi ke bucket BYO R2 berhasil diverifikasi.'), 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('BYO R2 connection failed.', 'Koneksi BYO R2 gagal.'), 'error');
    } finally {
      byoTestingId = '';
    }
  }

  async function handleSyncBYO(id: string) {
    try {
      const res = await api.syncBYOStorage(id);
      byoJob = res.job;
      showToast(tr('BYO R2 bucket sync started.', 'Sinkronisasi bucket BYO R2 dimulai.'), 'info');
      if (byoPollTimer) clearInterval(byoPollTimer);
      byoPollTimer = setInterval(async () => {
        if (!byoJob) return;
        try {
          const latest = await api.getBYOJob(byoJob.id);
          byoJob = latest;
          if (latest.status !== 'running') {
            if (byoPollTimer) clearInterval(byoPollTimer);
            byoPollTimer = null;
            showToast(tr(`BYO sync finished (${latest.ok} succeeded).`, `Sinkronisasi BYO selesai (${latest.ok} berhasil).`), 'success');
            await loadAll();
          }
        } catch {
          if (byoPollTimer) clearInterval(byoPollTimer);
          byoPollTimer = null;
        }
      }, 1500);
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to start BYO sync.', 'Gagal memulai sync BYO.'), 'error');
    }
  }

  async function handleCancelBYOJob() {
    if (!byoJob) return;
    try {
      byoJob = await api.cancelBYOJob(byoJob.id);
      showToast(tr('BYO sync cancellation requested.', 'Permintaan pembatalan sync BYO dikirim.'), 'info');
    } catch {
      showToast(tr('Failed to cancel BYO sync.', 'Gagal membatalkan sync BYO.'), 'error');
    }
  }

  async function handleDeleteBYO(id: string) {
    try {
      await api.deleteBYOStorage(id);
      showToast(tr('BYO R2 connection removed.', 'Koneksi BYO R2 dihapus.'), 'info');
      await loadAll();
    } catch {
      showToast(tr('Failed to remove BYO R2 configuration.', 'Gagal menghapus konfigurasi BYO R2.'), 'error');
    }
  }

  async function handleGenerateSubsonic() {
    subBusy = true;
    try {
      const res = await api.createSubsonicToken();
      revealedSubPass = res.app_password;
      showToast(tr('New OpenSubsonic App Password created. Copy it now.', 'App Password OpenSubsonic baru dibuat. Salin sekarang!'), 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to create App Password.', 'Gagal membuat App Password.'), 'error');
    } finally {
      subBusy = false;
    }
  }

  async function handleDeleteSubsonic() {
    subBusy = true;
    try {
      await api.deleteSubsonicToken();
      revealedSubPass = '';
      showToast(tr('OpenSubsonic access revoked.', 'Akses OpenSubsonic dicabut.'), 'info');
      await loadAll();
    } finally {
      subBusy = false;
    }
  }

  async function handleCreateApiToken(ev: SubmitEvent) {
    ev.preventDefault();
    const name = newTokenName.trim();
    if (!name || tokenBusy) return;
    tokenBusy = true;
    try {
      const res = await api.createApiToken(name);
      revealedApiToken = res.plain;
      newTokenName = '';
      showToast(tr('Native API token created. Save it now — it will not be shown again.', 'Token API Native dibuat. Simpan sekarang — tidak tampil dua kali.'), 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to create token.', 'Gagal membuat token.'), 'error');
    } finally {
      tokenBusy = false;
    }
  }

  async function handleRevokeApiToken(id: string) {
    try {
      await api.revokeApiToken(id);
      showToast(tr('Token revoked.', 'Token dicabut.'), 'info');
      await loadAll();
    } catch {
      showToast(tr('Failed to revoke token.', 'Gagal mencabut token.'), 'error');
    }
  }

  async function copyText(val: string, label: string) {
    try {
      await navigator.clipboard.writeText(val);
      showToast(tr(`${label} copied to clipboard.`, `${label} disalin ke papan klip.`), 'success');
    } catch {
      showToast(tr('Failed to copy automatically.', 'Gagal menyalin otomatis.'), 'warning');
    }
  }

  function selectTheme(pref: ThemePreference) {
    setThemePreference(pref);
  }
</script>

<AppShell nav="saya" active="vault">
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-md">Vault</h1>
    </div>
    <button type="button" class="btn btn--secondary" onclick={() => navigate('/app/saya/key')}>
      <Icon name="vpn_key" size={15} />
      <span>Addon Key</span>
    </button>
  </div>

  <div class="scope-strip">
    <div class="tactile-segment" role="group" aria-label={tr('Vault menu', 'Menu Vault')}>
      <button
        type="button"
        class="tactile-segment__btn tactile-segment__btn--vault"
        aria-pressed={tab === 'vault'}
        onclick={() => (tab = 'vault')}
      >
        <Icon name="cloud" size={15} />
        <span>{tr('Personal Vault', 'Vault Pribadi')}</span>
      </button>
      <button
        type="button"
        class="tactile-segment__btn"
        aria-pressed={tab === 'byo'}
        onclick={() => (tab = 'byo')}
      >
        <Icon name="folder" size={15} />
        <span>BYO R2</span>
      </button>
      <button
        type="button"
        class="tactile-segment__btn"
        aria-pressed={tab === 'clients'}
        onclick={() => (tab = 'clients')}
      >
        <Icon name="radio" size={15} />
        <span>OpenSubsonic</span>
      </button>
    </div>
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if loading}
    <div class="loading-shell">{tr('Loading Vault details...', 'Memuat informasi Vault...')}</div>
  {:else if tab === 'vault'}
    <div class="vault-mode-hint">
      <span><strong>{tr('Personal Vault (Server)', 'Vault Pribadi (Server)')}</strong>: {tr('uses your tier quota on the server R2 bucket and supports Private, Stream-only, and Public download.', 'memakai kuota tier di R2 server, mendukung Private, Stream-only, dan Public download.')}</span>
      <span><strong>BYO R2</strong>: {tr('uses your own Cloudflare R2 bucket without consuming server quota (Private or Public download).', 'memakai bucket Cloudflare R2 milikmu sendiri tanpa memakan kuota server (Private atau Public download).')}</span>
    </div>

    <section class="card stack gap-16">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;">
        <h2 class="t-title-md">
          {#if selectedUploadByo}
            {tr('BYO R2 usage', 'Pemakaian BYO R2')} · {selectedUploadByo.label || selectedUploadByo.bucket}
          {:else}
            {tr('Storage quota', 'Kuota penyimpanan')} · Tier {quota?.tier_name ?? (quota?.tier ?? 'free').toUpperCase()}
          {/if}
        </h2>
        <span class="track-spec-text track-spec-text--vault">
          {#if selectedUploadByo}
            {formatBytes(selectedUploadByo.used_bytes ?? 0)} · {tr('No server quota', 'Tanpa kuota server')}
          {:else}
            {formatBytes(quota?.used_bytes ?? 0)} / {quota?.quota_unlimited ? tr('Unlimited', 'Tanpa batas') : formatBytes(quota?.quota_bytes ?? 0)} · {byoActive ? tr('BYO R2 enabled', 'BYO R2 aktif') : tr('BYO R2 locked', 'BYO R2 terkunci')}
          {/if}
        </span>
      </div>

      <div class="stack gap-6">
        <div style="display:flex;justify-content:space-between;gap:8px;flex-wrap:wrap;">
          {#if selectedUploadByo}
            <span class="t-label-sm muted">
              {tr(
                `${selectedUploadByo.track_count ?? 0} files in this bucket · ${serverVaultCount} Server Vault files (${formatBytes(quota?.used_bytes ?? 0)})`,
                `${selectedUploadByo.track_count ?? 0} file di bucket ini · ${serverVaultCount} file Vault server (${formatBytes(quota?.used_bytes ?? 0)})`,
              )}
            </span>
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">BYO R2</span>
          {:else}
            <span class="t-label-sm muted">{tr(`${serverVaultCount} Server Vault files · ${byoVaultCount} BYO R2 files`, `${serverVaultCount} file Vault server · ${byoVaultCount} file BYO R2`)}</span>
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">{usedPct}%</span>
          {/if}
        </div>
        {#if !selectedUploadByo}
          <progress
            class="quota-progress"
            value={usedPct}
            max={100}
            aria-label={tr(`Quota usage ${usedPct}%`, `Pemakaian kuota ${usedPct}%`)}
          ></progress>
        {/if}
      </div>

      {#if byoActive && byoStorages.length > 0}
        <div class="vault-target-row">
          <label class="t-label-sm muted" for="vault-upload-target">{tr('Upload destination', 'Tujuan unggah')}</label>
          <select
            id="vault-upload-target"
            class="input vault-target-select"
            value={uploadTargetId}
            disabled={uploading}
            onchange={(e) => {
              uploadTargetId = (e.currentTarget as HTMLSelectElement).value;
              uploadTargetTouched = true;
              uploadTargetMissing = false;
            }}
          >
            <option value="">
              {tr('Server Vault', 'Vault Server')} ({quota?.quota_unlimited ? tr('Unlimited', 'Tanpa batas') : tr(`${formatBytes(quota?.remaining_bytes ?? 0)} left`, `sisa ${formatBytes(quota?.remaining_bytes ?? 0)}`)})
            </option>
            {#each byoStorages as st (st.id)}
              <option value={st.id}>BYO R2 · {st.label || st.bucket} ({st.bucket})</option>
            {/each}
          </select>
        </div>
      {/if}

      {#if uploadTargetMissing}
        <div class="vault-quota-warning">
          <p class="t-body-md">
            {tr('The previously selected BYO R2 bucket has been removed or is unavailable. Choose a new upload destination before uploading more files.', 'Bucket BYO R2 yang sebelumnya dipilih sudah dihapus atau tidak tersedia. Pilih tujuan unggah baru sebelum mengunggah file berikutnya.')}
          </p>
        </div>
      {/if}

      {#if serverQuotaEmpty && !uploadTargetId && !uploadTargetMissing}
        <div class="vault-quota-warning">
          <p class="t-body-md">
            {tr('Server Vault quota on this plan is', 'Kuota Vault server pada paket ini adalah')} <strong>0 B</strong>.
            {#if byoActive && hasVerifiedByo}
              {tr('Choose a', 'Pilih tujuan unggah')} <strong>BYO R2</strong> {tr('destination above or open the BYO R2 tab.', 'di atas atau buka tab BYO R2.')}
            {:else if byoActive && byoStorages.length > 0}
              {tr('No BYO R2 bucket is', 'Belum ada bucket BYO R2 berstatus')} <strong>verified</strong>{tr(' yet. Open the', '. Buka tab')} <strong>BYO R2</strong> {tr('tab and click', 'lalu klik')} <strong>{tr('Test Connection', 'Uji Koneksi')}</strong> {tr('first.', 'terlebih dahulu.')}
            {:else if byoActive}
              {tr('Connect your own Cloudflare R2 bucket in the', 'Hubungkan bucket Cloudflare R2 milikmu di tab')} <strong>BYO R2</strong> {tr('tab to start uploading.', 'untuk mulai mengunggah.')}
            {:else}
              {tr('Upgrade your plan to add Server Vault quota or unlock BYO R2.', 'Upgrade paket untuk menambah kuota Vault server atau mengaktifkan BYO R2.')}
            {/if}
          </p>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            {#if byoActive}
              <button type="button" class="btn btn--secondary btn--sm" onclick={() => (tab = 'byo')}>
                {tr('Open BYO R2 tab', 'Buka tab BYO R2')}
              </button>
            {/if}
            <button type="button" class="btn btn--ghost btn--sm" onclick={() => navigate('/app/paket')}>
              {tr('View Plans', 'Lihat Paket')}
            </button>
          </div>
        </div>
      {/if}

      <label
        class="vault-dropzone"
        class:vault-dropzone--drag={dragOver}
        ondragover={(e) => { e.preventDefault(); dragOver = true; }}
        ondragleave={() => (dragOver = false)}
        ondrop={onDrop}
      >
        <input
          type="file"
          multiple
          accept=".flac,.m4a,.mp4,.mp3,.ogg,.opus,.wav,audio/*"
          style="display:none;"
          disabled={uploading}
          onchange={onFilePick}
        />
        <span style="color:var(--vault);">
          <Icon name="upload" size={22} />
        </span>
        <strong class="t-title-md">
          {uploading
            ? tr(`Uploading to ${uploadingTargetLabel || storageLabelFor(uploadTargetId)}...`, `Sedang mengunggah ke ${uploadingTargetLabel || storageLabelFor(uploadTargetId)}...`)
            : tr(`Drop FLAC, ALAC, MP3, or WAV files into ${storageLabelFor(uploadTargetId)}`, `Tarik file FLAC, ALAC, MP3, atau WAV ke ${storageLabelFor(uploadTargetId)}`)}
        </strong>
        <p class="t-label-sm muted">
          {tr('4 MiB chunked upload · real-time progress per file ·', 'Upload 4 MiB chunk · progres realtime per berkas ·')} {uploadTargetId ? tr('uses no server quota', 'tanpa memakan kuota server') : tr('private to your account', 'privat per akun')}
        </p>
      </label>

      {#if uploadItems.length > 0}
        <div class="stack gap-8">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">
            <span class="t-label-sm muted">
              {tr(`Upload queue (${uploadItems.filter((it) => it.status === 'ok').length}/${uploadItems.length} complete)`, `Antrean unggahan (${uploadItems.filter((it) => it.status === 'ok').length}/${uploadItems.length} selesai)`)}
            </span>
            <div style="display:flex;gap:8px;">
              {#if uploading}
                <button type="button" class="btn btn--ghost btn--sm" onclick={cancelVaultUploads}>
                  {tr('Cancel all', 'Batalkan semua')}
                </button>
              {:else}
                <button type="button" class="btn btn--ghost btn--sm" onclick={clearFinishedUploads}>
                  {tr('Clear list', 'Bersihkan daftar')}
                </button>
              {/if}
            </div>
          </div>
          {#each uploadItems as item (item.id)}
            {@const pctVal = uploadItemPercent(item)}
            <div class="stack gap-6" style="padding:10px 12px;border-radius:12px;background:var(--surface-low);border:1px solid var(--border);">
              <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;">
                <span class="t-label-md" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">
                  {item.name} · <span class="muted">{item.targetLabel}</span>
                </span>
                <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
                  <span
                    class="t-label-sm"
                    style="white-space:nowrap;font-family:var(--font-mono);color:{item.status === 'failed' ? 'var(--error)' : item.status === 'ok' ? 'var(--vault)' : 'var(--ink-soft)'};"
                  >
                    {uploadItemLabel(item)} · {formatBytes(item.uploaded)} / {formatBytes(item.size)}
                  </span>
                  {#if !uploading && (item.status === 'failed' || item.status === 'canceled') && item.file}
                    <button type="button" class="btn btn--secondary btn--sm" onclick={() => retryUploadItem(item.id)}>
                      {tr('Retry', 'Coba lagi')}
                    </button>
                  {/if}
                  {#if item.status !== 'indexing'}
                    <button type="button" class="btn btn--ghost btn--sm" onclick={() => cancelUploadItem(item.id)}>
                      {item.status === 'queued' || item.status === 'uploading' ? tr('Cancel', 'Batal') : tr('Remove', 'Hapus')}
                    </button>
                  {/if}
                </div>
              </div>
              <progress
                class="quota-progress"
                value={pctVal}
                max={100}
                aria-label={`${item.name} ${pctVal}%`}
              ></progress>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section class="card">
      <div class="card__head">
        <div class="card__text">
          <h2 class="t-title-lg">{tr('Manage Vault', 'Kelola Vault')} ({filteredVaultTracks.length})</h2>
          <p class="t-body-md muted">{tr('Select tracks (or all), then choose private, stream-only, or downloadable.', 'Pilih track (atau semua), lalu tentukan privat, stream-only, atau boleh diunduh.')}</p>
        </div>
        <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;width:100%;">
          <div class="vault-search-wrap">
            <span class="vault-search-icon" aria-hidden="true"><Icon name="search" size={16} /></span>
            <input
              type="search"
              class="input vault-search-input"
              aria-label={tr('Search Vault tracks', 'Cari track Vault')}
              placeholder={tr('Search title, artist, album…', 'Cari judul, artis, album…')}
              bind:value={vaultSearch}
            />
            {#if vaultSearch}
              <button
                type="button"
                class="vault-search-clear"
                aria-label={tr('Clear Vault search', 'Hapus pencarian Vault')}
                onclick={() => (vaultSearch = '')}
              >
                <Icon name="close" size={14} />
              </button>
            {/if}
          </div>
          <div class="tactile-segment" role="group" aria-label={tr('Vault source filter', 'Filter sumber Vault')}>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={vaultFilter === 'all'}
              onclick={() => setVaultFilter('all')}
            >
              <span>{tr('All', 'Semua')} ({vaultTracks.length})</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={vaultFilter === 'server'}
              onclick={() => setVaultFilter('server')}
            >
              <span>{tr('Server Vault', 'Vault Server')} ({serverVaultCount})</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={vaultFilter === 'byo'}
              onclick={() => setVaultFilter('byo')}
            >
              <span>BYO R2 ({byoVaultCount})</span>
            </button>
          </div>
          {#if filteredVaultTracks.length > 0}
            <label class="t-label-sm" style="display:flex;align-items:center;gap:8px;cursor:pointer;margin-left:auto;">
              <input type="checkbox" checked={allSelected} onchange={toggleSelectAll} />
              <span>{tr('Select all', 'Pilih semua')}</span>
            </label>
          {/if}
        </div>
      </div>
      {#if selectedIds.length > 0}
        <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-bottom:12px;padding:10px 12px;border-radius:12px;background:var(--surface-low);border:1px solid var(--border);">
          <span class="t-label-sm muted">{tr(`${selectedIds.length} selected`, `${selectedIds.length} dipilih`)}</span>
          <label class="t-label-sm muted" for="bulk-visibility">{tr('Visibility', 'Visibilitas')}</label>
          <select id="bulk-visibility" class="input" style="max-width:220px" bind:value={bulkVisibility} disabled={visBusy}>
            <option value="private">{tr('Private (hidden)', 'Private (sembunyikan)')}</option>
            {#if !selectedHasBYO}
              <option value="public_stream">{tr('Public — stream-only', 'Publik — stream-only')}</option>
            {/if}
            <option value="public_download">{tr('Public — downloadable', 'Publik — boleh download')}</option>
          </select>
          <button type="button" class="btn btn--secondary btn--sm" disabled={visBusy || bulkDeleting} onclick={requestApplyVisibility}>
            {tr('Apply', 'Terapkan')}
          </button>
          <button type="button" class="btn btn--danger btn--sm" disabled={visBusy || bulkDeleting} onclick={() => (confirmBulkDelete = true)}>
            {bulkDeleting ? tr('Deleting...', 'Menghapus...') : tr(`Delete selected (${selectedIds.length})`, `Hapus terpilih (${selectedIds.length})`)}
          </button>
          <button type="button" class="btn btn--ghost btn--sm" disabled={visBusy || bulkDeleting} onclick={() => (selectedIds = [])}>
            {tr('Cancel', 'Batal')}
          </button>
          {#if selectedHasBYO}
            <span class="t-label-sm muted" style="flex-basis:100%;">
              {tr('Stream-only is unavailable for BYO R2 tracks (use Private or Public downloadable).', 'Stream-only tidak tersedia untuk lagu BYO R2 (gunakan Private atau Publik boleh download).')}
            </span>
          {/if}
        </div>
      {/if}
      {#if filteredVaultTracks.length === 0}
        <p class="muted">
          {#if vaultSearching}
            {tr(`No tracks match "${vaultSearch.trim()}".`, `Tidak ada track yang cocok dengan "${vaultSearch.trim()}".`)}
          {:else if vaultFilter === 'byo'}
            {tr('No files in BYO R2 yet. Upload or index a bucket from the BYO R2 tab.', 'Belum ada file di BYO R2. Unggah atau indeks bucket dari tab BYO R2.')}
          {:else if vaultFilter === 'server'}
            {tr('No files in your Server Vault yet.', 'Belum ada file di Vault Server.')}
          {:else}
            {tr('No private tracks yet.', 'Belum ada track pribadi.')}
          {/if}
        </p>
      {:else}
        <div class="vault-tree">
          {#each vaultFolders as ag (ag.artist)}
            {@const artistOpen = isArtistExpanded(ag.artist)}
            <div class="vault-folder">
              <div class="vault-folder__row vault-folder__row--artist">
                <input
                  type="checkbox"
                  aria-label={tr(`Select all tracks by ${ag.artist}`, `Pilih semua lagu ${ag.artist}`)}
                  checked={groupAllSelected(ag.tracks)}
                  onchange={() => toggleGroup(ag.tracks)}
                />
                <button
                  type="button"
                  class="vault-folder__toggle"
                  aria-expanded={artistOpen}
                  onclick={() => toggleArtist(ag.artist)}
                >
                  <Icon name={artistOpen ? 'folder_open' : 'folder'} size={17} />
                  <span class="vault-folder__name">{ag.artist}</span>
                  <span class="t-label-sm muted">{ag.albums.length} {tr(ag.albums.length === 1 ? 'album' : 'albums', 'album')} · {ag.tracks.length} {tr(ag.tracks.length === 1 ? 'track' : 'tracks', 'lagu')}</span>
                </button>
              </div>

              {#if artistOpen}
                {#each ag.albums as al (al.album)}
                  {@const akey = albumKey(ag.artist, al.album)}
                  {@const albumOpen = isAlbumExpanded(akey)}
                  <div class="vault-folder__album">
                    <div class="vault-folder__row vault-folder__row--album">
                      <input
                        type="checkbox"
                        aria-label={tr(`Select album ${al.album}`, `Pilih album ${al.album}`)}
                        checked={groupAllSelected(al.tracks)}
                        onchange={() => toggleGroup(al.tracks)}
                      />
                      <button
                        type="button"
                        class="vault-folder__toggle"
                        aria-expanded={albumOpen}
                        onclick={() => toggleAlbum(akey)}
                      >
                        <Icon name={albumOpen ? 'folder_open' : 'folder'} size={16} />
                        <span class="vault-folder__name">{al.album}</span>
                        <span class="t-label-sm muted">{al.tracks.length} {tr(al.tracks.length === 1 ? 'track' : 'tracks', 'lagu')}</span>
                      </button>
                    </div>

                    {#if albumOpen}
                      <div class="vault-folder__tracks">
                        {#each al.tracks as t (t.id)}
                          <div class="vault-track">
                            <input
                              type="checkbox"
                              aria-label={tr(`Select ${t.title}`, `Pilih ${t.title}`)}
                              checked={selectedIds.includes(t.id)}
                              onchange={() => toggleSelect(t.id)}
                            />
                            <button type="button" class="track-row__meta" onclick={() => void playTrack(t, vaultTracks)}>
                              <div class="track-row__title">{t.title}</div>
                              <div class="track-row__sub">
                                {formatBytes(t.size_bytes)} · {visLabel(t.visibility)}
                              </div>
                            </button>
                            <span class="track-spec-text track-spec-text--vault track-row__spec-col">
                              {t.storage_id ? 'BYO R2' : formatAudioBadge(t)}
                            </span>
                            <span class="track-row__dur">{formatDuration(t.duration)}</span>
                            <div class="track-row__actions">
                              <button
                                type="button"
                                class="tactile-icon-btn"
                                aria-label={tr(`Play ${t.title}`, `Putar ${t.title}`)}
                                onclick={() => void playTrack(t, vaultTracks)}
                              >
                                <Icon name="play" size={16} />
                              </button>
                              <button
                                type="button"
                                class="tactile-icon-btn"
                                aria-label={tr(`Edit metadata for ${t.title}`, `Edit metadata ${t.title}`)}
                                onclick={() => openEditTrack(t)}
                              >
                                <Icon name="edit" size={16} />
                              </button>
                              <button
                                type="button"
                                class="tactile-icon-btn"
                                aria-label={tr(`Delete ${t.title}`, `Hapus ${t.title}`)}
                                onclick={() => (deleteTrackTarget = t)}
                              >
                                <Icon name="delete" size={16} />
                              </button>
                            </div>
                          </div>
                        {/each}
                      </div>
                    {/if}
                  </div>
                {/each}
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </section>
  {:else if tab === 'byo'}
    <div class="vault-mode-hint">
      <span><strong>BYO R2</strong> {tr('stores audio in your own Cloudflare R2 bucket without consuming server quota.', 'menyimpan audio di bucket Cloudflare R2 milikmu sendiri — tidak mengurangi kuota server.')}</span>
      <span>{tr('Audio streams directly via signed URLs from your bucket. Visibility supports', 'Audio di-stream langsung lewat URL bertanda tangan dari bucketmu. Visibilitas hanya')} <strong>Private</strong> {tr('or', 'atau')} <strong>Public download</strong>.</span>
    </div>

    {#if !byoActive}
      <Alert
        kind="warning"
        text={tr('Bring Your Own Cloudflare R2 (BYO R2) is not enabled on your account yet. Contact an admin to unlock BYO R2.', 'Fitur Bring Your Own Cloudflare R2 (BYO R2) belum diaktifkan pada akunmu. Hubungi admin untuk mengaktifkan unlock BYO R2.')}
      />
    {/if}

    <div class="portal-split">
      <section class="card">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg">{tr('Connected BYO R2 Buckets', 'Bucket BYO R2 Tersambung')}</h2>
            <p class="t-body-md muted">
              {tr('Credentials are encrypted with AES-256-GCM; audio streams directly from your R2 bucket.', 'Kredensial dienkripsi AES-256-GCM; audio di-stream langsung dari bucket R2 milikmu.')}
            </p>
          </div>
        </div>

        {#if byoJob}
          <div class="card" style="padding:14px;margin-bottom:14px;background:var(--lowest);">
            <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;">
              <strong class="t-label-lg">
                Sync BYO: {byoJob.status === 'running' ? `${byoJob.percent ?? 0}%` : byoJob.status}
              </strong>
              {#if byoJob.status === 'running'}
                <button type="button" class="btn btn--secondary" style="padding:4px 10px;font-size:12px;" onclick={handleCancelBYOJob}>
                  {tr('Cancel', 'Batalkan')}
                </button>
              {/if}
            </div>
            <p class="t-label-sm muted" style="margin-top:4px;">
              {tr(`${byoJob.done} of ${byoJob.total} files · ${byoJob.ok} succeeded · ${byoJob.failed} failed`, `${byoJob.done} dari ${byoJob.total} berkas · ${byoJob.ok} berhasil · ${byoJob.failed} gagal`)}
            </p>
          </div>
        {/if}

        {#if byoStorages.length === 0}
          <p class="muted">{tr('No BYO R2 buckets connected yet.', 'Belum ada bucket BYO R2 yang terhubung.')}</p>
        {:else}
          <div class="track-list">
            {#each byoStorages as st (st.id)}
              <div
                class="card"
                style="padding:14px;background:var(--lowest);border-color:{activeByoId === st.id ? 'var(--vault)' : 'var(--border)'};"
              >
                <div style="display:flex;justify-content:space-between;gap:10px;align-items:center;flex-wrap:wrap;">
                  <div>
                    <strong class="t-title-md">{st.label}</strong>
                    <p class="t-label-sm muted">
                      {st.bucket}{st.prefix ? ` / ${st.prefix}` : ''} · {st.track_count ?? 0} {tr('files', 'file')} · {formatBytes(st.used_bytes ?? 0)}
                    </p>
                    <p class="t-label-sm muted" style="font-family:var(--font-mono);font-size:11px;">{st.endpoint}</p>
                  </div>
                  <Badge label={st.status} tone={st.status === 'verified' ? 'success' : 'neutral'} />
                </div>
                <div style="display:flex;gap:8px;margin-top:12px;flex-wrap:wrap;">
                  <button
                    type="button"
                    class="btn btn--secondary"
                    style="padding:7px 12px;font-size:12.5px;"
                    onclick={() => selectActiveByo(st.id)}
                  >
                    <Icon name="upload" size={14} />
                    <span>{activeByoId === st.id ? tr('Selected', 'Terpilih') : tr('Upload & Manage', 'Upload & Kelola')}</span>
                  </button>
                  <button
                    type="button"
                    class="btn btn--secondary"
                    style="padding:7px 12px;font-size:12.5px;"
                    disabled={!byoActive || byoTestingId === st.id}
                    onclick={() => void handleTestBYO(st.id)}
                  >
                    {byoTestingId === st.id ? tr('Testing...', 'Menguji...') : tr('Test Connection', 'Uji Koneksi')}
                  </button>
                  <button
                    type="button"
                    class="btn btn--primary"
                    style="padding:7px 12px;font-size:12.5px;"
                    disabled={!byoActive}
                    onclick={() => void handleSyncBYO(st.id)}
                  >
                    <Icon name="refresh" size={14} />
                    <span>{tr('Index Bucket', 'Indeks Bucket')}</span>
                  </button>
                  <button
                    type="button"
                    class="btn btn--danger"
                    style="padding:7px 12px;font-size:12.5px;margin-left:auto;"
                    onclick={() => void handleDeleteBYO(st.id)}
                  >
                    {tr('Remove', 'Hapus')}
                  </button>
                </div>
              </div>
            {/each}
          </div>
          {#if activeByoTracks.length < activeByoCount}
            <div style="display:flex;justify-content:center;padding-top:8px;">
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                disabled={byoLoadingMore}
                onclick={() => void loadActiveByoTracks(activeByoId, true)}
              >
                {byoLoadingMore
                  ? tr('Loading...', 'Memuat...')
                  : tr(`Load more (${activeByoTracks.length} / ${activeByoCount})`, `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`)}
              </button>
            </div>
          {/if}
        {/if}
      </section>

      <section class="card">
        <div class="card__head" style="align-items:flex-start;gap:12px;flex-wrap:wrap;">
          <div class="card__text">
            <h2 class="t-title-lg">{tr('Connect New R2 Bucket', 'Hubungkan Bucket R2 Baru')}</h2>
            <p class="t-body-md muted">{tr('Use an R2 token scoped to read/write access on a single bucket.', 'Gunakan token R2 dengan hak baca/tulis pada satu bucket khusus.')}</p>
          </div>
          <button
            type="button"
            class="btn btn--secondary btn--sm"
            onclick={() => (showByoGuide = true)}
          >
            <Icon name="key" size={14} />
            <span>{tr('How to get R2 credentials', 'Cara dapat kredensial R2')}</span>
          </button>
        </div>
        <form onsubmit={handleSaveBYO} class="stack gap-16">
          <label class="field">
            <span class="field__label">{tr('Label', 'Label')}</span>
            <input type="text" class="input" placeholder={tr('e.g., Personal Lossless R2', 'Mis. R2 Lossless Pribadi')} bind:value={byoLabel} disabled={!byoActive} />
          </label>
          <label class="field">
            <span class="field__label">{tr('S3 R2 Endpoint (HTTPS)', 'Endpoint S3 R2 (HTTPS)')}</span>
            <input type="url" class="input" placeholder="https://<account_id>.r2.cloudflarestorage.com" bind:value={byoEndpoint} required disabled={!byoActive} />
            <span class="field__hint">{tr('From Cloudflare → R2 → Bucket Settings (or Account Details), without a trailing bucket name.', 'Dari Cloudflare → R2 → Settings bucket (atau Account Details), tanpa nama bucket di belakang.')}</span>
          </label>
          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px;">
            <label class="field">
              <span class="field__label">{tr('Bucket Name', 'Nama Bucket')}</span>
              <input type="text" class="input" placeholder="music-flac" bind:value={byoBucket} required disabled={!byoActive} />
            </label>
            <label class="field">
              <span class="field__label">{tr('Folder Prefix (optional)', 'Prefix folder (opsional)')}</span>
              <input type="text" class="input" placeholder="FLAC" bind:value={byoPrefix} disabled={!byoActive} />
            </label>
          </div>
          <label class="field">
            <span class="field__label">Access Key ID</span>
            <input type="text" class="input" bind:value={byoAccessKey} required disabled={!byoActive} />
            <span class="field__hint">{tr('From R2 → Manage R2 API Tokens → Create API Token (Object Read & Write).', 'Dari R2 → Manage R2 API Tokens → Create API Token (Object Read & Write).')}</span>
          </label>
          <label class="field">
            <span class="field__label">Secret Access Key</span>
            <input type="password" class="input" bind:value={byoSecretKey} required disabled={!byoActive} />
            <span class="field__hint">{tr('Shown once after token creation; do not enter a standard REST API token.', 'Muncul satu kali setelah token dibuat; jangan isi nilai REST API Token biasa.')}</span>
          </label>
          <div class="form-actions">
            <button type="submit" class="btn btn--primary" disabled={!byoActive || byoSaving}>
              {byoSaving ? tr('Saving encrypted...', 'Menyimpan terenkripsi...') : tr('Save BYO R2 Connection', 'Simpan Koneksi BYO R2')}
            </button>
          </div>
        </form>
      </section>
    </div>

    {#if byoStorages.length > 0}
      <section class="card stack gap-16">
        <div class="card__head" style="align-items:center;gap:12px;flex-wrap:wrap;">
          <div class="card__text">
            <h2 class="t-title-lg">
              {tr('Upload & Files in BYO R2', 'Upload & File di BYO R2')}{activeByoStorage ? ` · ${activeByoStorage.label}` : ''}
            </h2>
            <p class="t-body-md muted">
              {tr(`${activeByoCount} indexed tracks · ${formatBytes(activeByoBytes)}`, `${activeByoCount} track terindeks · ${formatBytes(activeByoBytes)}`)}{activeByoTracks.length < activeByoCount ? tr(` (${activeByoTracks.length} loaded)`, ` (${activeByoTracks.length} dimuat)`) : ''} · {tr('uses no server quota', 'tidak memakan kuota server')}
            </p>
          </div>
          {#if byoStorages.length > 1}
            <select
              class="input vault-target-select"
              aria-label={tr('Select BYO R2 bucket', 'Pilih bucket BYO R2')}
              value={activeByoId}
              onchange={(e) => selectActiveByo((e.currentTarget as HTMLSelectElement).value)}
            >
              {#each byoStorages as st (st.id)}
                <option value={st.id}>{st.label} ({st.bucket})</option>
              {/each}
            </select>
          {/if}
        </div>

        <label
          class="vault-dropzone"
          class:vault-dropzone--drag={byoDragOver}
          ondragover={(e) => { e.preventDefault(); byoDragOver = true; }}
          ondragleave={() => (byoDragOver = false)}
          ondrop={onByoDrop}
        >
          <input
            type="file"
            multiple
            accept=".flac,.m4a,.mp4,.mp3,.ogg,.opus,.wav,audio/*"
            style="display:none;"
            disabled={uploading || !byoActive || !activeByoId}
            onchange={onByoFilePick}
          />
          <span style="color:var(--vault);">
            <Icon name="upload" size={22} />
          </span>
          <strong class="t-title-md">
            {uploading
              ? tr(`Uploading to ${uploadingTargetLabel || storageLabelFor(activeByoId)}...`, `Sedang mengunggah ke ${uploadingTargetLabel || storageLabelFor(activeByoId)}...`)
              : tr(`Upload directly to bucket ${activeByoStorage?.bucket ?? 'BYO R2'}`, `Unggah langsung ke bucket ${activeByoStorage?.bucket ?? 'BYO R2'}`)}
          </strong>
          <p class="t-label-sm muted">
            {tr('4 MiB chunked upload straight to your R2 bucket · or click', 'Upload 4 MiB chunk langsung disimpan ke R2 milikmu · atau klik')} <strong>{tr('Index Bucket', 'Indeks Bucket')}</strong> {tr('above for existing files', 'di atas untuk file yang sudah ada')}
          </p>
        </label>

        {#if uploadItems.length > 0}
          <div class="stack gap-8">
            <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">
              <span class="t-label-sm muted">
                {tr(`Upload queue (${uploadItems.filter((it) => it.status === 'ok').length}/${uploadItems.length} complete)`, `Antrean unggahan (${uploadItems.filter((it) => it.status === 'ok').length}/${uploadItems.length} selesai)`)}
              </span>
              <div style="display:flex;gap:8px;">
                {#if uploading}
                  <button type="button" class="btn btn--ghost btn--sm" onclick={cancelVaultUploads}>
                    {tr('Cancel all', 'Batalkan semua')}
                  </button>
                {:else}
                  <button type="button" class="btn btn--ghost btn--sm" onclick={clearFinishedUploads}>
                    {tr('Clear list', 'Bersihkan daftar')}
                  </button>
                {/if}
              </div>
            </div>
            {#each uploadItems as item (item.id)}
              {@const pctVal = uploadItemPercent(item)}
              <div class="stack gap-6" style="padding:10px 12px;border-radius:12px;background:var(--surface-low);border:1px solid var(--border);">
                <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;">
                  <span class="t-label-md" style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">
                    {item.name} · <span class="muted">{item.targetLabel}</span>
                  </span>
                  <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
                    <span
                      class="t-label-sm"
                      style="white-space:nowrap;font-family:var(--font-mono);color:{item.status === 'failed' ? 'var(--error)' : item.status === 'ok' ? 'var(--vault)' : 'var(--ink-soft)'};"
                    >
                      {uploadItemLabel(item)} · {formatBytes(item.uploaded)} / {formatBytes(item.size)}
                    </span>
                    {#if !uploading && (item.status === 'failed' || item.status === 'canceled') && item.file}
                      <button type="button" class="btn btn--secondary btn--sm" onclick={() => retryUploadItem(item.id)}>
                        {tr('Retry', 'Coba lagi')}
                      </button>
                    {/if}
                    {#if item.status !== 'indexing'}
                      <button type="button" class="btn btn--ghost btn--sm" onclick={() => cancelUploadItem(item.id)}>
                        {item.status === 'queued' || item.status === 'uploading' ? tr('Cancel', 'Batal') : tr('Remove', 'Hapus')}
                      </button>
                    {/if}
                  </div>
                </div>
                <progress
                  class="quota-progress"
                  value={pctVal}
                  max={100}
                  aria-label={`${item.name} ${pctVal}%`}
                ></progress>
              </div>
            {/each}
          </div>
          {#if activeByoTracks.length < activeByoCount}
            <div style="display:flex;justify-content:center;padding-top:8px;">
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                disabled={byoLoadingMore}
                onclick={() => void loadActiveByoTracks(activeByoId, true)}
              >
                {byoLoadingMore
                  ? tr('Loading...', 'Memuat...')
                  : tr(`Load more (${activeByoTracks.length} / ${activeByoCount})`, `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`)}
              </button>
            </div>
          {/if}
        {/if}

        {#if byoTracksLoading}
          <p class="muted">{tr('Loading bucket files...', 'Memuat daftar file bucket...')}</p>
        {:else if activeByoTracks.length === 0}
          <p class="muted">{tr('No indexed files in this bucket yet. Upload audio above or click', 'Belum ada file terindeks di bucket ini. Unggah audio di atas atau klik')} <strong>{tr('Index Bucket', 'Indeks Bucket')}</strong>.</p>
        {:else}
          <div class="vault-folder__tracks" style="padding-left:0;border-top:0;">
            {#each activeByoTracks as t (t.id)}
              <div class="vault-track" style="grid-template-columns:minmax(0,1fr) auto auto auto;">
                <button type="button" class="track-row__meta" onclick={() => void playTrack(t, activeByoTracks)}>
                  <div class="track-row__title">{t.title}</div>
                  <div class="track-row__sub">
                    {t.artist} · {formatBytes(t.size_bytes)} · {visLabel(t.visibility)}
                  </div>
                </button>
                <span class="track-spec-text track-spec-text--vault track-row__spec-col">
                  {formatAudioBadge(t)}
                </span>
                <span class="track-row__dur">{formatDuration(t.duration)}</span>
                <div class="track-row__actions">
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={tr(`Play ${t.title}`, `Putar ${t.title}`)}
                    onclick={() => void playTrack(t, activeByoTracks)}
                  >
                    <Icon name="play" size={16} />
                  </button>
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={tr(`Edit metadata for ${t.title}`, `Edit metadata ${t.title}`)}
                    onclick={() => openEditTrack(t)}
                  >
                    <Icon name="edit" size={16} />
                  </button>
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={tr(`Delete ${t.title}`, `Hapus ${t.title}`)}
                    onclick={() => (deleteTrackTarget = t)}
                  >
                    <Icon name="delete" size={16} />
                  </button>
                </div>
              </div>
            {/each}
          </div>
          {#if activeByoTracks.length < activeByoCount}
            <div style="display:flex;justify-content:center;padding-top:8px;">
              <button
                type="button"
                class="btn btn--secondary btn--sm"
                disabled={byoLoadingMore}
                onclick={() => void loadActiveByoTracks(activeByoId, true)}
              >
                {byoLoadingMore
                  ? tr('Loading...', 'Memuat...')
                  : tr(`Load more (${activeByoTracks.length} / ${activeByoCount})`, `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`)}
              </button>
            </div>
          {/if}
        {/if}
      </section>
    {/if}
  {:else}
    <!-- OpenSubsonic tab, Native API Tokens & 3-state theme settings -->
    <div class="portal-split">
      <section class="card">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg">OpenSubsonic (Symfonium / Feishin / Amperfy)</h2>
            <p class="t-body-md muted">
              {tr('Use the dedicated App Password below (not your web login password) to sign in from OpenSubsonic clients.', 'Gunakan App Password khusus di bawah ini (bukan kata sandi login web) untuk masuk dari klien OpenSubsonic.')}
            </p>
          </div>
        </div>

        <div class="stack gap-16">
          <div>
            <span class="t-label-sm muted">{tr('OpenSubsonic Server URL', 'URL Server OpenSubsonic')}</span>
            <div class="credential-box" style="margin-top:4px;">
              <span>{subsonicServerUrl}</span>
              <button type="button" class="tactile-icon-btn" aria-label={tr('Copy server URL', 'Salin URL server')} onclick={() => void copyText(subsonicServerUrl, tr('Server URL', 'URL Server'))}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          </div>

          <div>
            <span class="t-label-sm muted">Username</span>
            <div class="credential-box" style="margin-top:4px;">
              <span>{subsonic?.username ?? '-'}</span>
              <button type="button" class="tactile-icon-btn" aria-label={tr('Copy username', 'Salin username')} onclick={() => void copyText(subsonic?.username ?? '', 'Username')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          </div>

          {#if revealedSubPass}
            <Alert kind="success" text={tr('Save this App Password now. It will not be displayed again after you leave this page.', 'Simpan App Password ini sekarang. Setelah keluar halaman, sandi tidak akan ditampilkan lagi.')} />
            <div class="credential-box">
              <span>{revealedSubPass}</span>
              <button type="button" class="tactile-icon-btn" aria-label={tr('Copy App Password', 'Salin App Password')} onclick={() => void copyText(revealedSubPass, 'App Password')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          {/if}

          <div class="form-actions">
            <button type="button" class="btn btn--primary" disabled={subBusy} onclick={() => void handleGenerateSubsonic()}>
              <Icon name="key" size={15} />
              <span>{subsonic?.configured ? tr('Rotate App Password', 'Putar Ulang App Password') : tr('Create App Password', 'Buat App Password')}</span>
            </button>
            {#if subsonic?.configured}
              <button type="button" class="btn btn--danger" disabled={subBusy} onclick={() => void handleDeleteSubsonic()}>
                {tr('Revoke Access', 'Cabut Akses')}
              </button>
            {/if}
          </div>
        </div>
      </section>

      <div class="stack gap-24">
        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">{tr('Appearance Theme', 'Tema Tampilan')}</h2>
              <p class="t-body-md muted">
                {tr('Choose Dark Matte Warm Hi-Fi Hardware, Light Retro Sage/Silver, or follow your system preference.', 'Pilih Dark Matte Warm Hi-Fi Hardware, Light Retro Sage/Silver, atau ikuti sistem.')}
              </p>
            </div>
          </div>
          <div class="tactile-segment" role="group" aria-label={tr('Appearance theme preference', 'Preferensi tema tampilan')}>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={themeState.preference === 'system'}
              onclick={() => selectTheme('system')}
            >
              <span>{tr('System', 'Sistem')} ({themeState.resolved === 'dark' ? tr('Dark', 'Gelap') : tr('Light', 'Terang')})</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={themeState.preference === 'dark'}
              onclick={() => selectTheme('dark')}
            >
              <Icon name="dark_mode" size={14} />
              <span>{tr('Dark Hi-Fi', 'Gelap Hi-Fi')}</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={themeState.preference === 'light'}
              onclick={() => selectTheme('light')}
            >
              <Icon name="light_mode" size={14} />
              <span>Retro Sage</span>
            </button>
          </div>

          <div class="vault-pref-row">
            <div>
              <p class="t-title-md">{tr('Player depth aura', 'Latar kedalaman pemutar')}</p>
              <p class="t-label-sm muted">{tr('Ambient artwork glow behind the Main Player.', 'Pendaran warna sampul lembut di belakang Main Player.')}</p>
            </div>
            <div class="tactile-segment" role="group" aria-label={tr('Player depth aura', 'Latar kedalaman pemutar')}>
              <button
                type="button"
                class="tactile-segment__btn"
                aria-pressed={themeState.depthAura}
                onclick={() => setDepthAura(true)}
              >
                <span>{tr('On', 'Aktif')}</span>
              </button>
              <button
                type="button"
                class="tactile-segment__btn"
                aria-pressed={!themeState.depthAura}
                onclick={() => setDepthAura(false)}
              >
                <span>{tr('Off', 'Nonaktif')}</span>
              </button>
            </div>
          </div>
        </section>

        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">{tr('Native API Tokens', 'Token API Native')} (<code>bks_pat_*</code>)</h2>
              <p class="t-body-md muted">
                {tr('Used by the native', 'Dipakai oleh aplikasi native')} <code>banksal-player</code> {tr('app and OpenSubsonic', 'dan autentikasi')} <code>apiKey</code> {tr('authentication.', 'OpenSubsonic.')}
              </p>
            </div>
          </div>

          {#if revealedApiToken}
            <div class="credential-box" style="margin-bottom:12px;">
              <span>{revealedApiToken}</span>
              <button type="button" class="tactile-icon-btn" aria-label={tr('Copy token', 'Salin token')} onclick={() => void copyText(revealedApiToken, tr('API Token', 'Token API'))}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          {/if}

          <form onsubmit={handleCreateApiToken} style="display:flex;gap:8px;margin-bottom:12px;">
            <input type="text" class="input" placeholder={tr('Device name (e.g., Linux Laptop)', 'Nama perangkat (mis. Laptop Linux)')} bind:value={newTokenName} required />
            <button type="submit" class="btn btn--primary" disabled={tokenBusy || !newTokenName.trim()}>
              {tr('Create', 'Buat')}
            </button>
          </form>

          {#if apiTokens.length > 0}
            <div class="track-list">
              {#each apiTokens as tok (tok.id)}
                <div class="track-row" style="grid-template-columns:minmax(0,1fr) auto;">
                  <div class="track-row__meta">
                    <div class="track-row__title">{tok.name}</div>
                    <div class="track-row__sub">
                      {tok.revoked_at ? tr('Revoked', 'Dicabut') : tr('Active', 'Aktif')} · scope: {tok.scopes}
                    </div>
                  </div>
                  {#if !tok.revoked_at}
                    <button type="button" class="btn btn--secondary" style="padding:5px 10px;font-size:12px;" onclick={() => void handleRevokeApiToken(tok.id)}>
                      {tr('Revoke', 'Cabut')}
                    </button>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </section>
      </div>
    </div>
  {/if}

  <ModalDialog
    open={showByoGuide}
    title={tr('How to Get Cloudflare R2 Credentials', 'Cara Mendapatkan Kredensial Cloudflare R2')}
    subtitle={tr('Follow these 4 steps to fill in Endpoint, Access Key ID, and Secret Access Key.', 'Ikuti 4 langkah ini untuk mengisi Endpoint, Access Key ID, dan Secret Access Key.')}
    icon="key"
    onClose={() => (showByoGuide = false)}
  >
    <div class="r2-guide">
      <ol class="r2-guide__steps">
        <li>
          <strong>{tr('Create an R2 bucket', 'Buat bucket R2')}</strong>
          <p>{tr('Open Cloudflare Dashboard →', 'Buka Cloudflare Dashboard →')} <strong>R2 Object Storage</strong> → <strong>Create bucket</strong>. {tr('Copy the bucket name (e.g.,', 'Salin nama bucket (mis.')} <code>music-flac</code>) {tr('into', 'ke kolom')} <strong>{tr('Bucket Name', 'Nama Bucket')}</strong>.</p>
        </li>
        <li>
          <strong>{tr('Get the S3 R2 API Endpoint', 'Ambil API Endpoint S3 R2')}</strong>
          <p>{tr('Open', 'Buka')} <strong>R2 Object Storage</strong> → {tr('bucket', '')} <strong>Settings</strong> {tr('(or the', 'bucket (atau panel kanan')} <em>Account Details</em>{tr(' sidebar). Copy your', '). Salin')} <strong>Account ID</strong> {tr('or domain portion from', 'atau bagian domain dari')} <strong>S3 API</strong> {tr('in this format:', 'dengan format:')}</p>
          <code class="r2-guide__code">https://&lt;account_id&gt;.r2.cloudflarestorage.com</code>
          <p class="muted">{tr('Do not include the bucket name or a trailing slash.', 'Jangan sertakan nama bucket atau garis miring tambahan di belakangnya.')}</p>
        </li>
        <li>
          <strong>{tr('Create an R2 API Token (Access Key ID & Secret Access Key)', 'Buat R2 API Token (Access Key ID & Secret Access Key)')}</strong>
          <p>{tr('Open', 'Buka')} <strong>R2 Object Storage</strong> → {tr('click', 'klik')} <strong>Manage R2 API Tokens</strong> → <strong>Create API Token</strong>:</p>
          <ul>
            <li>Permissions: <strong>Object Read &amp; Write</strong></li>
            <li>Specify bucket(s): {tr('choose', 'pilih')} <strong>Apply to specific buckets only</strong> → {tr('select your music bucket', 'pilih bucket musikmu')}</li>
            <li>{tr('Once created, Cloudflare shows', 'Setelah dibuat, Cloudflare menampilkan')} <strong>Access Key ID</strong> {tr('and', 'dan')} <strong>Secret Access Key</strong> {tr('only once. Copy both (do not use the', 'hanya satu kali. Salin keduanya (jangan gunakan kolom')} <em>Token value</em>{tr(' field).', ').')}</li>
          </ul>
        </li>
        <li>
          <strong>{tr('Save & verify', 'Simpan & verifikasi')}</strong>
          <p>{tr('Click', 'Klik')} <strong>{tr('Save BYO R2 Connection', 'Simpan Koneksi BYO R2')}</strong>, {tr('then click', 'lalu klik')} <strong>{tr('Test Connection', 'Uji Koneksi')}</strong>. {tr('Once the status turns', 'Setelah status berubah menjadi')} <code>verified</code>, {tr('you can upload straight from', 'kamu bisa langsung mengunggah dari bagian')} <strong>{tr('Upload & Files in BYO R2', 'Upload & File di BYO R2')}</strong> {tr('or click', 'atau klik')} <strong>{tr('Index Bucket', 'Indeks Bucket')}</strong> {tr('for existing files.', 'untuk file yang sudah ada.')}</p>
        </li>
      </ol>
      <div class="r2-guide__actions">
        <a
          class="btn btn--primary btn--sm"
          href="https://dash.cloudflare.com/"
          target="_blank"
          rel="noopener noreferrer"
        >
          {tr('Open Cloudflare Dashboard', 'Buka Cloudflare Dashboard')}
        </a>
        <button type="button" class="btn btn--secondary btn--sm" onclick={() => (showByoGuide = false)}>
          {tr('Got it', 'Mengerti')}
        </button>
      </div>
    </div>
  </ModalDialog>

  <ModalDialog
    open={Boolean(editTrackTarget)}
    title={tr('Edit Track Metadata', 'Edit Metadata Track')}
    subtitle={tr('Changes are saved immediately to your Vault and re-group album folders.', 'Perubahan langsung tersimpan ke Vault dan mengelompokkan ulang folder album.')}
    icon="edit"
    dismissible={!editSaving}
    onClose={closeEditTrack}
  >
    <form onsubmit={submitEditTrack} novalidate class="stack gap-16">
      {#if editError}
        <Alert kind="error" text={editError} />
      {/if}
      <label class="field">
        <span class="field__label">{tr('Title', 'Judul')}</span>
        <input type="text" class="input" maxlength={300} bind:value={editTitle} disabled={editSaving} required />
      </label>
      <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px;">
        <label class="field">
          <span class="field__label">{tr('Artist', 'Artis')}</span>
          <input type="text" class="input" maxlength={300} bind:value={editArtist} disabled={editSaving} required />
        </label>
        <label class="field">
          <span class="field__label">{tr('Album', 'Album')}</span>
          <input type="text" class="input" maxlength={300} bind:value={editAlbum} disabled={editSaving} />
        </label>
      </div>
      <div style="display:grid;grid-template-columns:1fr 120px;gap:10px;">
        <div class="field">
          <label class="field__label" for="edit-track-album-artist">{tr('Album Artist (optional)', 'Album Artist (opsional)')}</label>
          <input
            id="edit-track-album-artist"
            type="text"
            class="input"
            maxlength={300}
            placeholder={tr('e.g., Various Artists', 'Mis. Various Artists')}
            aria-describedby="edit-track-album-artist-hint"
            bind:value={editAlbumArtist}
            disabled={editSaving}
          />
          <span id="edit-track-album-artist-hint" class="field__hint">{tr('Optional for collaborations or compilations so all tracks stay in one album folder.', 'Opsional untuk album kolaborasi/kompilasi agar seluruh track tetap satu folder album.')}</span>
        </div>
        <label class="field">
          <span class="field__label">{tr('Track No.', 'No. Track')}</span>
          <input
            type="text"
            inputmode="numeric"
            class="input"
            placeholder="1"
            bind:value={editTrackNo}
            disabled={editSaving}
          />
        </label>
      </div>
      <div class="form-actions" style="justify-content:flex-end;">
        <button type="button" class="btn btn--secondary" disabled={editSaving} onclick={closeEditTrack}>
          {tr('Cancel', 'Batal')}
        </button>
        <button type="submit" class="btn btn--primary" disabled={editSaving}>
          {editSaving ? tr('Saving...', 'Menyimpan...') : tr('Save metadata', 'Simpan metadata')}
        </button>
      </div>
    </form>
  </ModalDialog>

  <ConfirmDialog
    open={confirmPublicDownload}
    title={tr('Change to Public (downloadable)?', 'Ubah ke Publik (boleh download)?')}
    message={tr(
      `${selectedIds.length} tracks will become public and anyone can download the original files. Make sure you have permission to share them.`,
      `Sebanyak ${selectedIds.length} track akan terbuka untuk publik dan siapa pun dapat mengunduh file aslinya. Pastikan Anda berhak membagikan file ini.`,
    )}
    confirmLabel={tr('Yes, make public', 'Ya, buka untuk publik')}
    busy={visBusy}
    destructive
    onConfirm={() => void applyVisibility('public_download')}
    onCancel={() => (confirmPublicDownload = false)}
  />

  <ConfirmDialog
    open={Boolean(deleteTrackTarget)}
    title={tr('Delete private track?', 'Hapus track pribadi?')}
    message={tr(
      `"${deleteTrackTarget?.title ?? ''}" will be deleted from your Personal Vault and your storage quota will be restored.`,
      `Berkas "${deleteTrackTarget?.title ?? ''}" akan dihapus dari Vault Pribadi dan kuota penyimpanan akan dikembalikan.`,
    )}
    confirmLabel={tr('Delete Permanently', 'Hapus Permanen')}
    destructive
    onConfirm={confirmDeleteVaultTrack}
    onCancel={() => (deleteTrackTarget = null)}
  />

  <ConfirmDialog
    open={confirmBulkDelete}
    title={tr(`Delete ${selectedIds.length} selected tracks?`, `Hapus ${selectedIds.length} track terpilih?`)}
    message={tr('All selected tracks will be permanently deleted from your Vault/BYO R2 and your quota will be updated.', 'Seluruh track yang dipilih akan dihapus permanen dari Vault/BYO R2 dan kuota akan diperbarui.')}
    confirmLabel={tr('Delete All Selected', 'Hapus Semua Terpilih')}
    destructive
    onConfirm={confirmDeleteSelectedVaultTracks}
    onCancel={() => (confirmBulkDelete = false)}
  />
</AppShell>

<style>
  .vault-mode-hint {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px 14px;
    border-radius: 12px;
    border: 1px solid var(--border);
    background: var(--surface-low, rgba(255, 255, 255, 0.03));
    color: var(--soft);
    font-size: 12.5px;
    line-height: 1.45;
  }
  .vault-mode-hint strong {
    color: var(--ink);
  }
  .vault-target-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .vault-target-select {
    max-width: 340px;
    min-width: 220px;
  }
  .vault-quota-warning {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 12px 14px;
    border-radius: 12px;
    border: 1px solid var(--warning-40, rgba(245, 185, 66, 0.4));
    background: var(--warning-c, rgba(245, 185, 66, 0.12));
    color: var(--on-warning, var(--ink));
  }
  .field__hint {
    font-size: 11.5px;
    line-height: 1.4;
    color: var(--soft);
  }
  .r2-guide {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .r2-guide__steps {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding-left: 18px;
    margin: 0;
    font-size: 13.5px;
    line-height: 1.5;
    color: var(--ink);
  }
  .r2-guide__steps li p {
    margin: 4px 0 0;
    color: var(--soft);
  }
  .r2-guide__steps li ul {
    margin: 6px 0 0;
    padding-left: 18px;
    color: var(--soft);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .r2-guide__code {
    display: block;
    margin-top: 6px;
    padding: 8px 10px;
    border-radius: 8px;
    border: 1px solid var(--border);
    background: var(--lowest);
    font-family: var(--font-mono);
    font-size: 12px;
    color: var(--ink);
    word-break: break-all;
  }
  .r2-guide__actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    flex-wrap: wrap;
  }
  .vault-tree {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .vault-folder {
    border: 1px solid var(--border, rgba(255, 255, 255, 0.1));
    border-radius: 14px;
    background: var(--surface-low, rgba(255, 255, 255, 0.03));
    overflow: hidden;
  }
  .vault-folder__row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
  }
  .vault-folder__row--artist {
    background: rgba(255, 255, 255, 0.03);
  }
  .vault-folder__row--album {
    padding-left: 30px;
  }
  .vault-folder__toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1;
    min-width: 0;
    background: none;
    border: 0;
    color: inherit;
    cursor: pointer;
    text-align: left;
    font: inherit;
    padding: 0;
  }
  .vault-folder__name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .vault-folder__tracks {
    border-top: 1px solid var(--border, rgba(255, 255, 255, 0.08));
    padding: 4px 0 6px 46px;
    display: flex;
    flex-direction: column;
  }
  .vault-track {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto auto;
    gap: 10px;
    align-items: center;
    padding: 7px 12px 7px 2px;
    border-radius: 10px;
  }
  .vault-track:hover {
    background: rgba(255, 255, 255, 0.03);
  }
  @media (max-width: 640px) {
    .vault-folder__row--album {
      padding-left: 16px;
    }
    .vault-folder__tracks {
      padding-left: 20px;
    }
    .vault-track {
      grid-template-columns: auto minmax(0, 1fr) auto;
    }
    .vault-track .track-row__spec-col,
    .vault-track .track-row__dur {
      display: none;
    }
  }
</style>
