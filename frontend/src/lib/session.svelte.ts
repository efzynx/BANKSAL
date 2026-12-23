import { api, configureApi, type ApiServerInfo, type ApiSessionResponse, type ApiUser } from './api';

export interface SessionState {
  loading: boolean;
  authenticated: boolean;
  csrf: string;
  user: ApiUser | null;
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
  server: { ...defaultServer },
  uptime: '',
  healthy: true,
});

function applyPayload(data: ApiSessionResponse) {
  session.authenticated = Boolean(data.authenticated && data.user);
  session.csrf = data.csrf ?? '';
  session.user = data.user ?? null;
  session.server = data.server ?? { ...defaultServer };
  session.healthy = true;
}

export function clearSession() {
  session.authenticated = false;
  session.csrf = '';
  session.user = null;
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

export async function signUp(input: {
  username: string;
  password: string;
  display_name?: string;
  email?: string;
}): Promise<ApiSessionResponse> {
  const data = await api.register(input);
  applyPayload(data);
  session.loading = false;
  return data;
}

export function updateSessionUser(user: ApiUser) {
  session.user = user;
}

export function setSessionCsrf(token: string) {
  if (token) session.csrf = token;
}

export function setRegistrationOpen(open: boolean) {
  session.server = { ...session.server, registration_open: open };
}

export async function signOut(): Promise<void> {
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
  return '/player';
}

export function initSessionApi(onExpired: () => void) {
  configureApi({
    getCsrf: () => session.csrf,
    onUnauthorized: () => {
      const wasAuthed = session.authenticated;
      clearSession();
      if (wasAuthed) {
        onExpired();
      }
    },
  });
}
