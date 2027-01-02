import {
  api,
  apiAssetUrl,
  configureApi,
  type ApiServerInfo,
  type ApiSessionAccount,
  type ApiSessionResponse,
  type ApiUser,
} from './api';
import { setOfflineAccount } from './offline.svelte';

export interface SessionState {
  loading: boolean;
  authenticated: boolean;
  csrf: string;
  user: ApiUser | null;
  accounts: ApiSessionAccount[];
  server: ApiServerInfo;
  uptime: string;
  healthy: boolean;
}

const defaultServer: ApiServerInfo = {
  version: 'dev',
  library_mode: 'local',
  storage: 'disk',
  registration_open: false,
};

export const session: SessionState = $state({
  loading: true,
  authenticated: false,
  csrf: '',
  user: null,
  accounts: [],
  server: { ...defaultServer },
  uptime: '',
  healthy: true,
});

let sessionGeneration = 0;

export function applySessionPayload(data: ApiSessionResponse) {
  applyPayload(data);
}

function applyPayload(data: ApiSessionResponse) {
  const prevUserId = session.user?.id ?? null;
  const prevCsrf = session.csrf;
  session.authenticated = Boolean(data.authenticated && data.user);
  session.csrf = data.csrf ?? '';
  session.user = data.user ?? null;
  if (prevUserId !== (session.user?.id ?? null) || prevCsrf !== session.csrf) {
    sessionGeneration += 1;
  }
  if (data.accounts && data.accounts.length > 0) {
    session.accounts = data.accounts;
  } else if (data.authenticated && data.user) {
    session.accounts = [
      {
        id: data.user.id,
        username: data.user.username,
        display: data.user.display,
        avatar_url: data.user.avatar_url,
        role: data.user.role,
        tier: data.user.tier,
        tier_name: data.user.tier_name,
        tier_color: data.user.tier_color,
        active: true,
      },
    ];
  } else {
    session.accounts = [];
  }
  session.server = data.server ?? { ...defaultServer };
  session.healthy = true;
  setOfflineAccount(session.user?.id ?? null);
}

export function clearSession() {
  sessionGeneration += 1;
  session.authenticated = false;
  session.csrf = '';
  session.user = null;
  session.accounts = [];
  setOfflineAccount(null);
}

export async function loadSession(): Promise<boolean> {
  session.loading = true;
  try {
    const data = await api.getSession();
    applyPayload(data);
    return session.authenticated;
  } catch {
    session.healthy = false;
    clearSession();
    return false;
  } finally {
    session.loading = false;
  }
}

export async function signIn(username: string, password: string): Promise<ApiSessionResponse> {
  const data = await api.login(username, password);
  applyPayload(data);
  session.loading = false;
  return data;
}

export async function addAccount(username: string, password: string): Promise<ApiSessionResponse> {
  const data = await api.addAccount(username, password);
  applyPayload(data);
  session.loading = false;
  return data;
}

async function detachBrowserPush(): Promise<void> {
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator) || !('PushManager' in window)) {
    return;
  }
  try {
    const reg = await navigator.serviceWorker.ready;
    const sub = await reg.pushManager.getSubscription();
    if (sub) {
      await fetch(apiAssetUrl('/api/v1/push/subscribe'), {
        method: 'DELETE',
        credentials: 'include',
        headers: {
          'Content-Type': 'application/json',
          ...(session.csrf ? { 'X-CSRF-Token': session.csrf } : {}),
        },
        body: JSON.stringify({ endpoint: sub.endpoint }),
      }).catch(() => {});
      await sub.unsubscribe().catch(() => {});
    }
  } catch {
    /* ignore unsupported/restricted push state */
  }
}

export async function switchAccount(userId: number): Promise<ApiSessionResponse> {
  await detachBrowserPush();
  const data = await api.switchAccount(userId);
  applyPayload(data);
  session.loading = false;
  return data;
}

export async function removeSessionAccount(userId: number): Promise<ApiSessionResponse> {
  const data = await api.removeSessionAccount(userId);
  applyPayload(data);
  session.loading = false;
  return data;
}

export async function signUp(input: {
  username: string;
  password: string;
  display_name?: string;
  email?: string;
  add_account?: boolean;
}): Promise<ApiSessionResponse> {
  const data = await api.register(input);
  applyPayload(data);
  session.loading = false;
  return data;
}

export function updateSessionUser(user: ApiUser) {
  session.user = user;
  session.accounts = session.accounts.map((a) =>
    a.id === user.id
      ? {
          ...a,
          username: user.username,
          display: user.display,
          avatar_url: user.avatar_url,
          role: user.role,
          tier: user.tier,
          tier_name: user.tier_name,
          tier_color: user.tier_color,
          active: true,
        }
      : { ...a, active: false },
  );
}

export function setSessionCsrf(token: string) {
  if (token) session.csrf = token;
}

export function setRegistrationOpen(open: boolean) {
  session.server = { ...session.server, registration_open: open };
}

export async function signOut(): Promise<void> {
  await detachBrowserPush();
  try {
    const data = await api.logout();
    applyPayload(data);
  } finally {
    clearSession();
  }
}

export function setUptime(uptime: string) {
  session.uptime = uptime;
}

export function isOwner(): boolean {
  return session.user?.role === 'owner';
}

export function dashboardPath(): string {
  return '/app/player';
}

export function initSessionApi(onExpired: () => void) {
  configureApi({
    getCsrf: () => session.csrf,
    getSessionGen: () => sessionGeneration,
    onUnauthorized: () => {
      const wasAuthed = session.authenticated;
      clearSession();
      if (wasAuthed) {
        onExpired();
      }
    },
  });
}
