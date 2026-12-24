<script lang="ts">
  import AppShell from '../components/AppShell.svelte';
  import Alert from '../components/Alert.svelte';
  import Icon from '../components/Icon.svelte';
  import NativeCheckoutModal, { type CheckoutTarget } from '../components/NativeCheckoutModal.svelte';
  import {
    api,
    ApiError,
    type ApiBillingChannel,
    type ApiBillingOrder,
    type ApiBillingPlan,
    type ApiBillingSubscriptionResponse,
  } from '../lib/api';
  import { session } from '../lib/session.svelte';
  import { navigate } from '../lib/router.svelte';

  let loading = $state(true);
  let errorMsg = $state('');
  let billingEnabled = $state(false);
  let plans = $state<ApiBillingPlan[]>([]);
  let channels = $state<ApiBillingChannel[]>([]);
  let subInfo = $state<ApiBillingSubscriptionResponse | null>(null);
  let orders = $state<ApiBillingOrder[]>([]);
  let period = $state<'monthly' | 'yearly'>('monthly');
  let donationMin = $state(10_000);
  let donationMax = $state(10_000_000);
  let donationAmount = $state(50_000);

  let checkoutOpen = $state(false);
  let checkoutTarget = $state<CheckoutTarget | null>(null);
  let checkoutOrder = $state<ApiBillingOrder | null>(null);

  const STATUS_LABEL: Record<string, string> = {
    creating: 'Membuat',
    pending: 'Menunggu Bayar',
    awaiting_verification: 'Menunggu Verifikasi',
    paid: 'Lunas',
    expired: 'Kedaluwarsa',
    failed: 'Gagal',
    cancelled: 'Dibatalkan',
  };

  const DONATION_PRESETS = [20_000, 50_000, 100_000, 250_000];

  function fmtIDR(v: number): string {
    return new Intl.NumberFormat('id-ID', {
      style: 'currency',
      currency: 'IDR',
      maximumFractionDigits: 0,
    }).format(v);
  }

  function fmtDate(epochSec?: number): string {
    if (!epochSec) return '-';
    return new Date(epochSec * 1000).toLocaleDateString('id-ID', {
      day: '2-digit',
      month: 'short',
      year: 'numeric',
    });
  }

  async function loadAll() {
    loading = true;
    errorMsg = '';
    try {
      const [planRes, chanRes] = await Promise.all([
        api.getBillingPlans(),
        api.getBillingChannels().catch(() => ({ billing_enabled: false, channels: [] })),
      ]);
      billingEnabled = planRes.billing_enabled;
      plans = planRes.plans ?? [];
      donationMin = planRes.donation_min_idr || 10_000;
      donationMax = planRes.donation_max_idr || 10_000_000;
      channels = chanRes.channels ?? [];

      if (session.authenticated) {
        const [subRes, ordRes] = await Promise.all([
          api.getBillingSubscription().catch(() => null),
          api.listBillingOrders().catch(() => ({ orders: [] })),
        ]);
        subInfo = subRes;
        orders = ordRes.orders ?? [];
      }
    } catch (err) {
      errorMsg = err instanceof ApiError ? err.detail || err.message : 'Gagal memuat paket billing.';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void loadAll();
  });

  function startPlanCheckout(plan: ApiBillingPlan) {
    if (!session.authenticated) {
      navigate(`/masuk?next=${encodeURIComponent('/paket')}`);
      return;
    }
    const amt = period === 'yearly' ? plan.price_yearly_idr : plan.price_monthly_idr;
    if (!amt || amt <= 0) return;
    checkoutOrder = null;
    checkoutTarget = {
      kind: 'subscription',
      title: `Paket ${plan.name} (${period === 'yearly' ? 'Tahunan' : 'Bulanan'})`,
      tier_slug: plan.slug,
      billing_period: period,
      amount_idr: amt,
    };
    checkoutOpen = true;
  }

  function startDonationCheckout() {
    if (!session.authenticated) {
      navigate(`/masuk?next=${encodeURIComponent('/paket')}`);
      return;
    }
    const amt = Number(donationAmount);
    if (!Number.isFinite(amt) || amt < donationMin || amt > donationMax) {
      errorMsg = `Nominal donasi harus antara ${fmtIDR(donationMin)} dan ${fmtIDR(donationMax)}.`;
      return;
    }
    errorMsg = '';
    checkoutOrder = null;
    checkoutTarget = {
      kind: 'donation',
      title: 'Donatur Sukarela BANKSAL',
      billing_period: 'once',
      amount_idr: Math.round(amt),
    };
    checkoutOpen = true;
  }

  function reopenOrder(ord: ApiBillingOrder) {
    checkoutTarget = {
      kind: ord.kind,
      title: ord.kind === 'donation' ? 'Donatur Sukarela BANKSAL' : `Paket ${ord.tier_slug || ''}`,
      tier_slug: ord.tier_slug,
      billing_period: ord.billing_period,
      amount_idr: ord.amount_idr,
    };
    checkoutOrder = ord;
    checkoutOpen = true;
  }
</script>

{#snippet pricingContent()}
  <div class="page-head">
    <div class="page-head__text">
      <h1 class="t-display-lg">Paket &amp; Donasi</h1>
      <p class="t-body-lg muted">Pilih langganan berperiode untuk kuota Vault &amp; BYO R2, atau dukung lewat donasi sukarela.</p>
    </div>
    {#if !session.authenticated}
      <button type="button" class="btn btn--primary" onclick={() => navigate('/masuk?next=%2Fpaket')}>
        Masuk untuk Membeli
      </button>
    {/if}
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if !loading && !billingEnabled}
    <Alert kind="info" text="Pembayaran belum diaktifkan pada server ini. Admin dapat mengaktifkan QRIS Mandiri atau Mayar V2 di menu Pengaturan → Pembayaran." />
  {/if}

  {#if subInfo}
    <section class="card pr-status">
      <div>
        <span class="t-label-sm muted">Status Akses Saat Ini</span>
        <div class="pr-status__row">
          <span class={`tier-chip tier-chip--${subInfo.tier_color}`}>{subInfo.tier_name}</span>
          {#if subInfo.is_owner}
            <span class="t-body-sm">Owner (tanpa batas)</span>
          {:else if subInfo.tier_source === 'manual'}
            <span class="t-body-sm muted">Ditetapkan manual oleh admin</span>
          {:else if subInfo.in_grace}
            <span class="t-body-sm" style="color:#f59e0b;">Masa tenggang hingga {fmtDate(subInfo.subscription?.grace_until)}</span>
          {:else if subInfo.subscription?.status === 'active'}
            <span class="t-body-sm muted">Aktif hingga {fmtDate(subInfo.subscription.current_period_end)}</span>
          {/if}
        </div>
      </div>
    </section>
  {/if}

  <div class="pr-toggle" role="tablist" aria-label="Pilih periode langganan">
    <button type="button" role="tab" aria-selected={period === 'monthly'} class:is-active={period === 'monthly'} onclick={() => (period = 'monthly')}>
      Bulanan
    </button>
    <button type="button" role="tab" aria-selected={period === 'yearly'} class:is-active={period === 'yearly'} onclick={() => (period = 'yearly')}>
      Tahunan
    </button>
  </div>

  {#if loading}
    <p class="muted">Memuat paket...</p>
  {:else}
    <div class="pr-grid">
      {#each plans as plan (plan.slug)}
        {@const price = period === 'yearly' ? plan.price_yearly_idr : plan.price_monthly_idr}
        <article class="card pr-card">
          <div class="pr-card__head">
            <span class={`tier-chip tier-chip--${plan.badge_color}`}>{plan.name}</span>
            <h2 class="t-display-sm">{price > 0 ? fmtIDR(price) : 'Belum tersedia'}</h2>
            <span class="t-label-sm muted">{period === 'yearly' ? 'per tahun (365 hari)' : 'per bulan (30 hari)'}</span>
          </div>
          {#if plan.description}
            <p class="t-body-sm muted">{plan.description}</p>
          {/if}
          <ul class="pr-list">
            <li><Icon name="check" size={14} /> Vault {plan.vault_unlimited ? 'Unlimited' : `${plan.vault_quota_gb} GB`}</li>
            <li><Icon name="check" size={14} /> Stream {plan.can_stream ? 'Aktif' : 'Nonaktif'}</li>
            <li><Icon name="check" size={14} /> Download Offline {plan.can_download ? 'Aktif' : 'Nonaktif'}</li>
            <li><Icon name="check" size={14} /> BYO R2 {plan.byo_enabled ? 'Aktif' : 'Terkunci'}</li>
            {#if plan.exempt_stream_quota}
              <li><Icon name="check" size={14} /> Bebas kuota streaming harian</li>
            {/if}
          </ul>
          <button
            type="button"
            class="btn btn--primary btn--block"
            disabled={!billingEnabled || price <= 0}
            onclick={() => startPlanCheckout(plan)}
          >
            Pilih {plan.name}
          </button>
        </article>
      {:else}
        <div class="card">
          <p class="muted">Belum ada paket berbayar yang diaktifkan oleh admin.</p>
        </div>
      {/each}

      <article class="card pr-card pr-card--donation">
        <div class="pr-card__head">
          <span class="tier-chip tier-chip--rose">Donatur Sukarela</span>
          <h2 class="t-display-sm">Dukung BANKSAL</h2>
          <span class="t-label-sm muted">Pembayaran sekali (tidak mengubah tier)</span>
        </div>
        <div class="pr-presets">
          {#each DONATION_PRESETS as amt (amt)}
            <button
              type="button"
              class="btn btn--secondary btn--sm"
              class:is-picked={donationAmount === amt}
              onclick={() => (donationAmount = amt)}
            >
              {fmtIDR(amt)}
            </button>
          {/each}
        </div>
        <label class="field">
          <span class="field__label field__label--sm">Nominal (IDR)</span>
          <input class="input" type="number" min={donationMin} max={donationMax} step="1000" bind:value={donationAmount} />
        </label>
        <button
          type="button"
          class="btn btn--secondary btn--block"
          disabled={!billingEnabled}
          onclick={startDonationCheckout}
        >
          <Icon name="favorite" size={14} />
          <span>Kirim Donasi</span>
        </button>
      </article>
    </div>

    {#if session.authenticated && orders.length > 0}
      <section class="card" style="margin-top:20px;">
        <h3 class="t-title-md" style="margin-bottom:12px;">Riwayat Transaksi</h3>
        <div class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th>Order</th>
                <th>Jenis</th>
                <th>Metode</th>
                <th>Nominal</th>
                <th>Status</th>
                <th>Tanggal</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each orders as ord (ord.id)}
                <tr>
                  <td class="mono">{ord.id}</td>
                  <td>{ord.kind === 'donation' ? 'Donasi' : `${ord.tier_slug || '-'} (${ord.billing_period || '-'})`}</td>
                  <td>{ord.provider === 'qris_manual' ? 'QRIS Mandiri' : ord.channel_code.toUpperCase()}</td>
                  <td>{fmtIDR(ord.amount_idr)}</td>
                  <td>{STATUS_LABEL[ord.status] || ord.status}</td>
                  <td>{fmtDate(ord.created_at)}</td>
                  <td>
                    <button type="button" class="btn btn--secondary btn--sm" onclick={() => reopenOrder(ord)}>
                      {ord.status === 'paid' ? 'Bukti' : 'Detail'}
                    </button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </section>
    {/if}
  {/if}

  <NativeCheckoutModal
    open={checkoutOpen}
    target={checkoutTarget}
    initialOrder={checkoutOrder}
    {channels}
    onClose={() => {
      checkoutOpen = false;
      checkoutOrder = null;
    }}
    onUpdated={(updated) => {
      orders = orders.map((o) => (o.id === updated.id ? updated : o));
      if (!orders.some((o) => o.id === updated.id)) {
        orders = [updated, ...orders];
      }
    }}
    onSettled={() => void loadAll()}
  />
{/snippet}

{#if session.authenticated}
  <AppShell nav="saya" active="paket">
    {@render pricingContent()}
  </AppShell>
{:else}
  <main id="main" style="max-width:1040px;margin:0 auto;padding:32px 20px;">
    {@render pricingContent()}
  </main>
{/if}

<style>
  .pr-status { margin-bottom: 18px; }
  .pr-status__row { display: flex; align-items: center; gap: 10px; margin-top: 6px; flex-wrap: wrap; }
  .pr-toggle {
    display: inline-flex;
    gap: 6px;
    padding: 4px;
    border-radius: 12px;
    border: 1px solid var(--border, rgba(255,255,255,0.12));
    margin-bottom: 18px;
  }
  .pr-toggle button {
    padding: 8px 16px;
    border-radius: 8px;
    border: 0;
    background: transparent;
    color: var(--ink, inherit);
    cursor: pointer;
    font-weight: 500;
  }
  .pr-toggle button.is-active {
    background: var(--accent, #e4b467);
    color: #16130d;
  }
  .pr-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: 16px;
  }
  .pr-card { display: flex; flex-direction: column; gap: 14px; }
  .pr-card__head { display: flex; flex-direction: column; gap: 6px; align-items: flex-start; }
  .pr-list { list-style: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 8px; font-size: 0.9rem; }
  .pr-list li { display: flex; align-items: center; gap: 8px; }
  .pr-presets { display: flex; flex-wrap: wrap; gap: 8px; }
  .pr-presets .is-picked { border-color: var(--accent, #e4b467); }
</style>
