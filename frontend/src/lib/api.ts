// Klien API terketik untuk /api/v1/*. Selalu mengirim credentials: "include"
// agar cookie sesi SameSite=Strict ikut terkirim lintas subdomain, dan selalu
// menyertakan X-CSRF-Token untuk semua mutasi.

export type TierBadgeColor = 'neutral' | 'blue' | 'gold' | 'emerald' | 'violet' | 'rose';
export type UserTier = 'free' | 'pro' | 'premium' | (string & {});
export type LibraryScope = 'all' | 'global' | 'personal';

import { i18n, tr } from './i18n.svelte';

export interface ApiUser {
  id: number;
  username: string;
  display: string;
  bio?: string;
  email?: string;
  email_verified?: boolean;
  pending_email?: string;
  avatar_url?: string;
  role: 'owner' | 'member';
  tier?: UserTier;
  tier_name?: string;
  tier_color?: TierBadgeColor;
  tier_source?: 'manual' | 'subscription';
  can_stream?: boolean;
  can_download?: boolean;
  storage_quota_bytes?: number;
  storage_used_bytes?: number;
  byo_storage_enabled?: boolean;
  byo_active?: boolean;
  byo_purchased?: boolean;
  byo_purchased_at?: number;
  byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
}

export interface ApiServerInfo {
  version: string;
  library_mode: string;
  storage: string;
  dashboard?: string;
  registration_open?: boolean;
  email_configured?: boolean;
  billing_enabled?: boolean;
}

export interface ApiSessionAccount {
  id: number;
  username: string;
  display: string;
  avatar_url?: string;
  role: 'owner' | 'member';
  tier?: UserTier;
  tier_name?: string;
  tier_color?: TierBadgeColor;
  active: boolean;
}

export interface ApiSessionResponse {
  authenticated: boolean;
  csrf?: string;
  user?: ApiUser;
  accounts?: ApiSessionAccount[];
  server: ApiServerInfo;
}

export interface ApiLimits {
  days: number;
  user_max_days?: number;
  allow_never_expire?: boolean;
  secret_backup?: boolean;
  tracks_per_ip: number;
  max_per_key: number;
  budget_gb: number;
  budget_bytes: number;
  slots: number;
  keys_per_hour: number;
}

export interface ApiKey {
  id: number;
  name: string;
  hint: string;
  masked: string;
  copy_value: string;
  status: 'aktif' | 'dicabut' | 'kedaluwarsa';
  status_label: string;
  tone: 'success' | 'warning' | 'error' | 'neutral';
  created_at: number;
  created: string;
  expires_at: number;
  expires_label: string;
  days_left: number;
  days_total: number;
  never_expire?: boolean;
  has_secret?: boolean;
  unlimited: boolean;
  revoked: boolean;
  quota_text: string;
  daily_tracks: number | null;
  daily_mb: number | null;
  daily_gb: string;
  slots: number | null;
  user_id?: number;
}

export interface ApiUserUsage {
  tracks_today: number;
  bytes_today: number;
  key_count: number;
  active_count: number;
}

export interface ApiKeysListResponse {
  keys: ApiKey[];
  total: number;
  page: number;
  pages: number;
  limit: number;
  limits: ApiLimits;
  usage?: ApiUserUsage;
}

export interface ApiCreateKeyInput {
  name: string;
  tier?: UserTier;
  days?: number;
  never_expire?: boolean;
  unlimited?: boolean;
  daily_tracks?: number;
  daily_gb?: number;
  slots?: number;
}

export interface ApiPatchKeyInput {
  note?: string;
  status?: 'aktif' | 'dicabut';
  days?: number;
  never_expire?: boolean;
  unlimited?: boolean;
  daily_tracks?: number;
  daily_gb?: number;
  slots?: number;
}

export interface ApiActiveDevice {
  source_client: string;
  device_label: string;
  credential_kind: 'token' | 'addon_key' | 'session';
  credential_id?: string;
  credential_hint?: string;
  track_title?: string;
  track_artist?: string;
  active_stream: boolean;
  last_active_at: number;
}

export interface ApiActiveTokenSummary {
  id: string;
  name: string;
  scopes: string;
  created_at: number;
  expires_at?: number;
  last_used_at?: number;
}

export interface ApiMeOverview {
  tier: {
    slug: string;
    name: string;
    badge_color: TierBadgeColor;
    source: string;
    byo_active: boolean;
    byo_purchased?: boolean;
    byo_purchased_at?: number;
    byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
  };
  subscription: {
    tier_slug: string;
    status: string;
    billing_period: string;
    current_period_end: number;
    grace_until: number;
    days_left: number;
    is_current_tier?: boolean;
  } | null;
  vault: {
    used_bytes: number;
    quota_bytes: number;
    unlimited: boolean;
    byo_active: boolean;
    byo_purchased?: boolean;
    byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
  };
  usage: {
    tracks_today: number;
    bytes_today: number;
    key_count: number;
    active_keys: number;
  };
  stats: {
    period: string;
    total_plays: number;
    unique_tracks: number;
    unique_artists: number;
    total_listen_ms: number;
    hires_pct: number;
    top_album: string;
    top_album_artist: string;
    top_album_plays: number;
    top_artists: Array<{ artist: string; plays: number; ratio: number }>;
    top_songs: Array<{ id: string; title: string; artist: string; album: string; plays: number }>;
  };
  active_devices: ApiActiveDevice[];
  active_tokens: ApiActiveTokenSummary[];
  active_tokens_count: number;
  revoked_tokens_count: number;
  keys: ApiKey[];
  updated_at: number;
}

export interface ApiTrack {
  id: string;
  title: string;
  artist: string;
  album: string;
  duration: number;
  artworkURL: string;
  format: string;
  audioQuality: string;
  isrc: string;
}

export interface ApiUserDetail {
  id: number;
  username: string;
  display: string;
  role: 'owner' | 'member';
  role_text: string;
  initial: string;
  avatar_url?: string;
  tier?: UserTier;
  tier_name?: string;
  tier_color?: TierBadgeColor;
  quota_unlimited?: boolean;
  storage_quota_bytes?: number;
  storage_used_bytes?: number;
  byo_storage_enabled?: boolean;
  byo_active?: boolean;
  byo_purchased?: boolean;
  byo_purchased_at?: number;
  byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
  byo_expires_at?: number | null;
  disabled: boolean;
  created_at: number;
  created: string;
  last_login_at?: number;
  last_login: string;
  is_self: boolean;
  key_count: number;
  active_keys: number;
}

export interface ApiUsersResponse {
  users: ApiUserDetail[];
  summary: {
    count: number;
    active: number;
    owners: number;
    members: number;
  };
  self_id: number;
}

export interface ApiSettingsValues {
  durasi_maksimal_key: number;
  kuota_per_ip: number;
  kuota_maks_per_key: number;
  budget_harian: number;
  stream_bersamaan: number;
  buat_key_per_jam: number;
  stream_free: number;
  stream_pro: number;
  stream_premium: number;
  download_free: number;
  download_pro: number;
  download_premium: number;
  allow_registration: number;
}

export interface ApiTierTemplate {
  key_days: number;
  daily_tracks: number;
  daily_mb: number;
  slots: number;
  unlimited: boolean;
  vault_quota_gb: number;
  byo_enabled: boolean;
}

export interface ApiTierTemplates {
  free: ApiTierTemplate;
  pro: ApiTierTemplate;
  premium: ApiTierTemplate;
}

export interface ApiTierDef {
  slug: string;
  name: string;
  badge_color: TierBadgeColor;
  sort_order: number;
  is_default: boolean;
  can_stream: boolean;
  can_download: boolean;
  exempt_stream_quota: boolean;
  byo_enabled: boolean;
  vault_quota_gb: number;
  vault_unlimited: boolean;
  key_days: number;
  daily_tracks: number;
  daily_tracks_unlimited: boolean;
  daily_mb: number;
  daily_mb_unlimited: boolean;
  slots: number;
  slots_unlimited: boolean;
  key_unlimited: boolean;
  price_monthly_idr?: number;
  price_yearly_idr?: number;
  is_purchasable?: boolean;
  description?: string;
  user_count: number;
  created_at?: number;
  updated_at?: number;
}

export type ApiTierInput = Omit<ApiTierDef, 'user_count' | 'created_at' | 'updated_at'>;

export interface ApiSettingsResponse {
  settings: ApiSettingsValues;
  tier_templates?: ApiTierTemplates;
  tiers?: ApiTierDef[];
  budget_used: number;
  budget_total: number;
  pending_billing_review?: number;
}

export interface ApiChartPoint {
  label: string;
  value: number;
  bar: number;
  tone: string;
  today: boolean;
}

export interface ApiTopIP {
  id: string;
  full: string;
  tracks: number;
  cap: number;
  pct: number;
  tone: string;
}

export interface ApiR2StorageUsage {
  configured: boolean;
  bucket?: string;
  server_bytes: number;
  server_tracks: number;
  global_bytes: number;
  global_tracks: number;
  vault_bytes: number;
  vault_tracks: number;
  byo_bytes: number;
  byo_tracks: number;
}

export interface ApiGlobalPlaybackStats {
  period: 'day' | 'week' | 'month' | 'year' | 'all' | string;
  total_plays: number;
  today_plays: number;
  addon_plays?: number;
  addon_tracks_today: number;
  combined_today: number;
  total_listen_ms: number;
  today_listen_ms: number;
  today_active_users: number;
  unique_tracks: number;
  unique_artists: number;
  unique_albums: number;
  unique_listeners: number;
  global_plays: number;
  global_listen_ms: number;
  vault_plays: number;
  vault_listen_ms: number;
  hires_plays: number;
  lossless_plays: number;
  hires_pct: number;
  lossless_pct: number;
  peak_hour: number;
  peak_hour_plays: number;
  top_album: string;
  top_album_artist: string;
  top_album_plays: number;
  top_artists: Array<{ artist: string; plays: number; ratio: number }>;
  top_albums: Array<{ album: string; artist: string; plays: number; listen_ms: number; ratio: number }>;
  top_songs: Array<{
    id: string;
    title: string;
    artist: string;
    album: string;
    cover_hash?: string;
    cover_url?: string;
    codec: string;
    bit_depth?: number;
    sample_rate?: number;
    plays: number;
  }>;
  sources: Array<{ source: string; plays: number; listen_ms: number; users: number; ratio: number }>;
  series: Array<{
    key: string;
    label: string;
    plays: number;
    listen_ms: number;
    hires_plays: number;
    hires_listen_ms: number;
  }>;
  live: {
    active_streams: number;
    active_users: number;
    active_listeners: Array<{
      user_id: number;
      username: string;
      display_name: string;
      source_client: string;
      last_active_at: number;
      track_title?: string;
      track_artist?: string;
      active_stream: boolean;
    }>;
    history?: Array<{
      at_unix: number;
      active_users: number;
      active_streams: number;
    }>;
    window_seconds: number;
    updated_at: number;
  };
}

export interface ApiStatsResponse {
  keys: {
    total: number;
    active: number;
    revoked: number;
    expired: number;
  };
  today: {
    day: string;
    tracks: number;
    unique_ips: number;
    budget_used: number;
    budget_total: number;
    budget_pct: number;
  };
  limits: ApiLimits;
  series: ApiChartPoint[];
  peak: number;
  has_traffic: boolean;
  top_ips: ApiTopIP[];
  r2_storage?: ApiR2StorageUsage;
  playback?: ApiGlobalPlaybackStats;
  uptime: string;
}

export interface ApiEvent {
  id: number;
  at_unix: number;
  at: string;
  kind: string;
  tone: 'success' | 'warning' | 'error' | 'neutral';
  detail: string;
  actor?: string;
}

export interface ApiStorageCrumb {
  name: string;
  path: string;
}

export interface ApiStorageFolder {
  name: string;
  path: string;
}

export interface ApiStorageObject {
  key: string;
  name: string;
  size: string;
  size_bytes: number;
  modified: string;
  download_url: string;
  track_id: string;
  title?: string;
  artist?: string;
  album?: string;
  meta_source?: 'tag' | 'inferred';
  cover_hash?: string;
  codec?: string;
  sample_rate?: number;
  bit_depth?: number;
  duration?: number;
}

export interface ApiUploadInitResponse {
  upload_id: string;
  chunk_size: number;
  max_size: number;
  auto_organize: boolean;
}

export interface ApiUploadChunkResponse {
  upload_id: string;
  received: number;
  total_size: number;
}

export interface ApiUploadCompleteResponse {
  key: string;
  outcome: string;
  track: {
    id: string;
    title: string;
    artist: string;
    album: string;
    cover_hash?: string;
    isrc?: string;
    codec?: string;
    sample_rate?: number;
    bit_depth?: number;
    duration?: number;
  };
}

export interface ApiStorageDeleteResponse {
  deleted: string[];
  failed: Array<{ key: string; error: string }>;
  deleted_count: number;
  failed_count: number;
  pruned_covers: number;
}

export interface ApiStorageResponse {
  available: boolean;
  reason?: string;
  bucket: string;
  prefix: string;
  status: '' | 'belum' | 'sudah';
  next: string;
  truncated: boolean;
  count_sudah: number;
  count_belum: number;
  segments: ApiStorageCrumb[];
  folders: ApiStorageFolder[];
  objects: ApiStorageObject[];
  r2_storage?: ApiR2StorageUsage;
}

export interface ApiIndexJobItem {
  key: string;
  target_key?: string;
  status: 'queued' | 'running' | 'ok' | 'failed' | 'canceled';
  percent?: number;
  bytes_done?: number;
  bytes_total?: number;
  outcome?: string;
  track_id?: string;
  error?: string;
}

export interface ApiIndexJob {
  id: string;
  kind?: 'index' | 'organize';
  status: 'running' | 'done' | 'partial' | 'failed' | 'canceled';
  percent?: number;
  total: number;
  done: number;
  ok: number;
  failed: number;
  canceled?: number;
  created_at: number;
  finished_at?: number;
  items: ApiIndexJobItem[];
}

export interface ApiOrganizeItem {
  track_id: string;
  title: string;
  artist: string;
  album: string;
  from: string;
  to: string;
}

export interface ApiOrganizePreviewResponse {
  total_tracks: number;
  already_organized: number;
  pending_count: number;
  pending: ApiOrganizeItem[];
}

export interface ApiOrganizeStartResponse {
  job_id: string;
  job?: ApiIndexJob;
  already_organized?: boolean;
  message?: string;
}

// ---- BANKSAL v2 Player Mandiri, Koleksi, Vault Pribadi & BYO R2 -----------

export interface ApiPlayerTrack {
  id: string;
  title: string;
  artist: string;
  album: string;
  album_artist?: string;
  track_no?: number;
  disc_no?: number;
  year?: number;
  duration_ms: number;
  duration: number;
  codec: string;
  container: string;
  quality: string;
  sample_rate?: number;
  bit_depth?: number;
  channels?: number;
  bitrate?: number;
  size_bytes: number;
  isrc?: string;
  cover_hash?: string;
  cover_url?: string;
  scope: 'global' | 'personal';
  visibility?: 'private' | 'public_stream' | 'public_download' | string;
  download_allowed?: boolean;
  download_deny_reason?: 'owner_stream_only' | 'tier_upgrade_required' | string;
  storage_id?: string | null;
  has_lyrics: boolean;
  lyrics_synced: boolean;
  favorite: boolean;
  added_at: number;
}

export interface ApiAlbumSummary {
  album: string;
  artist: string;
  year?: number;
  cover_hash?: string;
  cover_url?: string;
  track_count: number;
  duration_ms: number;
  scope: string;
  added_at: number;
}

export interface ApiArtistSummary {
  artist: string;
  album_count: number;
  track_count: number;
  cover_hash?: string;
  cover_url?: string;
}

export interface ApiStreamResponse {
  track_id: string;
  url: string;
  direct: boolean;
  expires_in: number;
  codec: string;
  container: string;
  quality: string;
  mime_type: string;
  sample_rate?: number;
  bit_depth?: number;
  channels?: number;
  bitrate?: number;
  size_bytes: number;
  scope: string;
}

export interface ApiLyricLine {
  time_ms: number;
  text: string;
}

export interface ApiLyricsResponse {
  track_id: string;
  synced: boolean;
  text: string;
  lines: ApiLyricLine[];
}

export interface ApiPlaylist {
  id: string;
  name: string;
  description: string;
  cover_hash?: string;
  cover_url?: string;
  track_count: number;
  duration_ms: number;
  created_at: number;
  updated_at: number;
}

export interface ApiHistoryItem {
  id: number;
  played_at: number;
  duration_played_ms: number;
  source_client: string;
  track: ApiPlayerTrack;
}

export interface ApiSubsonicTokenStatus {
  configured: boolean;
  username: string;
  created_at?: number;
  last_used_at?: number | null;
}

export interface ApiPersonalToken {
  id: string;
  name: string;
  scopes: string;
  created_at: number;
  last_used_at?: number | null;
  revoked_at?: number | null;
}

export interface ApiBYOStorageSummary {
  id: string;
  label: string;
  bucket: string;
  prefix?: string;
  status: string;
  used_bytes?: number;
  track_count?: number;
}

export interface ApiVaultQuota {
  tier: UserTier;
  tier_name?: string;
  tier_color?: TierBadgeColor;
  quota_bytes: number;
  quota_unlimited?: boolean;
  used_bytes: number;
  remaining_bytes: number;
  byo_enabled: boolean;
  byo_active: boolean;
  byo_purchased?: boolean;
  byo_purchased_at?: number;
  byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
  byo_expires_at?: number | null;
  byo_storages?: ApiBYOStorageSummary[];
}

export interface ApiBYOStorage {
  id: string;
  label: string;
  provider: string;
  endpoint: string;
  bucket: string;
  region: string;
  prefix: string;
  status: string;
  used_bytes?: number;
  track_count?: number;
  last_verified_at?: number | null;
  created_at: number;
  updated_at: number;
}

export interface ApiUserQuotaPatch {
  tier?: UserTier;
  storage_quota_bytes?: number;
  storage_quota_gb?: number;
  byo_storage_enabled?: boolean;
  byo_expires_at?: number | null;
}

export class ApiError extends Error {
  status: number;
  code: string;
  field?: string;
  detail?: string;
  retryAfter?: number;
  received?: number;
  jobId?: string;
  activeOrder?: ApiBillingOrder;
  session?: ApiSessionResponse;

  constructor(opts: {
    status: number;
    code: string;
    field?: string;
    detail?: string;
    retryAfter?: number;
    received?: number;
    jobId?: string;
    activeOrder?: ApiBillingOrder;
    session?: ApiSessionResponse;
  }) {
    super(opts.detail || opts.code || `HTTP ${opts.status}`);
    this.name = 'ApiError';
    this.status = opts.status;
    this.code = opts.code;
    this.field = opts.field;
    this.detail = opts.detail;
    this.retryAfter = opts.retryAfter;
    this.received = opts.received;
    this.jobId = opts.jobId;
    this.activeOrder = opts.activeOrder;
    this.session = opts.session;
  }
}

let csrfGetter: () => string = () => '';
let sessionGenGetter: () => number = () => 0;
let unauthorizedHandler: (() => void) | null = null;

export function configureApi(opts: {
  getCsrf: () => string;
  getSessionGen?: () => number;
  onUnauthorized?: () => void;
}) {
  csrfGetter = opts.getCsrf;
  sessionGenGetter = opts.getSessionGen ?? (() => 0);
  unauthorizedHandler = opts.onUnauthorized ?? null;
}

export function apiBase(): string {
  const raw = (import.meta.env.VITE_API_BASE as string | undefined) ?? '';
  return raw.replace(/\/+$/, '');
}

export function apiAssetUrl(path: string): string {
  if (!path) return '';
  if (path.startsWith('http://') || path.startsWith('https://')) return path;
  return `${apiBase()}${path.startsWith('/') ? path : `/${path}`}`;
}

const MUTATING = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

export async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  opts?: { skipUnauthorizedHook?: boolean; signal?: AbortSignal },
): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Accept-Language': i18n.lang,
  };
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }
  if (MUTATING.has(method.toUpperCase())) {
    const token = csrfGetter();
    if (token) {
      headers['X-CSRF-Token'] = token;
    }
  }

  const reqGen = sessionGenGetter();
  let resp: Response;
  try {
    resp = await fetch(`${apiBase()}${path}`, {
      method,
      credentials: 'include',
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: opts?.signal,
    });
  } catch (err) {
    if (opts?.signal?.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
      throw err;
    }
    throw new ApiError({
      status: 0,
      code: 'network_error',
      detail: tr(
        'Server unreachable. Check your connection and try again.',
        'Server tidak terjangkau. Periksa koneksi atau coba lagi.',
      ),
    });
  }

  const text = await resp.text();
  let data: Record<string, unknown> = {};
  if (text) {
    try {
      data = JSON.parse(text) as Record<string, unknown>;
    } catch {
      data = {};
    }
  }

  if (!resp.ok) {
    const retryHeader = resp.headers.get('Retry-After');
    const retryNum = retryHeader ? Number.parseInt(retryHeader, 10) : NaN;
    if (
      resp.status === 401 &&
      !opts?.skipUnauthorizedHook &&
      unauthorizedHandler &&
      reqGen === sessionGenGetter()
    ) {
      unauthorizedHandler();
    }
    const rawActive = data.active_order;
    const activeOrder =
      rawActive &&
      typeof rawActive === 'object' &&
      typeof (rawActive as Record<string, unknown>).id === 'string' &&
      typeof (rawActive as Record<string, unknown>).status === 'string'
        ? (rawActive as unknown as ApiBillingOrder)
        : undefined;
    const rawSession = data.session;
    const session =
      rawSession && typeof rawSession === 'object' && 'authenticated' in rawSession
        ? (rawSession as unknown as ApiSessionResponse)
        : undefined;
    throw new ApiError({
      status: resp.status,
      code: typeof data.error === 'string' ? data.error : `http_${resp.status}`,
      field: typeof data.field === 'string' ? data.field : undefined,
      detail: typeof data.detail === 'string' ? data.detail : undefined,
      retryAfter: Number.isFinite(retryNum) && retryNum > 0 ? retryNum : undefined,
      jobId: typeof data.job_id === 'string' ? data.job_id : undefined,
      activeOrder,
      session,
    });
  }

  return data as unknown as T;
}

export const api = {
  getSession: () =>
    request<ApiSessionResponse>('GET', '/api/v1/session', undefined, {
      skipUnauthorizedHook: true,
    }),

  login: (username: string, password: string) =>
    request<ApiSessionResponse>(
      'POST',
      '/api/v1/session',
      { username, password },
      { skipUnauthorizedHook: true },
    ),

  addAccount: (username: string, password: string) =>
    request<ApiSessionResponse>(
      'POST',
      '/api/v1/session/accounts',
      { username, password },
      { skipUnauthorizedHook: true },
    ),

  switchAccount: (userId: number) =>
    request<ApiSessionResponse>(
      'POST',
      '/api/v1/session/switch',
      { user_id: userId },
      { skipUnauthorizedHook: true },
    ),

  removeSessionAccount: (userId: number) =>
    request<ApiSessionResponse>(
      'DELETE',
      `/api/v1/session/accounts/${encodeURIComponent(String(userId))}`,
      undefined,
      { skipUnauthorizedHook: true },
    ),

  logout: () =>
    request<ApiSessionResponse>('DELETE', '/api/v1/session', undefined, {
      skipUnauthorizedHook: true,
    }),

  searchTracks: (q: string, limit = 15) => {
    const sp = new URLSearchParams({ q, limit: String(limit) });
    return request<{ tracks: ApiTrack[] }>('GET', `/api/v1/tracks?${sp}`);
  },

  listKeys: (params?: {
    q?: string;
    status?: string;
    sort?: string;
    page?: number;
    limit?: number;
    scope?: 'mine';
  }) => {
    const sp = new URLSearchParams();
    if (params?.q) sp.set('q', params.q);
    if (params?.status) sp.set('status', params.status);
    if (params?.sort) sp.set('sort', params.sort);
    if (params?.page) sp.set('page', String(params.page));
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.scope) sp.set('scope', params.scope);
    const qs = sp.toString();
    return request<ApiKeysListResponse>('GET', `/api/v1/keys${qs ? `?${qs}` : ''}`);
  },

  createKey: (input: ApiCreateKeyInput) =>
    request<{ key: ApiKey; plain: string }>('POST', '/api/v1/keys', input),

  revokeKey: (id: number) =>
    request<{ key: ApiKey }>('POST', `/api/v1/keys/${id}/revoke`),

  restoreKey: (id: number) =>
    request<{ key: ApiKey }>('POST', `/api/v1/keys/${id}/restore`),

  patchKey: (id: number, patch: ApiPatchKeyInput) =>
    request<{ key: ApiKey }>('PATCH', `/api/v1/keys/${id}`, patch),

  getKeySecret: (id: number) =>
    request<{ plain: string }>('GET', `/api/v1/keys/${id}/secret`),

  deleteKey: (id: number) =>
    request<{ deleted: boolean; id: number }>('DELETE', `/api/v1/keys/${id}`),

  revokeAllKeys: () =>
    request<{ revoked: number }>('POST', '/api/v1/keys/revoke-all'),

  listUsers: () => request<ApiUsersResponse>('GET', '/api/v1/users'),

  createUser: (input: {
    username: string;
    display?: string;
    role: 'owner' | 'member';
    password: string;
  }) => request<{ user: ApiUserDetail }>('POST', '/api/v1/users', input),

  patchUser: (id: number, input: { disabled?: boolean; password?: string }) =>
    request<{ user: ApiUserDetail }>('PATCH', `/api/v1/users/${id}`, input),

  deleteUser: (id: number) =>
    request<{
      deleted: boolean;
      username: string;
      cleanup_incomplete?: boolean;
      cleanup_retryable?: boolean;
      failed_blob_paths?: string[];
    }>('DELETE', `/api/v1/users/${id}`),

  getSettings: () => request<ApiSettingsResponse>('GET', '/api/v1/settings'),

  putSettings: (values: Partial<ApiSettingsValues> & { tier_templates?: ApiTierTemplates }) =>
    request<ApiSettingsResponse>('PUT', '/api/v1/settings', values),

  getProfile: () => request<{ user: ApiUser }>('GET', '/api/v1/me/profile'),
  checkUsernameAvailability: (username: string) =>
    request<{
      username: string;
      valid: boolean;
      available: boolean;
      unchanged: boolean;
      reason?: string;
    }>('GET', `/api/v1/me/username/check?username=${encodeURIComponent(username)}`),
  changeUsername: (input: { username: string; current_password: string }) =>
    request<{ ok: boolean; user: ApiUser }>('PATCH', '/api/v1/me/username', input),
  updateProfile: (input: {
    display_name?: string;
    bio?: string;
    email?: string;
    current_password?: string;
  }) =>
    request<{
      user: ApiUser;
      verification_sent?: boolean;
      pending_email?: string;
      expires_at?: number;
    }>('PATCH', '/api/v1/me/profile', input),
  requestEmailBind: (email?: string, currentPassword?: string) =>
    request<{ ok: boolean; pending_email: string; expires_at: number; user: ApiUser }>(
      'POST',
      '/api/v1/me/email/request',
      {
        ...(email ? { email } : {}),
        ...(currentPassword ? { current_password: currentPassword } : {}),
      },
    ),
  confirmEmailBind: (code: string) =>
    request<{ ok: boolean; user: ApiUser }>('POST', '/api/v1/me/email/confirm', { code }),
  cancelPendingEmail: () =>
    request<{ ok: boolean; user: ApiUser }>('DELETE', '/api/v1/me/email/pending'),
  requestPasswordChangeCode: () =>
    request<{ ok: boolean; expires_at: number; email_masked: string }>(
      'POST',
      '/api/v1/me/password/code',
      {},
    ),
  changePassword: (input: { current_password: string; new_password: string; code?: string }) =>
    request<{ ok: boolean; csrf?: string }>('POST', '/api/v1/me/password', input),
  requestPasswordReset: (email: string) =>
    request<{ ok: boolean; message: string }>('POST', '/api/v1/password-reset/request', { email }),
  confirmPasswordReset: (input: { email: string; code: string; new_password: string }) =>
    request<{ ok: boolean }>('POST', '/api/v1/password-reset/confirm', input),
  register: (input: {
    username: string;
    password: string;
    display_name?: string;
    email?: string;
    add_account?: boolean;
  }) =>
    request<ApiSessionResponse>('POST', '/api/v1/register', input, {
      skipUnauthorizedHook: input.add_account === true,
    }),
  deleteAvatar: () => request<{ user: ApiUser }>('DELETE', '/api/v1/me/avatar'),
  uploadAvatar: async (file: Blob) => {
    const headers: Record<string, string> = {
      Accept: 'application/json',
      'Accept-Language': i18n.lang,
      'Content-Type': file.type || 'image/jpeg',
    };
    const token = csrfGetter();
    if (token) headers['X-CSRF-Token'] = token;
    const reqGen = sessionGenGetter();
  let resp: Response;
    try {
      resp = await fetch(`${apiBase()}/api/v1/me/avatar`, {
        method: 'PUT',
        credentials: 'include',
        headers,
        body: file,
      });
    } catch {
      throw new ApiError({
        status: 0,
        code: 'network_error',
        detail: tr('Server unreachable.', 'Server tidak terjangkau.'),
      });
    }
    const data = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
    if (!resp.ok) {
      throw new ApiError({
        status: resp.status,
        code: String(data.error || 'avatar_upload_failed'),
        detail:
          typeof data.detail === 'string'
            ? data.detail
            : tr('Failed to upload avatar.', 'Gagal mengunggah avatar.'),
      });
    }
    return data as unknown as { user: ApiUser };
  },

  getStats: (params?: { period?: string; tz?: string; tz_offset?: number }) => {
    const qs = new URLSearchParams();
    if (params?.period) qs.set('period', params.period);
    if (params?.tz) qs.set('tz', params.tz);
    if (params?.tz_offset !== undefined) qs.set('tz_offset', String(params.tz_offset));
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<ApiStatsResponse>('GET', `/api/v1/stats${suffix}`);
  },

  getEvents: (limit = 50) =>
    request<{ events: ApiEvent[] }>('GET', `/api/v1/events?limit=${limit}`),

  listStorage: (
    params?: { prefix?: string; status?: string; after?: string; q?: string },
    opts?: { signal?: AbortSignal },
  ) => {
    const sp = new URLSearchParams();
    if (params?.prefix) sp.set('prefix', params.prefix);
    if (params?.status) sp.set('status', params.status);
    if (params?.after) sp.set('after', params.after);
    if (params?.q) sp.set('q', params.q);
    const qs = sp.toString();
    return request<ApiStorageResponse>('GET', `/api/v1/storage${qs ? `?${qs}` : ''}`, undefined, {
      signal: opts?.signal,
    });
  },

  startStorageIndex: (input: { keys?: string[]; mode?: 'belum'; prefix?: string }) =>
    request<{ job_id: string; job: ApiIndexJob }>('POST', '/api/v1/storage/index', input),

  getCurrentStorageJob: () =>
    request<{ job: ApiIndexJob | null }>('GET', '/api/v1/storage/jobs'),

  getStorageJob: (id: string) =>
    request<ApiIndexJob>('GET', `/api/v1/storage/jobs/${encodeURIComponent(id)}`),

  cancelStorageJob: (id: string) =>
    request<ApiIndexJob>('POST', `/api/v1/storage/jobs/${encodeURIComponent(id)}/cancel`),

  initStorageUpload: (input: {
    filename: string;
    size_bytes: number;
    prefix?: string;
    auto_organize?: boolean;
  }) => request<ApiUploadInitResponse>('POST', '/api/v1/storage/uploads', input),

  uploadStorageChunk: (
    uploadId: string,
    offset: number,
    chunk: Blob,
    opts?: { onProgress?: (loaded: number) => void; signal?: AbortSignal },
  ): Promise<ApiUploadChunkResponse> => {
    const url = `${apiBase()}/api/v1/storage/uploads/${encodeURIComponent(uploadId)}?offset=${offset}`;
    const token = csrfGetter();

    // Gunakan XMLHttpRequest di browser nyata untuk progres unggah per-byte realtime.
    // Pada lingkungan uji (Vitest/jsdom), fallback ke fetch agar fetchMock menangkapnya.
    if (import.meta.env.MODE !== 'test' && typeof XMLHttpRequest !== 'undefined') {
      return new Promise<ApiUploadChunkResponse>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open('PUT', url, true);
        xhr.withCredentials = true;
        xhr.setRequestHeader('Content-Type', 'application/octet-stream');
        xhr.setRequestHeader('Accept', 'application/json');
        xhr.setRequestHeader('Accept-Language', i18n.lang);
        if (token) xhr.setRequestHeader('X-CSRF-Token', token);

        const onAbort = () => xhr.abort();
        if (opts?.signal) {
          if (opts.signal.aborted) {
            reject(new DOMException('Aborted', 'AbortError'));
            return;
          }
          opts.signal.addEventListener('abort', onAbort, { once: true });
        }

        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable && opts?.onProgress) {
            opts.onProgress(ev.loaded);
          }
        };

        xhr.onload = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          let payload: Record<string, unknown> = {};
          try {
            payload = xhr.responseText ? (JSON.parse(xhr.responseText) as Record<string, unknown>) : {};
          } catch {
            // abaikan bukan JSON
          }
          if (xhr.status === 401) {
            unauthorizedHandler?.();
          }
          if (xhr.status >= 200 && xhr.status < 300) {
            resolve(payload as unknown as ApiUploadChunkResponse);
            return;
          }
          reject(
            new ApiError({
              status: xhr.status,
              code: typeof payload.error === 'string' ? payload.error : `http_${xhr.status}`,
              detail: typeof payload.detail === 'string' ? payload.detail : undefined,
              received: typeof payload.received === 'number' ? payload.received : undefined,
            }),
          );
        };

        xhr.onerror = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          reject(
            new ApiError({
              status: 0,
              code: 'network_error',
              detail: tr(
                'Connection interrupted while uploading file chunk.',
                'Koneksi terputus saat mengunggah potongan berkas.',
              ),
            }),
          );
        };

        xhr.onabort = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          reject(new DOMException('Aborted', 'AbortError'));
        };

        xhr.send(chunk);
      });
    }

    const headers: Record<string, string> = {
      Accept: 'application/json',
      'Accept-Language': i18n.lang,
      'Content-Type': 'application/octet-stream',
    };
    if (token) headers['X-CSRF-Token'] = token;

    return fetch(url, {
      method: 'PUT',
      credentials: 'include',
      headers,
      body: chunk,
      signal: opts?.signal,
    }).then(async (resp) => {
      if (opts?.onProgress) opts.onProgress(chunk.size);
      const payload = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
      if (resp.status === 401) unauthorizedHandler?.();
      if (!resp.ok) {
        throw new ApiError({
          status: resp.status,
          code: typeof payload.error === 'string' ? payload.error : `http_${resp.status}`,
          detail: typeof payload.detail === 'string' ? payload.detail : undefined,
          received: typeof payload.received === 'number' ? payload.received : undefined,
        });
      }
      return payload as unknown as ApiUploadChunkResponse;
    });
  },

  completeStorageUpload: (uploadId: string) =>
    request<ApiUploadCompleteResponse>(
      'POST',
      `/api/v1/storage/uploads/${encodeURIComponent(uploadId)}/complete`,
    ),

  cancelStorageUpload: (uploadId: string) =>
    request<void>('DELETE', `/api/v1/storage/uploads/${encodeURIComponent(uploadId)}`),

  deleteStorageObjects: (input: { keys: string[]; delete_file?: boolean }) =>
    request<ApiStorageDeleteResponse>('POST', '/api/v1/storage/delete', input),

  previewStorageOrganize: (prefix?: string) => {
    const qs = prefix ? `?prefix=${encodeURIComponent(prefix)}` : '';
    return request<ApiOrganizePreviewResponse>('GET', `/api/v1/storage/organize${qs}`);
  },

  startStorageOrganize: (prefix?: string) =>
    request<ApiOrganizeStartResponse>('POST', '/api/v1/storage/organize', {
      prefix: prefix || '',
    }),

  // ---- BANKSAL v2 Native Player API ---------------------------------------

  listLibraryAlbums: (params?: {
    scope?: LibraryScope;
    q?: string;
    sort?: 'recent' | 'name' | 'artist' | 'year';
    limit?: number;
    offset?: number;
  }) => {
    const sp = new URLSearchParams();
    if (params?.scope) sp.set('scope', params.scope);
    if (params?.q) sp.set('q', params.q);
    if (params?.sort) sp.set('sort', params.sort);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ albums: ApiAlbumSummary[]; total: number; scope: LibraryScope }>(
      'GET',
      `/api/v1/library/albums${qs ? `?${qs}` : ''}`,
    );
  },

  listLibraryArtists: (params?: {
    scope?: LibraryScope;
    q?: string;
    limit?: number;
    offset?: number;
  }) => {
    const sp = new URLSearchParams();
    if (params?.scope) sp.set('scope', params.scope);
    if (params?.q) sp.set('q', params.q);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ artists: ApiArtistSummary[]; total: number; scope: LibraryScope }>(
      'GET',
      `/api/v1/library/artists${qs ? `?${qs}` : ''}`,
    );
  },

  listLibraryTracks: (params?: {
    scope?: LibraryScope;
    q?: string;
    artist?: string;
    album?: string;
    storage_id?: string;
    limit?: number;
    offset?: number;
  }) => {
    const sp = new URLSearchParams();
    if (params?.scope) sp.set('scope', params.scope);
    if (params?.q) sp.set('q', params.q);
    if (params?.artist) sp.set('artist', params.artist);
    if (params?.album) sp.set('album', params.album);
    if (params?.storage_id) sp.set('storage_id', params.storage_id);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ tracks: ApiPlayerTrack[]; total: number; scope: LibraryScope }>(
      'GET',
      `/api/v1/library/tracks${qs ? `?${qs}` : ''}`,
    );
  },

  getLibraryTrack: (trackId: string) =>
    request<{ track: ApiPlayerTrack }>('GET', `/api/v1/library/tracks/${encodeURIComponent(trackId)}`),

  getTrackStream: (trackId: string) =>
    request<ApiStreamResponse>('GET', `/api/v1/library/tracks/${encodeURIComponent(trackId)}/stream`),

  getTrackLyrics: (trackId: string) =>
    request<ApiLyricsResponse>('GET', `/api/v1/library/tracks/${encodeURIComponent(trackId)}/lyrics`),

  // ---- Koleksi Personal: Playlist, Favorit, Riwayat -----------------------

  listPlaylists: () => request<{ playlists: ApiPlaylist[] }>('GET', '/api/v1/playlists'),

  createPlaylist: (input: { name: string; description?: string }) =>
    request<{ playlist: ApiPlaylist }>('POST', '/api/v1/playlists', input),

  getPlaylist: (id: string) =>
    request<{ playlist: ApiPlaylist; tracks: ApiPlayerTrack[] }>(
      'GET',
      `/api/v1/playlists/${encodeURIComponent(id)}`,
    ),

  patchPlaylist: (id: string, input: { name: string; description?: string }) =>
    request<{ playlist: ApiPlaylist }>('PATCH', `/api/v1/playlists/${encodeURIComponent(id)}`, input),

  deletePlaylist: (id: string) =>
    request<{ deleted: boolean }>('DELETE', `/api/v1/playlists/${encodeURIComponent(id)}`),

  addPlaylistTrack: (playlistId: string, trackId: string) =>
    request<{ added: boolean }>(
      'POST',
      `/api/v1/playlists/${encodeURIComponent(playlistId)}/tracks`,
      { track_id: trackId },
    ),

  removePlaylistTrack: (playlistId: string, position: number) =>
    request<{ removed: boolean }>(
      'DELETE',
      `/api/v1/playlists/${encodeURIComponent(playlistId)}/tracks/${position}`,
    ),

  listFavorites: (limit = 200) =>
    request<{ tracks: ApiPlayerTrack[] }>('GET', `/api/v1/favorites?limit=${limit}`),

  addFavorite: (trackId: string) =>
    request<{ favorite: boolean }>('PUT', `/api/v1/favorites/${encodeURIComponent(trackId)}`),

  removeFavorite: (trackId: string) =>
    request<{ favorite: boolean }>('DELETE', `/api/v1/favorites/${encodeURIComponent(trackId)}`),

  listHistory: (limit = 50) =>
    request<{ history: ApiHistoryItem[] }>('GET', `/api/v1/history?limit=${limit}`),

  recordHistory: (trackId: string, durationPlayedMS: number, sourceClient = 'web') =>
    request<{ recorded: boolean }>('POST', '/api/v1/history', {
      track_id: trackId,
      duration_played_ms: Math.round(durationPlayedMS),
      source_client: sourceClient,
    }),

  // ---- Kredensial OpenSubsonic & Token API Native -------------------------

  getSubsonicToken: () => request<ApiSubsonicTokenStatus>('GET', '/api/v1/me/subsonic-token'),

  createSubsonicToken: () =>
    request<{ username: string; app_password: string }>('POST', '/api/v1/me/subsonic-token'),

  deleteSubsonicToken: () => request<{ deleted: boolean }>('DELETE', '/api/v1/me/subsonic-token'),

  listApiTokens: () => request<{ tokens: ApiPersonalToken[] }>('GET', '/api/v1/me/tokens'),

  createApiToken: (name: string, scopes = 'player') =>
    request<{ token: ApiPersonalToken; plain: string }>('POST', '/api/v1/me/tokens', {
      name,
      scopes,
    }),

  revokeApiToken: (id: string) =>
    request<{ revoked: boolean }>('DELETE', `/api/v1/me/tokens/${encodeURIComponent(id)}`),

  getMeOverview: (params?: { period?: string; tz?: string; tz_offset?: number }) => {
    const sp = new URLSearchParams();
    if (params?.period) sp.set('period', params.period);
    if (params?.tz) sp.set('tz', params.tz);
    if (params?.tz_offset !== undefined) sp.set('tz_offset', String(params.tz_offset));
    const qs = sp.toString();
    return request<ApiMeOverview>('GET', `/api/v1/me/overview${qs ? `?${qs}` : ''}`);
  },

  // ---- Vault Pribadi & BYO R2 ---------------------------------------------

  getVaultQuota: () => request<ApiVaultQuota>('GET', '/api/v1/me/vault/quota'),

  listVaultTracks: (params?: { storage_id?: string; limit?: number; offset?: number }) => {
    const sp = new URLSearchParams();
    if (params?.storage_id) sp.set('storage_id', params.storage_id);
    if (params?.limit) sp.set('limit', String(params.limit));
    if (params?.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return request<{ tracks: ApiPlayerTrack[]; total: number }>(
      'GET',
      `/api/v1/me/vault/tracks${qs ? `?${qs}` : ''}`,
    );
  },

  initVaultUpload: (input: { filename: string; size_bytes: number; storage_id?: string }) =>
    request<ApiUploadInitResponse>('POST', '/api/v1/me/vault/uploads', input),

  uploadVaultChunk: (
    uploadId: string,
    offset: number,
    chunk: Blob,
    opts?: { onProgress?: (loaded: number) => void; signal?: AbortSignal },
  ): Promise<ApiUploadChunkResponse> => {
    const url = `${apiBase()}/api/v1/me/vault/uploads/${encodeURIComponent(uploadId)}?offset=${offset}`;
    const token = csrfGetter();

    if (import.meta.env.MODE !== 'test' && typeof XMLHttpRequest !== 'undefined') {
      return new Promise<ApiUploadChunkResponse>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        xhr.open('PUT', url, true);
        xhr.withCredentials = true;
        xhr.setRequestHeader('Content-Type', 'application/octet-stream');
        xhr.setRequestHeader('Accept', 'application/json');
        xhr.setRequestHeader('Accept-Language', i18n.lang);
        if (token) xhr.setRequestHeader('X-CSRF-Token', token);

        const onAbort = () => xhr.abort();
        if (opts?.signal) {
          if (opts.signal.aborted) {
            reject(new DOMException('Aborted', 'AbortError'));
            return;
          }
          opts.signal.addEventListener('abort', onAbort, { once: true });
        }

        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable && opts?.onProgress) {
            opts.onProgress(ev.loaded);
          }
        };

        xhr.onload = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          let payload: Record<string, unknown> = {};
          try {
            payload = xhr.responseText ? (JSON.parse(xhr.responseText) as Record<string, unknown>) : {};
          } catch {
            // abaikan bukan JSON
          }
          if (xhr.status === 401) {
            unauthorizedHandler?.();
          }
          if (xhr.status >= 200 && xhr.status < 300) {
            resolve(payload as unknown as ApiUploadChunkResponse);
            return;
          }
          reject(
            new ApiError({
              status: xhr.status,
              code: typeof payload.error === 'string' ? payload.error : `http_${xhr.status}`,
              detail: typeof payload.detail === 'string' ? payload.detail : undefined,
              received: typeof payload.received === 'number' ? payload.received : undefined,
            }),
          );
        };

        xhr.onerror = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          reject(
            new ApiError({
              status: 0,
              code: 'network_error',
              detail: tr(
                'Connection interrupted while uploading chunk to Vault.',
                'Koneksi terputus saat mengunggah chunk ke Vault.',
              ),
            }),
          );
        };

        xhr.onabort = () => {
          opts?.signal?.removeEventListener('abort', onAbort);
          reject(new DOMException('Aborted', 'AbortError'));
        };

        xhr.send(chunk);
      });
    }

    const headers: Record<string, string> = {
      Accept: 'application/json',
      'Accept-Language': i18n.lang,
      'Content-Type': 'application/octet-stream',
    };
    if (token) headers['X-CSRF-Token'] = token;

    return fetch(url, {
      method: 'PUT',
      credentials: 'include',
      headers,
      body: chunk,
      signal: opts?.signal,
    }).then(async (resp) => {
      if (opts?.onProgress) opts.onProgress(chunk.size);
      const payload = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
      if (resp.status === 401) unauthorizedHandler?.();
      if (!resp.ok) {
        throw new ApiError({
          status: resp.status,
          code: typeof payload.error === 'string' ? payload.error : `http_${resp.status}`,
          detail: typeof payload.detail === 'string' ? payload.detail : undefined,
          received: typeof payload.received === 'number' ? payload.received : undefined,
        });
      }
      return payload as unknown as ApiUploadChunkResponse;
    });
  },

  completeVaultUpload: (uploadId: string) =>
    request<{ key: string; outcome: string; track: ApiPlayerTrack; used_bytes: number }>(
      'POST',
      `/api/v1/me/vault/uploads/${encodeURIComponent(uploadId)}/complete`,
    ),

  cancelVaultUpload: (uploadId: string) =>
    request<{ canceled: boolean }>(
      'DELETE',
      `/api/v1/me/vault/uploads/${encodeURIComponent(uploadId)}`,
    ),

  deleteVaultTracks: (trackIds: string[]) =>
    request<{ deleted: number; used_bytes: number }>('POST', '/api/v1/me/vault/delete', {
      track_ids: trackIds,
    }),

  setVaultVisibility: (trackIds: string[], visibility: 'private' | 'public_stream' | 'public_download') =>
    request<{ updated: number; visibility: string }>('PATCH', '/api/v1/me/vault/visibility', {
      track_ids: trackIds,
      visibility,
    }),

  updateVaultTrack: (
    trackId: string,
    patch: {
      title?: string;
      artist?: string;
      album?: string;
      album_artist?: string;
      track_no?: number | null;
    },
  ) =>
    request<{ track: ApiPlayerTrack }>(
      'PATCH',
      `/api/v1/me/vault/tracks/${encodeURIComponent(trackId)}`,
      patch,
    ),

  listBYOStorages: () =>
    request<{ byo_active: boolean; storages: ApiBYOStorage[] }>('GET', '/api/v1/me/byo-storage'),

  putBYOStorage: (input: {
    id?: string;
    label: string;
    endpoint: string;
    bucket: string;
    region?: string;
    prefix?: string;
    access_key: string;
    secret_key: string;
  }) => request<{ storage: ApiBYOStorage }>('PUT', '/api/v1/me/byo-storage', input),

  deleteBYOStorage: (id: string) =>
    request<{ deleted: boolean }>('DELETE', `/api/v1/me/byo-storage/${encodeURIComponent(id)}`),

  testBYOStorage: (id: string) =>
    request<{ status: string; ok: boolean }>(
      'POST',
      `/api/v1/me/byo-storage/${encodeURIComponent(id)}/test`,
    ),

  syncBYOStorage: (id: string) =>
    request<{ job_id: string; job: ApiIndexJob }>(
      'POST',
      `/api/v1/me/byo-storage/${encodeURIComponent(id)}/sync`,
    ),

  getBYOJob: (id: string) =>
    request<ApiIndexJob>('GET', `/api/v1/me/byo-storage/jobs/${encodeURIComponent(id)}`),

  cancelBYOJob: (id: string) =>
    request<ApiIndexJob>('POST', `/api/v1/me/byo-storage/jobs/${encodeURIComponent(id)}/cancel`),

  // ---- Admin Kuota & BYO Unlock -------------------------------------------

  patchUserQuota: (id: number, patch: ApiUserQuotaPatch) =>
    request<{ user: ApiUserDetail }>('PATCH', `/api/v1/users/${id}/quota`, patch),

  // ---- Admin Custom Tiers (v12) -------------------------------------------

  listTiers: () =>
    request<{ tiers: ApiTierDef[]; default_slug: string; colors: TierBadgeColor[] }>(
      'GET',
      '/api/v1/tiers',
    ),

  createTier: (input: ApiTierInput) =>
    request<{ tier: ApiTierDef }>('POST', '/api/v1/tiers', input),

  updateTier: (slug: string, input: ApiTierInput) =>
    request<{ tier: ApiTierDef }>('PUT', `/api/v1/tiers/${encodeURIComponent(slug)}`, input),

  deleteTier: (slug: string) =>
    request<{ deleted: boolean; slug: string }>(
      'DELETE',
      `/api/v1/tiers/${encodeURIComponent(slug)}`,
    ),

  // ---- Billing Multi-Provider (Mayar V2 + QRIS Mandiri) -------------------

  getBillingPlans: () => request<ApiBillingPlansResponse>('GET', '/api/v1/billing/plans'),

  getBillingChannels: () => request<ApiBillingChannelsResponse>('GET', '/api/v1/billing/channels'),

  createBillingCheckout: (input: ApiBillingCheckoutInput) =>
    request<{ order: ApiBillingOrder }>('POST', '/api/v1/billing/checkout', input),

  listBillingOrders: () => request<{ orders: ApiBillingOrder[] }>('GET', '/api/v1/billing/orders'),

  getBillingOrder: (id: string) =>
    request<{ order: ApiBillingOrder }>('GET', `/api/v1/billing/orders/${encodeURIComponent(id)}`),

  confirmBillingOrder: (id: string, payerNote?: string) =>
    request<{ order: ApiBillingOrder }>(
      'POST',
      `/api/v1/billing/orders/${encodeURIComponent(id)}/confirm`,
      { payer_note: payerNote ?? '' },
    ),

  cancelBillingOrder: (id: string) =>
    request<{ order: ApiBillingOrder }>(
      'POST',
      `/api/v1/billing/orders/${encodeURIComponent(id)}/cancel`,
      {},
    ),

  getBillingSubscription: () =>
    request<ApiBillingSubscriptionResponse>('GET', '/api/v1/billing/subscription'),

  getAdminBillingConfig: () =>
    request<ApiAdminBillingConfigResponse>('GET', '/api/v1/admin/billing/config'),

  putAdminBillingConfig: (input: ApiAdminBillingConfigInput) =>
    request<ApiAdminBillingConfigResponse>('PUT', '/api/v1/admin/billing/config', input),

  approveAdminBillingOrder: (id: string, allowExpired = false) =>
    request<{ order: ApiBillingOrder; pending_review_count: number }>(
      'POST',
      `/api/v1/admin/billing/orders/${encodeURIComponent(id)}/approve`,
      { allow_expired: allowExpired },
    ),

  rejectAdminBillingOrder: (id: string, reason?: string) =>
    request<{ order: ApiBillingOrder; pending_review_count: number }>(
      'POST',
      `/api/v1/admin/billing/orders/${encodeURIComponent(id)}/reject`,
      { reason: reason ?? '' },
    ),

  listAdminBilling: () =>
    request<{
      billing_enabled: boolean;
      active_providers: string[];
      pending_review_count: number;
      transactions: ApiAdminBillingOrder[];
      webhook_deliveries: Array<{
        id: number;
        transaction_id?: string;
        event_type: string;
        verified: boolean;
        status: string;
        attempt_count: number;
        last_error?: string;
        created_at: number;
      }>;
    }>('GET', '/api/v1/admin/billing/transactions'),
};

export interface ApiQRISInfo {
  valid: boolean;
  point_of_initiation?: string;
  merchant_name?: string;
  merchant_city?: string;
  postal_code?: string;
  has_amount?: boolean;
  raw_amount?: string;
}

export interface ApiAdminBillingConfigResponse {
  billing_enabled: boolean;
  active_providers: string[];
  mayar_configured: boolean;
  mayar_env: string;
  mayar_enabled: boolean;
  webhook_url_mayar: string;
  qris_manual_enabled: boolean;
  qris_static_payload: string;
  qris_source: 'db' | 'env' | 'none';
  qris_info: ApiQRISInfo | null;
  qris_error?: string;
  qris_unique_code: boolean;
  qris_ttl_minutes: number;
  qris_inject_meta: boolean;
  byo_enabled: boolean;
  byo_price_idr: number;
  byo_min_price_idr?: number;
  byo_max_price_idr?: number;
  pending_review_count: number;
}

export interface ApiAdminBillingConfigInput {
  mayar_enabled?: boolean;
  qris_manual_enabled?: boolean;
  qris_static_payload?: string;
  qris_unique_code?: boolean;
  qris_ttl_minutes?: number;
  qris_inject_meta?: boolean;
  byo_enabled?: boolean;
  byo_price_idr?: number;
}

export interface ApiBillingBYOAddon {
  enabled: boolean;
  price_idr: number;
  billing_period: 'once';
}

export interface ApiBillingPlan {
  slug: string;
  name: string;
  badge_color: TierBadgeColor;
  sort_order?: number;
  description: string;
  price_monthly_idr: number;
  price_yearly_idr: number;
  can_stream: boolean;
  can_download: boolean;
  exempt_stream_quota: boolean;
  byo_enabled: boolean;
  vault_quota_gb: number;
  vault_unlimited: boolean;
}

export interface ApiBillingPlansResponse {
  billing_enabled: boolean;
  active_providers?: string[];
  donation_min_idr: number;
  donation_max_idr: number;
  byo_addon?: ApiBillingBYOAddon;
  plans: ApiBillingPlan[];
}

export interface ApiBillingChannel {
  code: string;
  provider?: string;
  name: string;
  type: string;
  image_url?: string;
}

export interface ApiBillingChannelsResponse {
  billing_enabled: boolean;
  active_providers?: string[];
  channels: ApiBillingChannel[];
}

export interface ApiBillingInstrument {
  kind: 'qris' | 'va' | 'ewallet' | 'retail';
  channel_code: string;
  qr_string?: string;
  qr_image_url?: string;
  merchant_name?: string;
  merchant_city?: string;
  bank_code?: string;
  va_number?: string;
  payment_code?: string;
  action_url?: string;
  expires_at_ms?: number;
}

export interface ApiBillingOrder {
  id: string;
  provider?: string;
  kind: 'subscription' | 'byo_unlock' | 'donation';
  tier_slug?: string;
  billing_period?: 'monthly' | 'yearly' | 'once';
  base_amount_idr?: number;
  unique_code?: number;
  amount_idr: number;
  channel_code: string;
  status: 'creating' | 'pending' | 'awaiting_verification' | 'paid' | 'expired' | 'failed' | 'cancelled';
  mayar_transaction_id?: string;
  payment_link?: string;
  instrument?: ApiBillingInstrument | null;
  instrument_expires_at?: number;
  invoice_expires_at?: number;
  period_start?: number;
  period_end?: number;
  payer_note?: string;
  reviewed_at?: number;
  last_error?: string;
  reused?: boolean;
  created_at: number;
  updated_at: number;
}

export interface ApiAdminBillingOrder extends ApiBillingOrder {
  user_id: number;
  username?: string;
  display_name?: string;
}

export interface ApiBillingCheckoutInput {
  kind: 'subscription' | 'byo_unlock' | 'donation';
  tier_slug?: string;
  billing_period?: 'monthly' | 'yearly' | 'once';
  amount_idr?: number;
  channel_code: string;
  mobile?: string;
  email?: string;
  cashtag?: string;
}

export interface ApiBillingSubscription {
  user_id: number;
  tier_slug: string;
  status: 'active' | 'grace' | 'expired';
  billing_period: string;
  current_period_start: number;
  current_period_end: number;
  grace_until: number;
  last_transaction_id?: string;
  updated_at: number;
}

export interface ApiBillingSubscriptionResponse {
  billing_enabled: boolean;
  is_owner: boolean;
  tier: string;
  tier_name: string;
  tier_color: TierBadgeColor;
  tier_sort_order?: number;
  tier_price_monthly_idr?: number;
  tier_source: 'manual' | 'subscription';
  access_active: boolean;
  in_grace: boolean;
  byo_active?: boolean;
  byo_purchased?: boolean;
  byo_purchased_at?: number;
  byo_permanent?: boolean;
  byo_source?: 'owner' | 'lifetime' | 'tier' | 'manual' | 'none';
  subscription: ApiBillingSubscription | null;
}
