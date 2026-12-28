<script lang="ts">
  import Icon from './Icon.svelte';
  import type { ApiR2StorageUsage } from '../lib/api';
  import { linkClick } from '../lib/router.svelte';
  import { formatBytes, pct, rp } from '../lib/format';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    usage: ApiR2StorageUsage;
    showLink?: boolean;
    compact?: boolean;
  }

  let { usage, showLink = false, compact = false }: Props = $props();

  function shareText(part: number, total: number): string {
    if (total <= 0 || part <= 0) return '0%';
    if (part * 200 < total) return '<1%';
    return `${pct(part, total)}%`;
  }

  let globalShare = $derived(shareText(usage.global_bytes, usage.server_bytes));
  let vaultShare = $derived(shareText(usage.vault_bytes, usage.server_bytes));
  let heading = $derived(
    usage.configured
      ? tr('Server R2 Storage', 'Pemakaian R2 Server')
      : tr('Server Storage Usage', 'Pemakaian Penyimpanan Server'),
  );
  let barLabel = $derived(
    tr(
      `Storage composition: Global ${globalShare} (${formatBytes(usage.global_bytes)}), Personal Vault ${vaultShare} (${formatBytes(usage.vault_bytes)})`,
      `Komposisi penyimpanan server: Global ${globalShare} (${formatBytes(usage.global_bytes)}), Vault Pribadi ${vaultShare} (${formatBytes(usage.vault_bytes)})`,
    ),
  );
</script>

<section
  class="card r2-card"
  class:r2-card--compact={compact}
  aria-labelledby={compact ? 'r2-storage-title' : 'r2-dashboard-title'}
>
  <div class="card__head r2-card__head">
    <div class="r2-card__title-row">
      <span class="icon-tile icon-tile--sm icon-tile--info">
        <Icon name="cloud" size={16} />
      </span>
      <div class="card__text">
        <h2 class={compact ? 't-title-md' : 't-title-lg'} id={compact ? 'r2-storage-title' : 'r2-dashboard-title'}>
          {heading}
        </h2>
        {#if usage.configured && usage.bucket}
          <p class="t-label-sm muted r2-card__bucket">{usage.bucket}</p>
        {:else if !usage.configured}
          <p class="t-label-sm muted">{tr('Local disk mode · Primary R2 not configured', 'Mode disk · R2 utama belum terkonfigurasi')}</p>
        {/if}
      </div>
    </div>

    {#if showLink}
      <a
        class="btn btn--secondary btn--sm"
        href="/app/admin/storage"
        onclick={(e) => linkClick(e, '/app/admin/storage')}
      >
        <span>{tr('Manage storage', 'Kelola penyimpanan')}</span>
      </a>
    {/if}
  </div>

  <div class="r2-card__summary">
    <span class="r2-card__total">{formatBytes(usage.server_bytes)}</span>
    <span class="t-label-sm muted r2-card__count">
      {rp(usage.server_tracks)} {tr('indexed tracks', 'track terindeks')}
    </span>
  </div>

  <div class="r2-bar" role="img" aria-label={barLabel}>
    {#if usage.global_bytes > 0}
      <span class="r2-bar__seg r2-bar__seg--global" style="flex-grow:{usage.global_bytes}"></span>
    {/if}
    {#if usage.vault_bytes > 0}
      <span class="r2-bar__seg r2-bar__seg--vault" style="flex-grow:{usage.vault_bytes}"></span>
    {/if}
  </div>

  <div class="r2-breakdown">
    <div class="r2-stat">
      <div class="r2-stat__label">
        <span class="r2-dot r2-dot--global" aria-hidden="true"></span>
        <span>Global</span>
        <span class="r2-stat__share">{globalShare}</span>
      </div>
      <div class="r2-stat__value">{formatBytes(usage.global_bytes)}</div>
      <div class="r2-stat__meta">{rp(usage.global_tracks)} {tr('tracks', 'track')}</div>
    </div>

    <div class="r2-stat">
      <div class="r2-stat__label">
        <span class="r2-dot r2-dot--vault" aria-hidden="true"></span>
        <span>{tr('Personal Vault', 'Vault Pribadi')}</span>
        <span class="r2-stat__share">{vaultShare}</span>
      </div>
      <div class="r2-stat__value">{formatBytes(usage.vault_bytes)}</div>
      <div class="r2-stat__meta">{rp(usage.vault_tracks)} {tr('tracks', 'track')}</div>
    </div>

    <div class="r2-stat r2-stat--byo">
      <div class="r2-stat__label">
        <span class="r2-dot r2-dot--byo" aria-hidden="true"></span>
        <span>BYO R2</span>
        <span class="r2-stat__share">{tr('separate', 'terpisah')}</span>
      </div>
      <div class="r2-stat__value">{formatBytes(usage.byo_bytes)}</div>
      <div class="r2-stat__meta">{rp(usage.byo_tracks)} {tr('tracks · user buckets', 'track · bucket pengguna')}</div>
    </div>
  </div>

  <p class="t-label-sm faint">
    {#if usage.configured}
      {tr(
        'Calculated from indexed audio files in the database (Global + Server Vault). Unindexed objects are excluded; cover art is stored in SQLite.',
        'Dihitung dari file audio terindeks di database (Global + Vault server). File belum terindeks tidak dihitung; sampul disimpan di SQLite.',
      )}
    {:else}
      {tr(
        'Calculated from indexed audio files in the database (Global + Local Server Vault). BYO R2 is tracked separately; cover art is stored in SQLite.',
        'Dihitung dari file audio terindeks di database (Global + Vault lokal server). BYO R2 tetap dihitung terpisah; sampul disimpan di SQLite.',
      )}
    {/if}
  </p>
</section>
