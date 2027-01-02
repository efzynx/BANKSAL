<script lang="ts">
  import Icon from './Icon.svelte';
  import ModalDialog from './ModalDialog.svelte';
  import { apiAssetUrl, request } from '../lib/api';
  import { tr, i18n } from '../lib/i18n.svelte';
  import { showToast } from '../lib/toast.svelte';

  interface Announcement {
    id: number;
    title_en: string;
    title_id: string;
    body_en: string;
    body_id: string;
    severity: 'info' | 'warning' | 'critical';
    kind: 'general' | 'maintenance' | 'migration' | 'release';
    action_label?: string;
    action_url?: string;
    new_server_url?: string;
    pinned?: boolean;
    dismissible?: boolean;
    is_read?: boolean;
    is_dismissed?: boolean;
  }

  let items = $state<Announcement[]>([]);
  let unread = $state(0);
  let open = $state(false);
  let pushEnabled = $state(false);
  let pushBusy = $state(false);

  function localized(a: Announcement, field: 'title' | 'body'): string {
    const en = i18n.lang === 'en';
    const primary = field === 'title' ? (en ? a.title_en : a.title_id) : en ? a.body_en : a.body_id;
    const fallback = field === 'title' ? (en ? a.title_id : a.title_en) : en ? a.body_id : a.body_en;
    return (primary || fallback || '').trim();
  }

  function safeHttps(raw?: string): string {
    const s = (raw || '').trim();
    if (!s.startsWith('https://')) return '';
    try {
      const u = new URL(s);
      return u.protocol === 'https:' && !u.username && !u.password ? s : '';
    } catch {
      return '';
    }
  }

  async function loadAnnouncements() {
    try {
      const data = await request<{ announcements?: Announcement[]; unread_count?: number }>(
        'GET',
        '/api/v1/announcements?platform=web',
        undefined,
        { skipUnauthorizedHook: true },
      );
      items = Array.isArray(data.announcements) ? data.announcements : [];
      unread = typeof data.unread_count === 'number' ? data.unread_count : 0;
    } catch {
      /* ignore transient errors */
    }
  }

  async function markRead(id: number) {
    items = items.map((a) => (a.id === id ? { ...a, is_read: true } : a));
    unread = Math.max(0, items.filter((a) => !a.is_read).length);
    await request('POST', `/api/v1/announcements/${id}/read`, {}, { skipUnauthorizedHook: true }).catch(() => {});
  }

  async function dismiss(id: number) {
    items = items.map((a) => (a.id === id ? { ...a, is_read: true, is_dismissed: true } : a));
    unread = Math.max(0, items.filter((a) => !a.is_read).length);
    await request('POST', `/api/v1/announcements/${id}/dismiss`, {}, { skipUnauthorizedHook: true }).catch(() => {});
  }

  async function copyURL(raw: string) {
    try {
      await navigator.clipboard.writeText(raw);
      showToast(tr('New server URL copied. Verify it before changing accounts.', 'URL server baru disalin. Pastikan alamatnya benar sebelum pindah.'), 'success');
    } catch {
      showToast(raw, 'info');
    }
  }

  function urlBase64ToUint8Array(base64String: string): Uint8Array<ArrayBuffer> {
    const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
    const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
    const rawData = atob(base64);
    const out = new Uint8Array(new ArrayBuffer(rawData.length));
    for (let i = 0; i < rawData.length; i++) out[i] = rawData.charCodeAt(i);
    return out;
  }

  async function toggleWebPush() {
    if (!('serviceWorker' in navigator) || !('PushManager' in window)) {
      showToast(tr('Browser does not support Web Push.', 'Browser ini tidak mendukung Web Push.'), 'error');
      return;
    }
    pushBusy = true;
    try {
      const reg = await navigator.serviceWorker.ready;
      const existing = await reg.pushManager.getSubscription();
      if (existing) {
        await request('DELETE', '/api/v1/push/subscribe', { endpoint: existing.endpoint });
        await existing.unsubscribe();
        pushEnabled = false;
        showToast(tr('Web Push disabled.', 'Web Push dinonaktifkan.'), 'success');
      } else {
        const perm = await Notification.requestPermission();
        if (perm !== 'granted') {
          showToast(tr('Notification permission was denied.', 'Izin notifikasi ditolak.'), 'error');
          return;
        }
        const { public_key } = await request<{ public_key: string }>('GET', '/api/v1/push/vapid-public-key');
        const sub = await reg.pushManager.subscribe({
          userVisibleOnly: true,
          applicationServerKey: urlBase64ToUint8Array(public_key),
        });
        await request('POST', '/api/v1/push/subscribe', sub.toJSON());
        pushEnabled = true;
        showToast(tr('Web Push enabled for server announcements.', 'Web Push aktif untuk pengumuman server.'), 'success');
      }
    } catch {
      showToast(tr('Failed to update Web Push subscription.', 'Gagal memperbarui langganan Web Push.'), 'error');
    } finally {
      pushBusy = false;
    }
  }

  $effect(() => {
    void loadAnnouncements();
    if ('serviceWorker' in navigator && 'PushManager' in window) {
      void navigator.serviceWorker.ready.then(async (reg) => {
        pushEnabled = Boolean(await reg.pushManager.getSubscription());
      }).catch(() => {});
    }
    let es: EventSource | null = null;
    if (typeof EventSource !== 'undefined') {
      es = new EventSource(apiAssetUrl('/api/v1/announcements/stream?platform=web'), { withCredentials: true });
      es.onopen = () => {
        void loadAnnouncements();
      };
      es.onmessage = () => {
        void loadAnnouncements();
      };
    }
    const timer = window.setInterval(() => {
      void loadAnnouncements();
    }, 5 * 60 * 1000);
    return () => {
      es?.close();
      window.clearInterval(timer);
    };
  });

  let banner = $derived(items.find((a) => !a.is_dismissed && (a.pinned || a.severity === 'critical')));
</script>

<button
  type="button"
  class="pill spatial-topbar__icon-btn"
  title={tr('Server announcements', 'Pengumuman server')}
  aria-label={tr('Server announcements', 'Pengumuman server')}
  style="position:relative;"
  onclick={() => {
    open = true;
    void loadAnnouncements();
  }}
>
  <Icon name="notifications" size={16} />
  {#if unread > 0}
    <span
      aria-hidden="true"
      style="position:absolute;top:4px;right:4px;width:7px;height:7px;border-radius:999px;background:var(--danger, #f87171);"
    ></span>
  {/if}
</button>

{#if banner}
  <div
    role="status"
    style="position:fixed;left:50%;transform:translateX(-50%);bottom:84px;z-index:45;width:min(680px, calc(100vw - 24px));padding:10px 14px;border-radius:12px;background:var(--surface-elev, #18181f);border:1px solid {banner.severity === 'critical' ? '#f87171' : 'var(--accent, #e0a75e)'};display:flex;align-items:center;justify-content:space-between;gap:12px;box-shadow:0 12px 30px rgba(0,0,0,0.35);"
  >
    <div style="min-width:0;">
      <div class="t-label-sm" style="font-weight:700;">{localized(banner, 'title')}</div>
      <div class="t-label-sm muted" style="white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">{localized(banner, 'body')}</div>
    </div>
    <div style="display:flex;gap:6px;flex-shrink:0;">
      {#if banner.kind === 'migration' && safeHttps(banner.new_server_url)}
        <button type="button" class="btn btn--secondary btn--sm" onclick={() => copyURL(safeHttps(banner.new_server_url))}>
          {tr('Copy URL', 'Salin URL')}
        </button>
      {/if}
      {#if banner.dismissible !== false}
        <button type="button" class="btn btn--secondary btn--sm" onclick={() => dismiss(banner.id)}>
          {tr('Got it', 'Mengerti')}
        </button>
      {/if}
    </div>
  </div>
{/if}

{#if open}
  <ModalDialog open={open} icon="notifications" size="md" title={tr('Server Announcements', 'Pengumuman Server')} onClose={() => (open = false)}>
    <div style="display:flex;flex-direction:column;gap:12px;">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap;">
        <button type="button" class="btn btn--secondary btn--sm" disabled={pushBusy} onclick={toggleWebPush}>
          {pushEnabled
            ? tr('Disable Web Push', 'Nonaktifkan Web Push')
            : tr('Enable Web Push', 'Aktifkan Web Push')}
        </button>
        <button type="button" class="btn btn--secondary btn--sm" onclick={loadAnnouncements}>
          {tr('Refresh', 'Muat ulang')}
        </button>
      </div>
      {#if items.length === 0}
        <p class="t-body muted" style="padding:18px 0;text-align:center;">
          {tr('No active announcements.', 'Belum ada pengumuman aktif.')}
        </p>
      {:else}
        <div style="display:flex;flex-direction:column;gap:10px;max-height:360px;overflow-y:auto;">
          {#each items as ann (ann.id)}
            <article style="padding:12px;border-radius:10px;border:1px solid {ann.is_read ? 'var(--border, rgba(255,255,255,0.12))' : 'var(--accent, #e0a75e)'};background:var(--surface, rgba(255,255,255,0.03));display:flex;flex-direction:column;gap:6px;">
              <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;">
                <strong>{localized(ann, 'title')}</strong>
                <span class="t-label-sm muted">{ann.kind}</span>
              </div>
              <p class="t-body muted">{localized(ann, 'body')}</p>
              <div style="display:flex;gap:8px;flex-wrap:wrap;">
                {#if ann.kind === 'migration' && safeHttps(ann.new_server_url)}
                  <button type="button" class="btn btn--secondary btn--sm" onclick={() => copyURL(safeHttps(ann.new_server_url))}>
                    {tr('Copy New Server URL', 'Salin URL Server Baru')}
                  </button>
                {/if}
                {#if safeHttps(ann.action_url)}
                  <a class="btn btn--secondary btn--sm" href={safeHttps(ann.action_url)} target="_blank" rel="noopener noreferrer">
                    {ann.action_label || tr('Open Link', 'Buka Tautan')}
                  </a>
                {/if}
                {#if !ann.is_read}
                  <button type="button" class="btn btn--secondary btn--sm" onclick={() => markRead(ann.id)}>
                    {tr('Mark read', 'Tandai dibaca')}
                  </button>
                {/if}
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </div>
  </ModalDialog>
{/if}
