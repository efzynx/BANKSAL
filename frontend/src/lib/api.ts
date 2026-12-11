// Klien API terketik untuk /api/v1/*. Selalu mengirim credentials: "include"
// agar cookie sesi SameSite=Strict ikut terkirim lintas subdomain, dan selalu
// menyertakan X-CSRF-Token untuk semua mutasi.

export interface ApiUser {
  id: number;
  username: string;
  display: string;
  role: 'owner' | 'member';
}

export interface ApiServerInfo {
  version: string;
  library_mode: string;
  storage: string;
  dashboard?: string;
}

export interface ApiSessionResponse {
  authenticated: boolean;
  csrf?: string;
  user?: ApiUser;
  server: ApiServerInfo;
}

export interface ApiLimits {
  days: number;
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
  days?: number;
  unlimited?: boolean;
  daily_tracks?: number;
  daily_gb?: number;
  slots?: number;
}

export interface ApiPatchKeyInput {
  note?: string;
  status?: 'aktif' | 'dicabut';
  days?: number;
  unlimited?: boolean;
  daily_tracks?: number;
  daily_gb?: number;
  slots?: number;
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
}

export interface ApiSettingsResponse {
  settings: ApiSettingsValues;
  budget_used: number;
  budget_total: number;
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
}

export interface ApiIndexJobItem {
  key: string;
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

export class ApiError extends Error {
  status: number;
  code: string;
  field?: string;
  detail?: string;
  retryAfter?: number;
  jobId?: string;

  constructor(opts: {
    status: number;
    code: string;
    field?: string;
    detail?: string;
    retryAfter?: number;
    jobId?: string;
  }) {
    super(opts.detail || opts.code || `HTTP ${opts.status}`);
    this.name = 'ApiError';
    this.status = opts.status;
    this.code = opts.code;
    this.field = opts.field;
    this.detail = opts.detail;
    this.retryAfter = opts.retryAfter;
    this.jobId = opts.jobId;
  }
}

let csrfGetter: () => string = () => '';
let unauthorizedHandler: (() => void) | null = null;

export function configureApi(opts: {
  getCsrf: () => string;
  onUnauthorized?: () => void;
}) {
  csrfGetter = opts.getCsrf;
  unauthorizedHandler = opts.onUnauthorized ?? null;
}

export function apiBase(): string {
  const raw = (import.meta.env.VITE_API_BASE as string | undefined) ?? '';
  return raw.replace(/\/+$/, '');
}

const MUTATING = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

export async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  opts?: { skipUnauthorizedHook?: boolean },
): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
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

  let resp: Response;
  try {
    resp = await fetch(`${apiBase()}${path}`, {
      method,
      credentials: 'include',
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new ApiError({
      status: 0,
      code: 'network_error',
      detail: 'Server tidak terjangkau. Periksa koneksi atau coba lagi.',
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
    if (resp.status === 401 && !opts?.skipUnauthorizedHook && unauthorizedHandler) {
      unauthorizedHandler();
    }
    throw new ApiError({
      status: resp.status,
      code: typeof data.error === 'string' ? data.error : `http_${resp.status}`,
      field: typeof data.field === 'string' ? data.field : undefined,
      detail: typeof data.detail === 'string' ? data.detail : undefined,
      retryAfter: Number.isFinite(retryNum) && retryNum > 0 ? retryNum : undefined,
      jobId: typeof data.job_id === 'string' ? data.job_id : undefined,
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

  getSettings: () => request<ApiSettingsResponse>('GET', '/api/v1/settings'),

  putSettings: (values: ApiSettingsValues) =>
    request<ApiSettingsResponse>('PUT', '/api/v1/settings', values),

  getStats: () => request<ApiStatsResponse>('GET', '/api/v1/stats'),

  getEvents: (limit = 50) =>
    request<{ events: ApiEvent[] }>('GET', `/api/v1/events?limit=${limit}`),

  listStorage: (params?: { prefix?: string; status?: string; after?: string }) => {
    const sp = new URLSearchParams();
    if (params?.prefix) sp.set('prefix', params.prefix);
    if (params?.status) sp.set('status', params.status);
    if (params?.after) sp.set('after', params.after);
    const qs = sp.toString();
    return request<ApiStorageResponse>('GET', `/api/v1/storage${qs ? `?${qs}` : ''}`);
  },

  startStorageIndex: (input: { keys?: string[]; mode?: 'belum'; prefix?: string }) =>
    request<{ job_id: string; job: ApiIndexJob }>('POST', '/api/v1/storage/index', input),

  getCurrentStorageJob: () =>
    request<{ job: ApiIndexJob | null }>('GET', '/api/v1/storage/jobs'),

  getStorageJob: (id: string) =>
    request<ApiIndexJob>('GET', `/api/v1/storage/jobs/${encodeURIComponent(id)}`),

  cancelStorageJob: (id: string) =>
    request<ApiIndexJob>('POST', `/api/v1/storage/jobs/${encodeURIComponent(id)}/cancel`),
};
