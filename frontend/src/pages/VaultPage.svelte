<script lang="ts">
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
  let serverVaultCount = $derived(vaultTracks.filter((t) => !t.storage_id).length);
  let byoVaultCount = $derived(vaultTracks.filter((t) => Boolean(t.storage_id)).length);
  let filteredVaultTracks = $derived.by(() => {
    if (vaultFilter === 'server') return vaultTracks.filter((t) => !t.storage_id);
    if (vaultFilter === 'byo') return vaultTracks.filter((t) => Boolean(t.storage_id));
    return vaultTracks;
  });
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

  let collapsedArtists = $state<Record<string, boolean>>({});
  let collapsedAlbums = $state<Record<string, boolean>>({});

  function groupVaultFolders(tracks: ApiPlayerTrack[]): VaultArtistFolder[] {
    const byArtist = new Map<string, Map<string, ApiPlayerTrack[]>>();
    for (const t of tracks) {
      const artist = (t.album_artist || t.artist || 'Unknown Artist').trim() || 'Unknown Artist';
      const album = (t.album || 'Single / Tanpa Album').trim() || 'Single / Tanpa Album';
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

  function toggleArtist(name: string) {
    collapsedArtists = { ...collapsedArtists, [name]: !collapsedArtists[name] };
  }

  function toggleAlbum(key: string) {
    collapsedAlbums = { ...collapsedAlbums, [key]: !collapsedAlbums[key] };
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
    if (v === 'public_download') return 'Boleh download';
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
      showToast('Lagu di BYO R2 hanya mendukung Private atau Public download.', 'error');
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
      showToast(`${res.updated} track diubah ke ${visLabel(res.visibility)}.`, 'success');
      selectedIds = [];
      confirmPublicDownload = false;
      await reloadVaultTracksOnly();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal mengubah visibilitas.', 'error');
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
    if (!id) return 'Vault Server';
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
        showToast('Bucket BYO R2 yang sebelumnya dipilih sudah tidak tersedia. Pilih tujuan unggah baru.', 'warning');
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
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memuat Vault Pribadi.';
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
      showToast('Tunggu unggahan sebelumnya selesai atau batalkan dulu.', 'warning');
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
      return `${(bps / (1024 * 1024)).toFixed(1).replace('.', ',')} MB/s`;
    }
    return `${Math.round(bps / 1024)} KB/s`;
  }

  function uploadItemLabel(item: VaultUploadItem): string {
    switch (item.status) {
      case 'queued':
        return 'Antre';
      case 'uploading': {
        const spd = formatSpeed(item.speedBps);
        return spd ? `Mengunggah ${uploadItemPercent(item)}% · ${spd}` : `Mengunggah ${uploadItemPercent(item)}%`;
      }
      case 'indexing':
        return 'Mengindeks & menyimpan...';
      case 'ok':
        return 'Selesai';
      case 'canceled':
        return 'Dibatalkan';
      case 'failed':
        return item.error || 'Gagal';
    }
  }

  async function uploadFiles(files: FileList | File[], explicitTargetId?: string) {
    if (uploading) {
      showToast('Tunggu unggahan sebelumnya selesai atau batalkan dulu.', 'warning');
      return;
    }
    const list = Array.from(files).filter((f) =>
      /\.(flac|m4a|mp4|mp3|ogg|opus|wav)$/i.test(f.name),
    );
    if (list.length === 0) {
      showToast('Pilih berkas audio yang didukung (FLAC, M4A, MP3, Opus, OGG, WAV).', 'warning');
      return;
    }
    const targetStorageId = explicitTargetId !== undefined ? explicitTargetId : uploadTargetId;
    if (explicitTargetId === undefined && uploadTargetMissing) {
      showToast('Pilih tujuan unggah baru terlebih dahulu.', 'warning');
      return;
    }
    if (targetStorageId && !byoActive) {
      showToast('Fitur BYO R2 belum aktif pada akun ini.', 'error');
      return;
    }
    if (targetStorageId && !byoStorages.some((s) => s.id === targetStorageId)) {
      showToast('Bucket BYO R2 tidak ditemukan.', 'error');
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
          target.error = err instanceof ApiError ? err.detail || err.message : 'Unggahan gagal';
          failCount++;
        } finally {
          if (activeUploadAbort === ctrl) activeUploadAbort = null;
          if (activeUploadItemId === target.id) activeUploadItemId = null;
        }
      }

      if (okCount > 0) {
        showToast(`${okCount} berkas berhasil diunggah & diindeks ke ${targetLabel}.`, 'success');
        await loadAll();
        void loadSession();
      } else if (failCount > 0) {
        showToast(`${failCount} berkas gagal diunggah ke ${targetLabel}.`, 'error');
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
      showToast('Tunggu unggahan sebelumnya selesai atau batalkan dulu.', 'warning');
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
      showToast('Tunggu unggahan sebelumnya selesai atau batalkan dulu.', 'warning');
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
      editError = 'Judul lagu wajib diisi.';
      return;
    }
    if ([...title].length > 300) {
      editError = 'Judul lagu maksimal 300 karakter.';
      return;
    }
    if (!artist) {
      editError = 'Nama artis wajib diisi.';
      return;
    }
    if ([...artist].length > 300) {
      editError = 'Nama artis maksimal 300 karakter.';
      return;
    }
    if ([...album].length > 300) {
      editError = 'Nama album maksimal 300 karakter.';
      return;
    }
    if ([...albumArtist].length > 300) {
      editError = 'Album Artist maksimal 300 karakter.';
      return;
    }

    let trackNo: number | undefined;
    if (trackNoRaw) {
      if (!/^\d+$/.test(trackNoRaw)) {
        editError = 'Nomor track harus berupa angka bulat positif.';
        return;
      }
      const parsed = Number.parseInt(trackNoRaw, 10);
      if (!Number.isFinite(parsed) || parsed < 1 || parsed > 9999) {
        editError = 'Nomor track harus antara 1 dan 9999.';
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
      showToast('Metadata track Vault diperbarui.', 'success');
    } catch (err) {
      editError = err instanceof ApiError ? err.detail || err.message : 'Gagal memperbarui metadata track.';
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
      showToast('Track pribadi dihapus & kuota diperbarui.', 'info');
      await loadAll();
      void loadSession();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus track.', 'error');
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
      showToast(`${deleted} track pribadi dihapus & kuota diperbarui.`, 'info');
      await loadAll();
      void loadSession();
    } catch (err) {
      if (deletedIds.size > 0) {
        selectedIds = selectedIds.filter((id) => !deletedIds.has(id));
        const detail = err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus sebagian track.';
        showToast(`${deleted} track dihapus, lalu berhenti: ${detail}`, 'warning');
        await loadAll();
        void loadSession();
      } else {
        showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menghapus track terpilih.', 'error');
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
      showToast('Kredensial BYO R2 disimpan terenkripsi AES-256-GCM.', 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal menyimpan BYO R2.', 'error');
    } finally {
      byoSaving = false;
    }
  }

  async function handleTestBYO(id: string) {
    byoTestingId = id;
    try {
      await api.testBYOStorage(id);
      showToast('Koneksi ke bucket BYO R2 berhasil diverifikasi.', 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Koneksi BYO R2 gagal.', 'error');
    } finally {
      byoTestingId = '';
    }
  }

  async function handleSyncBYO(id: string) {
    try {
      const res = await api.syncBYOStorage(id);
      byoJob = res.job;
      showToast('Sinkronisasi bucket BYO R2 dimulai.', 'info');
      if (byoPollTimer) clearInterval(byoPollTimer);
      byoPollTimer = setInterval(async () => {
        if (!byoJob) return;
        try {
          const latest = await api.getBYOJob(byoJob.id);
          byoJob = latest;
          if (latest.status !== 'running') {
            if (byoPollTimer) clearInterval(byoPollTimer);
            byoPollTimer = null;
            showToast(`Sinkronisasi BYO selesai (${latest.ok} berhasil).`, 'success');
            await loadAll();
          }
        } catch {
          if (byoPollTimer) clearInterval(byoPollTimer);
          byoPollTimer = null;
        }
      }, 1500);
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal memulai sync BYO.', 'error');
    }
  }

  async function handleCancelBYOJob() {
    if (!byoJob) return;
    try {
      byoJob = await api.cancelBYOJob(byoJob.id);
      showToast('Permintaan pembatalan sync BYO dikirim.', 'info');
    } catch {
      showToast('Gagal membatalkan sync BYO.', 'error');
    }
  }

  async function handleDeleteBYO(id: string) {
    try {
      await api.deleteBYOStorage(id);
      showToast('Koneksi BYO R2 dihapus.', 'info');
      await loadAll();
    } catch {
      showToast('Gagal menghapus konfigurasi BYO R2.', 'error');
    }
  }

  async function handleGenerateSubsonic() {
    subBusy = true;
    try {
      const res = await api.createSubsonicToken();
      revealedSubPass = res.app_password;
      showToast('App Password OpenSubsonic baru dibuat. Salin sekarang!', 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal membuat App Password.', 'error');
    } finally {
      subBusy = false;
    }
  }

  async function handleDeleteSubsonic() {
    subBusy = true;
    try {
      await api.deleteSubsonicToken();
      revealedSubPass = '';
      showToast('Akses OpenSubsonic dicabut.', 'info');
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
      showToast('Token API Native dibuat. Simpan sekarang — tidak tampil dua kali.', 'success');
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : 'Gagal membuat token.', 'error');
    } finally {
      tokenBusy = false;
    }
  }

  async function handleRevokeApiToken(id: string) {
    try {
      await api.revokeApiToken(id);
      showToast('Token dicabut.', 'info');
      await loadAll();
    } catch {
      showToast('Gagal mencabut token.', 'error');
    }
  }

  async function copyText(val: string, label: string) {
    try {
      await navigator.clipboard.writeText(val);
      showToast(`${label} disalin ke papan klip.`, 'success');
    } catch {
      showToast('Gagal menyalin otomatis.', 'warning');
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
    <div class="tactile-segment" role="group" aria-label="Menu Vault">
      <button
        type="button"
        class="tactile-segment__btn tactile-segment__btn--vault"
        aria-pressed={tab === 'vault'}
        onclick={() => (tab = 'vault')}
      >
        <Icon name="cloud" size={15} />
        <span>Vault Pribadi</span>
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
    <div class="loading-shell">Memuat informasi Vault...</div>
  {:else if tab === 'vault'}
    <div class="vault-mode-hint">
      <span><strong>Vault Pribadi (Server)</strong>: memakai kuota tier di R2 server, mendukung Private, Stream-only, dan Public download.</span>
      <span><strong>BYO R2</strong>: memakai bucket Cloudflare R2 milikmu sendiri tanpa memakan kuota server (Private atau Public download).</span>
    </div>

    <section class="card stack gap-16">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;">
        <h2 class="t-title-md">
          {#if selectedUploadByo}
            Pemakaian BYO R2 · {selectedUploadByo.label || selectedUploadByo.bucket}
          {:else}
            Kuota penyimpanan · Tier {quota?.tier_name ?? (quota?.tier ?? 'free').toUpperCase()}
          {/if}
        </h2>
        <span class="track-spec-text track-spec-text--vault">
          {#if selectedUploadByo}
            {formatBytes(selectedUploadByo.used_bytes ?? 0)} · Tanpa kuota server
          {:else}
            {formatBytes(quota?.used_bytes ?? 0)} / {quota?.quota_unlimited ? 'Tanpa batas' : formatBytes(quota?.quota_bytes ?? 0)} · {byoActive ? 'BYO R2 aktif' : 'BYO R2 terkunci'}
          {/if}
        </span>
      </div>

      <div class="stack gap-6">
        <div style="display:flex;justify-content:space-between;gap:8px;flex-wrap:wrap;">
          {#if selectedUploadByo}
            <span class="t-label-sm muted">
              {selectedUploadByo.track_count ?? 0} file di bucket ini · {serverVaultCount} file Vault server ({formatBytes(quota?.used_bytes ?? 0)})
            </span>
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">BYO R2</span>
          {:else}
            <span class="t-label-sm muted">{serverVaultCount} file Vault server · {byoVaultCount} file BYO R2</span>
            <span class="t-label-sm muted" style="font-family:var(--font-mono);">{usedPct}%</span>
          {/if}
        </div>
        {#if !selectedUploadByo}
          <progress
            class="quota-progress"
            value={usedPct}
            max={100}
            aria-label={`Pemakaian kuota ${usedPct}%`}
          ></progress>
        {/if}
      </div>

      {#if byoActive && byoStorages.length > 0}
        <div class="vault-target-row">
          <label class="t-label-sm muted" for="vault-upload-target">Tujuan unggah</label>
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
              Vault Server ({quota?.quota_unlimited ? 'Tanpa batas' : `sisa ${formatBytes(quota?.remaining_bytes ?? 0)}`})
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
            Bucket BYO R2 yang sebelumnya dipilih sudah dihapus atau tidak tersedia. Pilih tujuan unggah baru sebelum mengunggah file berikutnya.
          </p>
        </div>
      {/if}

      {#if serverQuotaEmpty && !uploadTargetId && !uploadTargetMissing}
        <div class="vault-quota-warning">
          <p class="t-body-md">
            Kuota Vault server pada paket ini adalah <strong>0 B</strong>.
            {#if byoActive && hasVerifiedByo}
              Pilih tujuan unggah <strong>BYO R2</strong> di atas atau buka tab BYO R2.
            {:else if byoActive && byoStorages.length > 0}
              Belum ada bucket BYO R2 berstatus <strong>verified</strong>. Buka tab <strong>BYO R2</strong> lalu klik <strong>Uji Koneksi</strong> terlebih dahulu.
            {:else if byoActive}
              Hubungkan bucket Cloudflare R2 milikmu di tab <strong>BYO R2</strong> untuk mulai mengunggah.
            {:else}
              Upgrade paket untuk menambah kuota Vault server atau mengaktifkan BYO R2.
            {/if}
          </p>
          <div style="display:flex;gap:8px;flex-wrap:wrap;">
            {#if byoActive}
              <button type="button" class="btn btn--secondary btn--sm" onclick={() => (tab = 'byo')}>
                Buka tab BYO R2
              </button>
            {/if}
            <button type="button" class="btn btn--ghost btn--sm" onclick={() => navigate('/app/paket')}>
              Lihat Paket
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
            ? `Sedang mengunggah ke ${uploadingTargetLabel || storageLabelFor(uploadTargetId)}...`
            : `Tarik file FLAC, ALAC, MP3, atau WAV ke ${storageLabelFor(uploadTargetId)}`}
        </strong>
        <p class="t-label-sm muted">
          Upload 4 MiB chunk · progres realtime per berkas · {uploadTargetId ? 'tanpa memakan kuota server' : 'privat per akun'}
        </p>
      </label>

      {#if uploadItems.length > 0}
        <div class="stack gap-8">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">
            <span class="t-label-sm muted">
              Antrean unggahan ({uploadItems.filter((it) => it.status === 'ok').length}/{uploadItems.length} selesai)
            </span>
            <div style="display:flex;gap:8px;">
              {#if uploading}
                <button type="button" class="btn btn--ghost btn--sm" onclick={cancelVaultUploads}>
                  Batalkan semua
                </button>
              {:else}
                <button type="button" class="btn btn--ghost btn--sm" onclick={clearFinishedUploads}>
                  Bersihkan daftar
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
                      Coba lagi
                    </button>
                  {/if}
                  {#if item.status !== 'indexing'}
                    <button type="button" class="btn btn--ghost btn--sm" onclick={() => cancelUploadItem(item.id)}>
                      {item.status === 'queued' || item.status === 'uploading' ? 'Batal' : 'Hapus'}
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
          <h2 class="t-title-lg">Kelola Vault ({filteredVaultTracks.length})</h2>
          <p class="t-body-md muted">Pilih track (atau semua), lalu tentukan privat, stream-only, atau boleh diunduh.</p>
        </div>
        <div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap;">
          <div class="tactile-segment" role="group" aria-label="Filter sumber Vault">
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={vaultFilter === 'all'}
              onclick={() => setVaultFilter('all')}
            >
              <span>Semua ({vaultTracks.length})</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={vaultFilter === 'server'}
              onclick={() => setVaultFilter('server')}
            >
              <span>Vault Server ({serverVaultCount})</span>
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
            <label class="t-label-sm" style="display:flex;align-items:center;gap:8px;cursor:pointer;">
              <input type="checkbox" checked={allSelected} onchange={toggleSelectAll} />
              <span>Pilih semua</span>
            </label>
          {/if}
        </div>
      </div>
      {#if selectedIds.length > 0}
        <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-bottom:12px;padding:10px 12px;border-radius:12px;background:var(--surface-low);border:1px solid var(--border);">
          <span class="t-label-sm muted">{selectedIds.length} dipilih</span>
          <label class="t-label-sm muted" for="bulk-visibility">Visibilitas</label>
          <select id="bulk-visibility" class="input" style="max-width:220px" bind:value={bulkVisibility} disabled={visBusy}>
            <option value="private">Private (sembunyikan)</option>
            {#if !selectedHasBYO}
              <option value="public_stream">Publik — stream-only</option>
            {/if}
            <option value="public_download">Publik — boleh download</option>
          </select>
          <button type="button" class="btn btn--secondary btn--sm" disabled={visBusy || bulkDeleting} onclick={requestApplyVisibility}>
            Terapkan
          </button>
          <button type="button" class="btn btn--danger btn--sm" disabled={visBusy || bulkDeleting} onclick={() => (confirmBulkDelete = true)}>
            {bulkDeleting ? 'Menghapus...' : `Hapus terpilih (${selectedIds.length})`}
          </button>
          <button type="button" class="btn btn--ghost btn--sm" disabled={visBusy || bulkDeleting} onclick={() => (selectedIds = [])}>
            Batal
          </button>
          {#if selectedHasBYO}
            <span class="t-label-sm muted" style="flex-basis:100%;">
              Stream-only tidak tersedia untuk lagu BYO R2 (gunakan Private atau Publik boleh download).
            </span>
          {/if}
        </div>
      {/if}
      {#if filteredVaultTracks.length === 0}
        <p class="muted">
          {#if vaultFilter === 'byo'}
            Belum ada file di BYO R2. Unggah atau indeks bucket dari tab BYO R2.
          {:else if vaultFilter === 'server'}
            Belum ada file di Vault server.
          {:else}
            Belum ada file pribadi.
          {/if}
        </p>
      {:else}
        <div class="vault-tree">
          {#each vaultFolders as ag (ag.artist)}
            <div class="vault-folder">
              <div class="vault-folder__row vault-folder__row--artist">
                <input
                  type="checkbox"
                  aria-label={`Pilih semua lagu ${ag.artist}`}
                  checked={groupAllSelected(ag.tracks)}
                  onchange={() => toggleGroup(ag.tracks)}
                />
                <button
                  type="button"
                  class="vault-folder__toggle"
                  aria-expanded={!collapsedArtists[ag.artist]}
                  onclick={() => toggleArtist(ag.artist)}
                >
                  <Icon name={collapsedArtists[ag.artist] ? 'folder' : 'folder_open'} size={17} />
                  <span class="vault-folder__name">{ag.artist}</span>
                  <span class="t-label-sm muted">{ag.albums.length} album · {ag.tracks.length} lagu</span>
                </button>
              </div>

              {#if !collapsedArtists[ag.artist]}
                {#each ag.albums as al (al.album)}
                  {@const akey = albumKey(ag.artist, al.album)}
                  <div class="vault-folder__album">
                    <div class="vault-folder__row vault-folder__row--album">
                      <input
                        type="checkbox"
                        aria-label={`Pilih album ${al.album}`}
                        checked={groupAllSelected(al.tracks)}
                        onchange={() => toggleGroup(al.tracks)}
                      />
                      <button
                        type="button"
                        class="vault-folder__toggle"
                        aria-expanded={!collapsedAlbums[akey]}
                        onclick={() => toggleAlbum(akey)}
                      >
                        <Icon name={collapsedAlbums[akey] ? 'folder' : 'folder_open'} size={16} />
                        <span class="vault-folder__name">{al.album}</span>
                        <span class="t-label-sm muted">{al.tracks.length} lagu</span>
                      </button>
                    </div>

                    {#if !collapsedAlbums[akey]}
                      <div class="vault-folder__tracks">
                        {#each al.tracks as t (t.id)}
                          <div class="vault-track">
                            <input
                              type="checkbox"
                              aria-label={`Pilih ${t.title}`}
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
                                aria-label={`Putar ${t.title}`}
                                onclick={() => void playTrack(t, vaultTracks)}
                              >
                                <Icon name="play" size={16} />
                              </button>
                              <button
                                type="button"
                                class="tactile-icon-btn"
                                aria-label={`Edit metadata ${t.title}`}
                                onclick={() => openEditTrack(t)}
                              >
                                <Icon name="edit" size={16} />
                              </button>
                              <button
                                type="button"
                                class="tactile-icon-btn"
                                aria-label={`Hapus ${t.title}`}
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
      <span><strong>BYO R2</strong> menyimpan audio di bucket Cloudflare R2 milikmu sendiri — tidak mengurangi kuota server.</span>
      <span>Audio di-stream langsung lewat URL bertanda tangan dari bucketmu. Visibilitas hanya <strong>Private</strong> atau <strong>Public download</strong>.</span>
    </div>

    {#if !byoActive}
      <Alert
        kind="warning"
        text="Fitur Bring Your Own Cloudflare R2 (BYO R2) belum diaktifkan pada akunmu. Hubungi admin untuk mengaktifkan unlock BYO R2."
      />
    {/if}

    <div class="portal-split">
      <section class="card">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg">Bucket BYO R2 Tersambung</h2>
            <p class="t-body-md muted">
              Kredensial dienkripsi AES-256-GCM; audio di-stream langsung dari bucket R2 milikmu.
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
                  Batalkan
                </button>
              {/if}
            </div>
            <p class="t-label-sm muted" style="margin-top:4px;">
              {byoJob.done} dari {byoJob.total} berkas · {byoJob.ok} berhasil · {byoJob.failed} gagal
            </p>
          </div>
        {/if}

        {#if byoStorages.length === 0}
          <p class="muted">Belum ada bucket BYO R2 yang terhubung.</p>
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
                      {st.bucket}{st.prefix ? ` / ${st.prefix}` : ''} · {st.track_count ?? 0} file · {formatBytes(st.used_bytes ?? 0)}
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
                    <span>{activeByoId === st.id ? 'Terpilih' : 'Upload & Kelola'}</span>
                  </button>
                  <button
                    type="button"
                    class="btn btn--secondary"
                    style="padding:7px 12px;font-size:12.5px;"
                    disabled={!byoActive || byoTestingId === st.id}
                    onclick={() => void handleTestBYO(st.id)}
                  >
                    {byoTestingId === st.id ? 'Menguji...' : 'Uji Koneksi'}
                  </button>
                  <button
                    type="button"
                    class="btn btn--primary"
                    style="padding:7px 12px;font-size:12.5px;"
                    disabled={!byoActive}
                    onclick={() => void handleSyncBYO(st.id)}
                  >
                    <Icon name="refresh" size={14} />
                    <span>Indeks Bucket</span>
                  </button>
                  <button
                    type="button"
                    class="btn btn--danger"
                    style="padding:7px 12px;font-size:12.5px;margin-left:auto;"
                    onclick={() => void handleDeleteBYO(st.id)}
                  >
                    Hapus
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
                  ? 'Memuat...'
                  : `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`}
              </button>
            </div>
          {/if}
        {/if}
      </section>

      <section class="card">
        <div class="card__head" style="align-items:flex-start;gap:12px;flex-wrap:wrap;">
          <div class="card__text">
            <h2 class="t-title-lg">Hubungkan Bucket R2 Baru</h2>
            <p class="t-body-md muted">Gunakan token R2 dengan hak baca/tulis pada satu bucket khusus.</p>
          </div>
          <button
            type="button"
            class="btn btn--secondary btn--sm"
            onclick={() => (showByoGuide = true)}
          >
            <Icon name="key" size={14} />
            <span>Cara dapat kredensial R2</span>
          </button>
        </div>
        <form onsubmit={handleSaveBYO} class="stack gap-16">
          <label class="field">
            <span class="field__label">Label</span>
            <input type="text" class="input" placeholder="Mis. R2 Lossless Pribadi" bind:value={byoLabel} disabled={!byoActive} />
          </label>
          <label class="field">
            <span class="field__label">Endpoint S3 R2 (HTTPS)</span>
            <input type="url" class="input" placeholder="https://<account_id>.r2.cloudflarestorage.com" bind:value={byoEndpoint} required disabled={!byoActive} />
            <span class="field__hint">Dari Cloudflare → R2 → Settings bucket (atau Account Details), tanpa nama bucket di belakang.</span>
          </label>
          <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px;">
            <label class="field">
              <span class="field__label">Nama Bucket</span>
              <input type="text" class="input" placeholder="music-flac" bind:value={byoBucket} required disabled={!byoActive} />
            </label>
            <label class="field">
              <span class="field__label">Prefix folder (opsional)</span>
              <input type="text" class="input" placeholder="FLAC" bind:value={byoPrefix} disabled={!byoActive} />
            </label>
          </div>
          <label class="field">
            <span class="field__label">Access Key ID</span>
            <input type="text" class="input" bind:value={byoAccessKey} required disabled={!byoActive} />
            <span class="field__hint">Dari R2 → Manage R2 API Tokens → Create API Token (Object Read &amp; Write).</span>
          </label>
          <label class="field">
            <span class="field__label">Secret Access Key</span>
            <input type="password" class="input" bind:value={byoSecretKey} required disabled={!byoActive} />
            <span class="field__hint">Muncul satu kali setelah token dibuat; jangan isi nilai REST API Token biasa.</span>
          </label>
          <div class="form-actions">
            <button type="submit" class="btn btn--primary" disabled={!byoActive || byoSaving}>
              {byoSaving ? 'Menyimpan terenkripsi...' : 'Simpan Koneksi BYO R2'}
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
              Upload &amp; File di BYO R2{activeByoStorage ? ` · ${activeByoStorage.label}` : ''}
            </h2>
            <p class="t-body-md muted">
              {activeByoCount} track terindeks · {formatBytes(activeByoBytes)}{activeByoTracks.length < activeByoCount ? ` (${activeByoTracks.length} dimuat)` : ''} · tidak memakan kuota server
            </p>
          </div>
          {#if byoStorages.length > 1}
            <select
              class="input vault-target-select"
              aria-label="Pilih bucket BYO R2"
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
              ? `Sedang mengunggah ke ${uploadingTargetLabel || storageLabelFor(activeByoId)}...`
              : `Unggah langsung ke bucket ${activeByoStorage?.bucket ?? 'BYO R2'}`}
          </strong>
          <p class="t-label-sm muted">
            Upload 4 MiB chunk langsung disimpan ke R2 milikmu · atau klik <strong>Indeks Bucket</strong> di atas untuk file yang sudah ada
          </p>
        </label>

        {#if uploadItems.length > 0}
          <div class="stack gap-8">
            <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;">
              <span class="t-label-sm muted">
                Antrean unggahan ({uploadItems.filter((it) => it.status === 'ok').length}/{uploadItems.length} selesai)
              </span>
              <div style="display:flex;gap:8px;">
                {#if uploading}
                  <button type="button" class="btn btn--ghost btn--sm" onclick={cancelVaultUploads}>
                    Batalkan semua
                  </button>
                {:else}
                  <button type="button" class="btn btn--ghost btn--sm" onclick={clearFinishedUploads}>
                    Bersihkan daftar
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
                        Coba lagi
                      </button>
                    {/if}
                    {#if item.status !== 'indexing'}
                      <button type="button" class="btn btn--ghost btn--sm" onclick={() => cancelUploadItem(item.id)}>
                        {item.status === 'queued' || item.status === 'uploading' ? 'Batal' : 'Hapus'}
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
                  ? 'Memuat...'
                  : `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`}
              </button>
            </div>
          {/if}
        {/if}

        {#if byoTracksLoading}
          <p class="muted">Memuat daftar file bucket...</p>
        {:else if activeByoTracks.length === 0}
          <p class="muted">Belum ada file terindeks di bucket ini. Unggah audio di atas atau klik <strong>Indeks Bucket</strong>.</p>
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
                    aria-label={`Putar ${t.title}`}
                    onclick={() => void playTrack(t, activeByoTracks)}
                  >
                    <Icon name="play" size={16} />
                  </button>
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={`Edit metadata ${t.title}`}
                    onclick={() => openEditTrack(t)}
                  >
                    <Icon name="edit" size={16} />
                  </button>
                  <button
                    type="button"
                    class="tactile-icon-btn"
                    aria-label={`Hapus ${t.title}`}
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
                  ? 'Memuat...'
                  : `Muat lebih banyak (${activeByoTracks.length} / ${activeByoCount})`}
              </button>
            </div>
          {/if}
        {/if}
      </section>
    {/if}
  {:else}
    <!-- Tab OpenSubsonic, Native API Tokens & Pengaturan Tema 3-status -->
    <div class="portal-split">
      <section class="card">
        <div class="card__head">
          <div class="card__text">
            <h2 class="t-title-lg">OpenSubsonic (Symfonium / Feishin / Amperfy)</h2>
            <p class="t-body-md muted">
              Gunakan App Password khusus di bawah ini (bukan kata sandi login web) untuk masuk dari klien OpenSubsonic.
            </p>
          </div>
        </div>

        <div class="stack gap-16">
          <div>
            <span class="t-label-sm muted">URL Server OpenSubsonic</span>
            <div class="credential-box" style="margin-top:4px;">
              <span>{subsonicServerUrl}</span>
              <button type="button" class="tactile-icon-btn" aria-label="Salin URL server" onclick={() => void copyText(subsonicServerUrl, 'URL Server')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          </div>

          <div>
            <span class="t-label-sm muted">Username</span>
            <div class="credential-box" style="margin-top:4px;">
              <span>{subsonic?.username ?? '-'}</span>
              <button type="button" class="tactile-icon-btn" aria-label="Salin username" onclick={() => void copyText(subsonic?.username ?? '', 'Username')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          </div>

          {#if revealedSubPass}
            <Alert kind="success" text="Simpan App Password ini sekarang. Setelah keluar halaman, sandi tidak akan ditampilkan lagi." />
            <div class="credential-box">
              <span>{revealedSubPass}</span>
              <button type="button" class="tactile-icon-btn" aria-label="Salin App Password" onclick={() => void copyText(revealedSubPass, 'App Password')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          {/if}

          <div class="form-actions">
            <button type="button" class="btn btn--primary" disabled={subBusy} onclick={() => void handleGenerateSubsonic()}>
              <Icon name="key" size={15} />
              <span>{subsonic?.configured ? 'Putar Ulang App Password' : 'Buat App Password'}</span>
            </button>
            {#if subsonic?.configured}
              <button type="button" class="btn btn--danger" disabled={subBusy} onclick={() => void handleDeleteSubsonic()}>
                Cabut Akses
              </button>
            {/if}
          </div>
        </div>
      </section>

      <div class="stack gap-24">
        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">Tema Tampilan</h2>
              <p class="t-body-md muted">
                Pilih Dark Matte Warm Hi-Fi Hardware, Light Retro Sage/Silver, atau ikuti sistem.
              </p>
            </div>
          </div>
          <div class="tactile-segment" role="group" aria-label="Preferensi tema tampilan">
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={themeState.preference === 'system'}
              onclick={() => selectTheme('system')}
            >
              <span>Sistem ({themeState.resolved === 'dark' ? 'Gelap' : 'Terang'})</span>
            </button>
            <button
              type="button"
              class="tactile-segment__btn"
              aria-pressed={themeState.preference === 'dark'}
              onclick={() => selectTheme('dark')}
            >
              <Icon name="dark_mode" size={14} />
              <span>Gelap Hi-Fi</span>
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
              <p class="t-title-md">Latar kedalaman pemutar</p>
              <p class="t-label-sm muted">Pendaran warna sampul lembut di belakang Main Player.</p>
            </div>
            <div class="tactile-segment" role="group" aria-label="Latar kedalaman pemutar">
              <button
                type="button"
                class="tactile-segment__btn"
                aria-pressed={themeState.depthAura}
                onclick={() => setDepthAura(true)}
              >
                <span>Aktif</span>
              </button>
              <button
                type="button"
                class="tactile-segment__btn"
                aria-pressed={!themeState.depthAura}
                onclick={() => setDepthAura(false)}
              >
                <span>Nonaktif</span>
              </button>
            </div>
          </div>
        </section>

        <section class="card">
          <div class="card__head">
            <div class="card__text">
              <h2 class="t-title-lg">Token API Native (<code>bks_pat_*</code>)</h2>
              <p class="t-body-md muted">
                Dipakai oleh aplikasi native <code>banksal-player</code> dan autentikasi <code>apiKey</code> OpenSubsonic.
              </p>
            </div>
          </div>

          {#if revealedApiToken}
            <div class="credential-box" style="margin-bottom:12px;">
              <span>{revealedApiToken}</span>
              <button type="button" class="tactile-icon-btn" aria-label="Salin token" onclick={() => void copyText(revealedApiToken, 'Token API')}>
                <Icon name="content_copy" size={15} />
              </button>
            </div>
          {/if}

          <form onsubmit={handleCreateApiToken} style="display:flex;gap:8px;margin-bottom:12px;">
            <input type="text" class="input" placeholder="Nama perangkat (mis. Laptop Linux)" bind:value={newTokenName} required />
            <button type="submit" class="btn btn--primary" disabled={tokenBusy || !newTokenName.trim()}>
              Buat
            </button>
          </form>

          {#if apiTokens.length > 0}
            <div class="track-list">
              {#each apiTokens as tok (tok.id)}
                <div class="track-row" style="grid-template-columns:minmax(0,1fr) auto;">
                  <div class="track-row__meta">
                    <div class="track-row__title">{tok.name}</div>
                    <div class="track-row__sub">
                      {tok.revoked_at ? 'Dicabut' : 'Aktif'} · scope: {tok.scopes}
                    </div>
                  </div>
                  {#if !tok.revoked_at}
                    <button type="button" class="btn btn--secondary" style="padding:5px 10px;font-size:12px;" onclick={() => void handleRevokeApiToken(tok.id)}>
                      Cabut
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
    title="Cara Mendapatkan Kredensial Cloudflare R2"
    subtitle="Ikuti 4 langkah ini untuk mengisi Endpoint, Access Key ID, dan Secret Access Key."
    icon="key"
    onClose={() => (showByoGuide = false)}
  >
    <div class="r2-guide">
      <ol class="r2-guide__steps">
        <li>
          <strong>Buat bucket R2</strong>
          <p>Buka Cloudflare Dashboard → <strong>R2 Object Storage</strong> → <strong>Create bucket</strong>. Salin nama bucket (mis. <code>music-flac</code>) ke kolom <strong>Nama Bucket</strong>.</p>
        </li>
        <li>
          <strong>Ambil API Endpoint S3 R2</strong>
          <p>Buka <strong>R2 Object Storage</strong> → <strong>Settings</strong> bucket (atau panel kanan <em>Account Details</em>). Salin <strong>Account ID</strong> atau bagian domain dari <strong>S3 API</strong> dengan format:</p>
          <code class="r2-guide__code">https://&lt;account_id&gt;.r2.cloudflarestorage.com</code>
          <p class="muted">Jangan sertakan nama bucket atau garis miring tambahan di belakangnya.</p>
        </li>
        <li>
          <strong>Buat R2 API Token (Access Key ID &amp; Secret Access Key)</strong>
          <p>Buka <strong>R2 Object Storage</strong> → klik <strong>Manage R2 API Tokens</strong> → <strong>Create API Token</strong>:</p>
          <ul>
            <li>Permissions: <strong>Object Read &amp; Write</strong></li>
            <li>Specify bucket(s): pilih <strong>Apply to specific buckets only</strong> → pilih bucket musikmu</li>
            <li>Setelah dibuat, Cloudflare menampilkan <strong>Access Key ID</strong> dan <strong>Secret Access Key</strong> hanya satu kali. Salin keduanya (jangan gunakan kolom <em>Token value</em>).</li>
          </ul>
        </li>
        <li>
          <strong>Simpan &amp; verifikasi</strong>
          <p>Klik <strong>Simpan Koneksi BYO R2</strong>, lalu klik <strong>Uji Koneksi</strong>. Setelah status berubah menjadi <code>verified</code>, kamu bisa langsung mengunggah dari bagian <strong>Upload &amp; File di BYO R2</strong> atau klik <strong>Indeks Bucket</strong> untuk file yang sudah ada.</p>
        </li>
      </ol>
      <div class="r2-guide__actions">
        <a
          class="btn btn--primary btn--sm"
          href="https://dash.cloudflare.com/"
          target="_blank"
          rel="noopener noreferrer"
        >
          Buka Cloudflare Dashboard
        </a>
        <button type="button" class="btn btn--secondary btn--sm" onclick={() => (showByoGuide = false)}>
          Mengerti
        </button>
      </div>
    </div>
  </ModalDialog>

  <ModalDialog
    open={Boolean(editTrackTarget)}
    title="Edit Metadata Track"
    subtitle="Perubahan langsung tersimpan ke Vault dan mengelompokkan ulang folder album."
    icon="edit"
    dismissible={!editSaving}
    onClose={closeEditTrack}
  >
    <form onsubmit={submitEditTrack} novalidate class="stack gap-16">
      {#if editError}
        <Alert kind="error" text={editError} />
      {/if}
      <label class="field">
        <span class="field__label">Judul</span>
        <input type="text" class="input" maxlength={300} bind:value={editTitle} disabled={editSaving} required />
      </label>
      <div style="display:grid;grid-template-columns:1fr 1fr;gap:10px;">
        <label class="field">
          <span class="field__label">Artis</span>
          <input type="text" class="input" maxlength={300} bind:value={editArtist} disabled={editSaving} required />
        </label>
        <label class="field">
          <span class="field__label">Album</span>
          <input type="text" class="input" maxlength={300} bind:value={editAlbum} disabled={editSaving} />
        </label>
      </div>
      <div style="display:grid;grid-template-columns:1fr 120px;gap:10px;">
        <div class="field">
          <label class="field__label" for="edit-track-album-artist">Album Artist (opsional)</label>
          <input
            id="edit-track-album-artist"
            type="text"
            class="input"
            maxlength={300}
            placeholder="Mis. Various Artists"
            aria-describedby="edit-track-album-artist-hint"
            bind:value={editAlbumArtist}
            disabled={editSaving}
          />
          <span id="edit-track-album-artist-hint" class="field__hint">Opsional untuk album kolaborasi/kompilasi agar seluruh track tetap satu folder album.</span>
        </div>
        <label class="field">
          <span class="field__label">No. Track</span>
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
          Batal
        </button>
        <button type="submit" class="btn btn--primary" disabled={editSaving}>
          {editSaving ? 'Menyimpan...' : 'Simpan metadata'}
        </button>
      </div>
    </form>
  </ModalDialog>

  <ConfirmDialog
    open={confirmPublicDownload}
    title="Ubah ke Publik (boleh download)?"
    message={`Sebanyak ${selectedIds.length} track akan terbuka untuk publik dan siapa pun dapat mengunduh file aslinya. Pastikan Anda berhak membagikan file ini.`}
    confirmLabel="Ya, buka untuk publik"
    busy={visBusy}
    destructive
    onConfirm={() => void applyVisibility('public_download')}
    onCancel={() => (confirmPublicDownload = false)}
  />

  <ConfirmDialog
    open={Boolean(deleteTrackTarget)}
    title="Hapus track pribadi?"
    message={`Berkas "${deleteTrackTarget?.title ?? ''}" akan dihapus dari Vault Pribadi dan kuota penyimpanan akan dikembalikan.`}
    confirmLabel="Hapus Permanen"
    destructive
    onConfirm={confirmDeleteVaultTrack}
    onCancel={() => (deleteTrackTarget = null)}
  />

  <ConfirmDialog
    open={confirmBulkDelete}
    title={`Hapus ${selectedIds.length} track terpilih?`}
    message="Seluruh track yang dipilih akan dihapus permanen dari Vault/BYO R2 dan kuota akan diperbarui."
    confirmLabel="Hapus Semua Terpilih"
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
