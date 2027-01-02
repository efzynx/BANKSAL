<script lang="ts">
  import ConfirmDialog from './ConfirmDialog.svelte';
  import ToggleSwitch from './ToggleSwitch.svelte';
  import { ApiError, request } from '../lib/api';
  import { tr } from '../lib/i18n.svelte';
  import { showToast } from '../lib/toast.svelte';

  let list = $state<any[]>([]);
  let titleEn = $state('');
  let titleId = $state('');
  let bodyEn = $state('');
  let bodyId = $state('');
  let kind = $state<'general' | 'maintenance' | 'migration' | 'release'>('general');
  let severity = $state<'info' | 'warning' | 'critical'>('info');
  let audience = $state('all');
  let newServerUrl = $state('');
  let actionLabel = $state('');
  let actionUrl = $state('');
  let pinned = $state(false);
  let sendPush = $state(true);
  let busy = $state(false);
  let confirmPublish = $state(false);

  async function loadList() {
    try {
      const data = await request<{ announcements?: any[] }>('GET', '/api/v1/admin/announcements');
      list = Array.isArray(data.announcements) ? data.announcements : [];
    } catch {
      /* ignore */
    }
  }

  async function sendTestPush() {
    busy = true;
    try {
      const data = await request<{ push_sent?: number }>('POST', '/api/v1/admin/announcements/test-push', {
        title_en: titleEn,
        title_id: titleId,
        body_en: bodyEn,
        body_id: bodyId,
      });
      showToast(tr(`Test push sent (${data.push_sent ?? 0} browser endpoints).`, `Uji push terkirim (${data.push_sent ?? 0} endpoint browser).`), 'success');
    } catch {
      showToast(tr('Failed to send test push.', 'Gagal mengirim uji push.'), 'error');
    } finally {
      busy = false;
    }
  }

  async function publishNow() {
    confirmPublish = false;
    busy = true;
    try {
      await request('POST', '/api/v1/admin/announcements', {
        title_en: titleEn,
        title_id: titleId,
        body_en: bodyEn,
        body_id: bodyId,
        kind,
        severity,
        target_audience: audience,
        target_platforms: ['web', 'android', 'desktop'],
        new_server_url: kind === 'migration' ? newServerUrl : '',
        action_label: actionLabel,
        action_url: actionUrl,
        pinned,
        dismissible: true,
        send_push: sendPush,
        publish_now: true,
      });
      titleEn = '';
      titleId = '';
      bodyEn = '';
      bodyId = '';
      newServerUrl = '';
      actionLabel = '';
      actionUrl = '';
      showToast(tr('Announcement published.', 'Pengumuman terkirim.'), 'success');
      await loadList();
    } catch (err) {
      const msg = err instanceof ApiError ? (err.detail || err.message) : '';
      showToast(msg || tr('Failed to publish announcement.', 'Gagal mengirim pengumuman.'), 'error');
    } finally {
      busy = false;
    }
  }

  async function remove(id: number) {
    try {
      await request('DELETE', `/api/v1/admin/announcements/${id}`);
      await loadList();
    } catch {
      showToast(tr('Failed to delete announcement.', 'Gagal menghapus pengumuman.'), 'error');
    }
  }

  $effect(() => {
    void loadList();
  });
</script>

<section class="setting-card" style="display:flex;flex-direction:column;gap:14px;">
  <div class="card__text">
    <h2 class="t-title-lg">{tr('Broadcast Announcements', 'Pengumuman Broadcast')}</h2>
    <p class="t-label-sm muted">
      {tr('Send in-app banners, inbox notices, and push alerts (Web Push, Android background sync, Desktop OS) directly without external channels.', 'Kirim banner, inbox, dan notifikasi push (Web Push, sinkronisasi Android, Desktop) langsung tanpa channel Telegram atau sosmed.')}
    </p>
  </div>

  <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:10px;">
    <input class="input" placeholder={tr('Title (EN)', 'Judul (EN)')} bind:value={titleEn} />
    <input class="input" placeholder={tr('Title (ID)', 'Judul (ID)')} bind:value={titleId} />
  </div>
  <textarea class="input" rows="2" placeholder={tr('Message body (EN)', 'Isi pesan (EN)')} bind:value={bodyEn}></textarea>
  <textarea class="input" rows="2" placeholder={tr('Message body (ID)', 'Isi pesan (ID)')} bind:value={bodyId}></textarea>

  <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:10px;">
    <select class="input" bind:value={kind}>
      <option value="general">{tr('General', 'Umum')}</option>
      <option value="maintenance">Maintenance</option>
      <option value="migration">{tr('Migration', 'Migrasi Server')}</option>
      <option value="release">{tr('Release', 'Rilis')}</option>
    </select>
    <select class="input" bind:value={severity}>
      <option value="info">Info</option>
      <option value="warning">{tr('Warning', 'Peringatan')}</option>
      <option value="critical">{tr('Critical', 'Kritis')}</option>
    </select>
    <select class="input" bind:value={audience}>
      <option value="all">{tr('All users', 'Semua user')}</option>
      <option value="tier:free">Free</option>
      <option value="tier:pro">Pro</option>
      <option value="tier:premium">Premium</option>
      <option value="owner">Owner</option>
    </select>
  </div>

  {#if kind === 'migration'}
    <input class="input" placeholder="https://new-server.example.com" bind:value={newServerUrl} />
  {/if}
  <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:10px;">
    <input class="input" placeholder={tr('Action button label (optional)', 'Label tombol aksi (opsional)')} bind:value={actionLabel} />
    <input class="input" placeholder="https://..." bind:value={actionUrl} />
  </div>

  <div style="display:flex;gap:18px;flex-wrap:wrap;align-items:center;">
    <label style="display:flex;gap:8px;align-items:center;" class="t-label-sm">
      <ToggleSwitch checked={pinned} onchange={() => (pinned = !pinned)} />
      <span>{tr('Pin banner', 'Sematkan banner')}</span>
    </label>
    <label style="display:flex;gap:8px;align-items:center;" class="t-label-sm">
      <ToggleSwitch checked={sendPush} onchange={() => (sendPush = !sendPush)} />
      <span>{tr('Send push notification', 'Kirim notifikasi push')}</span>
    </label>
  </div>

  <div style="display:flex;gap:8px;flex-wrap:wrap;justify-content:flex-end;">
    <button type="button" class="btn btn--secondary" disabled={busy} onclick={sendTestPush}>
      {tr('Send Test to Me', 'Kirim Tes ke Saya')}
    </button>
    <button
      type="button"
      class="btn btn--primary"
      disabled={busy || (!titleEn.trim() && !titleId.trim()) || (!bodyEn.trim() && !bodyId.trim())}
      onclick={() => (confirmPublish = true)}
    >
      {tr('Publish Announcement', 'Kirim Pengumuman')}
    </button>
  </div>

  {#if list.length > 0}
    <div style="display:flex;flex-direction:column;gap:8px;border-top:1px solid var(--border, rgba(255,255,255,0.1));padding-top:12px;">
      {#each list as item (item.id)}
        <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;padding:10px;border-radius:10px;border:1px solid var(--border, rgba(255,255,255,0.1));">
          <div style="min-width:0;">
            <div class="t-label-sm"><strong>{item.title_id || item.title_en}</strong> · {item.kind} · {item.target_audience}</div>
            <div class="t-label-sm muted">{tr(`${item.read_count ?? 0} reads`, `${item.read_count ?? 0} dibaca`)}</div>
          </div>
          <button type="button" class="btn btn--secondary btn--sm" onclick={() => remove(item.id)}>
            {tr('Delete', 'Hapus')}
          </button>
        </div>
      {/each}
    </div>
  {/if}
</section>

{#if confirmPublish}
  <ConfirmDialog
    open={confirmPublish}
    destructive={false}
    title={tr('Publish announcement now?', 'Kirim pengumuman sekarang?')}
    message={tr(`Target audience: ${audience}. Users will see this immediately inside BANKSAL.`, `Target penerima: ${audience}. Pengguna akan langsung melihat pengumuman ini di aplikasi.`)}
    confirmLabel={tr('Publish', 'Kirim')}
    cancelLabel={tr('Cancel', 'Batal')}
    onConfirm={publishNow}
    onCancel={() => (confirmPublish = false)}
  />
{/if}
