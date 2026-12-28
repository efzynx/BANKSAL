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
  import { showToast } from '../lib/toast.svelte';
  import { dateLocale, tr } from '../lib/i18n.svelte';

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
  let cancellingOrderId = $state('');
  let nowSec = $state(Math.floor(Date.now() / 1000));

  $effect(() => {
    const id = setInterval(() => {
      nowSec = Math.floor(Date.now() / 1000);
    }, 60_000);
    return () => clearInterval(id);
  });

  let activeOrder = $derived(
    orders.find((o) => o.status === 'creating' || o.status === 'pending' || o.status === 'awaiting_verification') ?? null,
  );

  let activePaidSub = $derived.by(() => {
    if (!subInfo || subInfo.is_owner || !subInfo.subscription) return null;
    const s = subInfo.subscription;
    if ((s.status === 'active' || s.status === 'grace') && s.grace_until > nowSec) {
      return s;
    }
    return null;
  });

  let missingGracePlan = $derived(
    Boolean(
      subInfo?.in_grace &&
        activePaidSub &&
        !plans.some((p) => p.slug.toLowerCase() === activePaidSub!.tier_slug.toLowerCase()),
    ),
  );

  const RENEW_WINDOW_SEC = 3 * 24 * 60 * 60;

  type PlanRelation = 'new' | 'renew' | 'switch_period' | 'current_active' | 'current_manual' | 'upgrade' | 'blocked_downgrade';

  function planRelation(plan: ApiBillingPlan): PlanRelation {
    if (!subInfo || subInfo.is_owner) return 'new';
    const targetSlug = plan.slug.toLowerCase();
    const curUserSlug = (subInfo.tier || '').toLowerCase();
    if (subInfo.tier_source === 'manual' && curUserSlug === targetSlug) {
      return 'current_manual';
    }
    if (!activePaidSub || subInfo.tier_source !== 'subscription') return 'new';
    const curSlug = activePaidSub.tier_slug.toLowerCase();
    if (curUserSlug !== curSlug) return 'new';
    if (curSlug === targetSlug) {
      if (activePaidSub.billing_period && activePaidSub.billing_period !== period) {
        return 'switch_period';
      }
      const remaining = activePaidSub.current_period_end - nowSec;
      return subInfo.in_grace || remaining <= RENEW_WINDOW_SEC ? 'renew' : 'current_active';
    }
    const curSort = subInfo.tier_sort_order ?? 0;
    const targetSort = plan.sort_order ?? 0;
    const curMonthlyPrice =
      subInfo.tier_price_monthly_idr ??
      plans.find((p) => p.slug.toLowerCase() === curSlug)?.price_monthly_idr;
    const isLower =
      targetSort < curSort ||
      (targetSort === curSort && curMonthlyPrice !== undefined && plan.price_monthly_idr < curMonthlyPrice);
    return isLower ? 'blocked_downgrade' : 'upgrade';
  }

  function statusLabel(status: string): string {
    switch (status) {
      case 'creating':
        return tr('Creating', 'Membuat');
      case 'pending':
        return tr('Awaiting Payment', 'Menunggu Bayar');
      case 'awaiting_verification':
        return tr('Awaiting Verification', 'Menunggu Verifikasi');
      case 'paid':
        return tr('Paid', 'Lunas');
      case 'expired':
        return tr('Expired', 'Kedaluwarsa');
      case 'failed':
        return tr('Failed', 'Gagal');
      case 'cancelled':
        return tr('Cancelled', 'Dibatalkan');
      default:
        return status;
    }
  }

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
    return new Date(epochSec * 1000).toLocaleDateString(dateLocale(), {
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
      errorMsg = err instanceof ApiError ? err.detail || err.message : tr('Failed to load billing plans.', 'Gagal memuat paket billing.');
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    void loadAll();
  });

  function startPlanCheckout(plan: ApiBillingPlan) {
    if (!session.authenticated) {
      navigate(`/masuk?next=${encodeURIComponent('/app/paket')}`);
      return;
    }
    const rel = planRelation(plan);
    if (rel === 'blocked_downgrade' || rel === 'current_active' || rel === 'current_manual') {
      return;
    }
    if (activeOrder) {
      reopenOrder(activeOrder);
      showToast(tr('Complete or cancel your active transaction first.', 'Selesaikan atau batalkan transaksi aktif terlebih dahulu.'), 'info');
      return;
    }
    const amt = period === 'yearly' ? plan.price_yearly_idr : plan.price_monthly_idr;
    if (!amt || amt <= 0) return;
    checkoutOrder = null;
    checkoutTarget = {
      kind: 'subscription',
      title: `${plan.name} (${period === 'yearly' ? tr('Yearly', 'Tahunan') : tr('Monthly', 'Bulanan')})`,
      tier_slug: plan.slug,
      billing_period: period,
      amount_idr: amt,
    };
    checkoutOpen = true;
  }

  function startDonationCheckout() {
    if (!session.authenticated) {
      navigate(`/masuk?next=${encodeURIComponent('/app/paket')}`);
      return;
    }
    if (activeOrder) {
      reopenOrder(activeOrder);
      showToast(tr('Complete or cancel your active transaction first.', 'Selesaikan atau batalkan transaksi aktif terlebih dahulu.'), 'info');
      return;
    }
    const amt = Number(donationAmount);
    if (!Number.isFinite(amt) || amt < donationMin || amt > donationMax) {
      errorMsg = tr(
        `Donation amount must be between ${fmtIDR(donationMin)} and ${fmtIDR(donationMax)}.`,
        `Nominal donasi harus antara ${fmtIDR(donationMin)} dan ${fmtIDR(donationMax)}.`,
      );
      return;
    }
    errorMsg = '';
    checkoutOrder = null;
    checkoutTarget = {
      kind: 'donation',
      title: tr('BANKSAL Voluntary Supporter', 'Donatur Sukarela BANKSAL'),
      billing_period: 'once',
      amount_idr: Math.round(amt),
    };
    checkoutOpen = true;
  }

  async function cancelPendingOrder(ord: ApiBillingOrder) {
    if (ord.status !== 'pending' || cancellingOrderId) return;
    cancellingOrderId = ord.id;
    try {
      const res = await api.cancelBillingOrder(ord.id);
      orders = orders.map((o) => (o.id === res.order.id ? res.order : o));
      showToast(tr('Transaction cancelled.', 'Transaksi dibatalkan.'), 'info');
    } catch (err) {
      showToast(err instanceof ApiError ? err.detail || err.message : tr('Failed to cancel transaction.', 'Gagal membatalkan transaksi.'), 'error');
    } finally {
      cancellingOrderId = '';
    }
  }

  function reopenOrder(ord: ApiBillingOrder) {
    checkoutTarget = {
      kind: ord.kind,
      title: ord.kind === 'donation' ? tr('BANKSAL Voluntary Supporter', 'Donatur Sukarela BANKSAL') : `${tr('Plan', 'Paket')} ${ord.tier_slug || ''}`,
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
      <h1 class="t-display-lg">{tr('Plans & Support', 'Paket & Donasi')}</h1>
      <p class="t-body-lg muted">{tr('Choose a subscription for expanded Vault & BYO R2 storage, or support BANKSAL with a voluntary contribution.', 'Pilih langganan berperiode untuk kuota Vault & BYO R2, atau dukung lewat donasi sukarela.')}</p>
    </div>
    {#if !session.authenticated}
      <button type="button" class="btn btn--primary" onclick={() => navigate('/masuk?next=%2Fapp%2Fpaket')}>
        {tr('Sign In to Subscribe', 'Masuk untuk Membeli')}
      </button>
    {/if}
  </div>

  {#if errorMsg}
    <Alert kind="error" text={errorMsg} />
  {/if}

  {#if !loading && !billingEnabled}
    <Alert kind="info" text={tr('Billing is not enabled on this server yet. Administrators can configure QRIS or Mayar V2 under Settings → Payments.', 'Pembayaran belum diaktifkan pada server ini. Admin dapat mengaktifkan QRIS Mandiri atau Mayar V2 di menu Pengaturan → Pembayaran.')} />
  {/if}

  {#if missingGracePlan}
    <Alert
      kind="info"
      text={tr(
        `Your current ${subInfo?.tier_name ?? ''} subscription is in grace period until ${fmtDate(subInfo?.subscription?.grace_until)}.`,
        `Langganan ${subInfo?.tier_name ?? ''} Anda berada dalam masa tenggang hingga ${fmtDate(subInfo?.subscription?.grace_until)}.`,
      )}
    />
  {/if}

  {#if activeOrder}
    <section class="card pr-active-banner">
      <div>
        <span class="t-label-sm muted">{tr('Active Transaction', 'Transaksi Aktif')}</span>
        <p class="t-body-sm">
          Order <code class="mono">{activeOrder.id}</code> ({fmtIDR(activeOrder.amount_idr)}) —
          <strong>{statusLabel(activeOrder.status)}</strong>.
          {activeOrder.status === 'pending'
            ? tr('Complete or cancel before starting a new order.', 'Selesaikan atau batalkan sebelum membuat pesanan baru.')
            : tr('Complete this transaction before starting a new order.', 'Selesaikan sebelum membuat pesanan baru.')}
        </p>
      </div>
      <div class="pr-active-actions">
        {#if activeOrder.provider === 'qris_manual' && activeOrder.status === 'pending'}
          <button
            type="button"
            class="btn btn--secondary btn--sm"
            disabled={cancellingOrderId === activeOrder.id}
            onclick={() => void cancelPendingOrder(activeOrder!)}
          >
            {cancellingOrderId === activeOrder.id ? tr('Cancelling...', 'Membatalkan...') : tr('Cancel', 'Batalkan')}
          </button>
        {/if}
        <button type="button" class="btn btn--primary btn--sm" onclick={() => reopenOrder(activeOrder!)}>
          {tr('Continue', 'Lanjutkan')}
        </button>
      </div>
    </section>
  {/if}

  <div class="pr-toggle" role="tablist" aria-label={tr('Billing period', 'Pilih periode langganan')}>
    <button type="button" role="tab" aria-selected={period === 'monthly'} class:is-active={period === 'monthly'} onclick={() => (period = 'monthly')}>
      {tr('Monthly', 'Bulanan')}
    </button>
    <button type="button" role="tab" aria-selected={period === 'yearly'} class:is-active={period === 'yearly'} onclick={() => (period = 'yearly')}>
      {tr('Yearly', 'Tahunan')}
    </button>
  </div>

  {#if loading}
    <p class="muted">{tr('Loading plans...', 'Memuat paket...')}</p>
  {:else}
    <div class="pr-grid">
      {#each plans as plan (plan.slug)}
        {@const price = period === 'yearly' ? plan.price_yearly_idr : plan.price_monthly_idr}
        {@const rel = planRelation(plan)}
        <div class="pr-col">
          <article class="card pr-card">
            <div class="pr-card__head">
              <span class={`tier-chip tier-chip--${plan.badge_color}`}>{plan.name}</span>
              <h2 class="t-display-sm">{price > 0 ? fmtIDR(price) : tr('Unavailable', 'Belum tersedia')}</h2>
              <span class="t-label-sm muted">{period === 'yearly' ? tr('per year (365 days)', 'per tahun (365 hari)') : tr('per month (30 days)', 'per bulan (30 hari)')}</span>
            </div>
            {#if plan.description}
              <p class="t-body-sm muted">{plan.description}</p>
            {/if}
            <ul class="pr-list">
              <li><Icon name="check" size={14} /> Vault {plan.vault_unlimited ? 'Unlimited' : `${plan.vault_quota_gb} GB`}</li>
              <li><Icon name="check" size={14} /> {tr('Streaming', 'Stream')} {plan.can_stream ? tr('Enabled', 'Aktif') : tr('Disabled', 'Nonaktif')}</li>
              <li><Icon name="check" size={14} /> {tr('Offline Downloads', 'Download Offline')} {plan.can_download ? tr('Enabled', 'Aktif') : tr('Disabled', 'Nonaktif')}</li>
              <li><Icon name="check" size={14} /> BYO R2 {plan.byo_enabled ? tr('Enabled', 'Aktif') : tr('Locked', 'Terkunci')}</li>
              {#if plan.exempt_stream_quota}
                <li><Icon name="check" size={14} /> {tr('Exempt from daily streaming quota', 'Bebas kuota streaming harian')}</li>
              {/if}
            </ul>
            <button
              type="button"
              class="btn btn--primary btn--block"
              disabled={!billingEnabled || price <= 0 || rel === 'blocked_downgrade' || rel === 'current_active' || rel === 'current_manual'}
              onclick={() => startPlanCheckout(plan)}
            >
              {#if rel === 'current_manual' || rel === 'current_active'}
                {tr('Current Plan', 'Paket Saat Ini')}
              {:else if rel === 'blocked_downgrade'}
                {tr('Upgrade Only', 'Hanya Bisa Upgrade')}
              {:else if rel === 'switch_period'}
                {period === 'yearly' ? tr('Switch to Yearly', 'Beralih ke Tahunan') : tr('Switch to Monthly', 'Beralih ke Bulanan')}
              {:else if rel === 'renew'}
                {tr(`Renew ${plan.name}`, `Perpanjang ${plan.name}`)}
              {:else if rel === 'upgrade'}
                {tr(`Upgrade to ${plan.name}`, `Upgrade ke ${plan.name}`)}
              {:else}
                {tr(`Choose ${plan.name}`, `Pilih ${plan.name}`)}
              {/if}
            </button>
          </article>
          <div class="pr-card__note-slot">
            {#if rel === 'current_manual'}
              <p class="pr-card__note t-label-sm muted">{tr('Assigned manually by administrator.', 'Diberikan manual oleh admin.')}</p>
            {:else if rel === 'current_active'}
              <p class="pr-card__note t-label-sm muted">{tr(`Active until ${fmtDate(activePaidSub?.current_period_end)}. Renewal opens 3 days before expiry.`, `Aktif hingga ${fmtDate(activePaidSub?.current_period_end)}. Perpanjangan dibuka H-3.`)}</p>
            {:else if rel === 'switch_period'}
              <p class="pr-card__note t-label-sm muted">{tr(`Active until ${fmtDate(activePaidSub?.current_period_end)}. Switching extends from expiry.`, `Aktif hingga ${fmtDate(activePaidSub?.current_period_end)}. Perpanjangan dilanjutkan dari masa akhir.`)}</p>
            {:else if rel === 'renew'}
              <p class="pr-card__note t-label-sm muted">
                {#if subInfo?.in_grace}
                  {tr(`Grace period until ${fmtDate(subInfo.subscription?.grace_until)}.`, `Masa tenggang hingga ${fmtDate(subInfo.subscription?.grace_until)}.`)}
                {:else}
                  {tr(`Expires ${fmtDate(activePaidSub?.current_period_end)}.`, `Berakhir ${fmtDate(activePaidSub?.current_period_end)}.`)}
                {/if}
              </p>
            {/if}
          </div>
        </div>
      {:else}
        <div class="card">
          <p class="muted">{tr('No paid plans are currently enabled.', 'Belum ada paket berbayar yang diaktifkan oleh admin.')}</p>
        </div>
      {/each}

      <div class="pr-col">
        <article class="card pr-card pr-card--donation">
          <div class="pr-card__head">
            <span class="tier-chip tier-chip--rose">{tr('Supporter', 'Donatur Sukarela')}</span>
            <h2 class="t-display-sm">{tr('Support BANKSAL', 'Dukung BANKSAL')}</h2>
            <span class="t-label-sm muted">{tr('One-time contribution (does not change tier)', 'Pembayaran sekali (tidak mengubah tier)')}</span>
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
            <span class="field__label field__label--sm">{tr('Amount (IDR)', 'Nominal (IDR)')}</span>
            <input class="input" type="number" min={donationMin} max={donationMax} step="1000" bind:value={donationAmount} />
          </label>
          <button
            type="button"
            class="btn btn--secondary btn--block"
            disabled={!billingEnabled}
            onclick={startDonationCheckout}
          >
            <Icon name="favorite" size={14} />
            <span>{tr('Send Support', 'Kirim Donasi')}</span>
          </button>
        </article>
        <div class="pr-card__note-slot" aria-hidden="true"></div>
      </div>
    </div>

    {#if session.authenticated && orders.length > 0}
      <section class="card" style="margin-top:20px;">
        <h3 class="t-title-md" style="margin-bottom:12px;">{tr('Transaction History', 'Riwayat Transaksi')}</h3>
        <div class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th>Order</th>
                <th>{tr('Type', 'Jenis')}</th>
                <th>{tr('Method', 'Metode')}</th>
                <th>{tr('Amount', 'Nominal')}</th>
                <th>Status</th>
                <th>{tr('Date', 'Tanggal')}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {#each orders as ord (ord.id)}
                <tr>
                  <td class="mono">{ord.id}</td>
                  <td>{ord.kind === 'donation' ? tr('Donation', 'Donasi') : `${ord.tier_slug || '-'} (${ord.billing_period || '-'})`}</td>
                  <td>{ord.provider === 'qris_manual' ? tr('Manual QRIS', 'QRIS Mandiri') : ord.channel_code.toUpperCase()}</td>
                  <td>{fmtIDR(ord.amount_idr)}</td>
                  <td>{statusLabel(ord.status)}</td>
                  <td>{fmtDate(ord.created_at)}</td>
                  <td class="pr-row-actions">
                    <button type="button" class="btn btn--secondary btn--sm" onclick={() => reopenOrder(ord)}>
                      {ord.status === 'paid' ? tr('Receipt', 'Struk') : tr('Details', 'Detail')}
                    </button>
                    {#if ord.provider === 'qris_manual' && ord.status === 'pending'}
                      <button
                        type="button"
                        class="btn btn--secondary btn--sm"
                        disabled={cancellingOrderId === ord.id}
                        onclick={() => void cancelPendingOrder(ord)}
                      >
                        {tr('Cancel', 'Batalkan')}
                      </button>
                    {/if}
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
  <main id="main" style="width:100%;max-width:none;padding:clamp(20px,2.5vw,32px) clamp(16px,2.5vw,32px);">
    {@render pricingContent()}
  </main>
{/if}

<style>
  .pr-active-banner {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    margin-bottom: 16px;
    border-color: color-mix(in srgb, var(--accent, #e4b467) 45%, transparent);
  }
  .pr-active-actions, .pr-row-actions { display: flex; gap: 8px; flex-wrap: wrap; }
  .pr-toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    align-self: center;
    inline-size: fit-content;
    margin-inline: auto;
    gap: 4px;
    padding: 4px;
    border-radius: 12px;
    border: 1px solid var(--border, rgba(255,255,255,0.12));
    background: var(--inset-90, rgba(255,255,255,0.03));
    margin-bottom: 20px;
  }
  .pr-toggle button {
    padding: 8px 18px;
    border-radius: 8px;
    border: 0;
    background: transparent;
    color: var(--soft, inherit);
    cursor: pointer;
    font-weight: 600;
    white-space: nowrap;
  }
  .pr-toggle button.is-active {
    background: var(--accent, #e4b467);
    color: #16130d;
  }
  .pr-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 240px), 1fr));
    gap: 16px;
    align-items: stretch;
  }
  .pr-col {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .pr-card {
    display: flex;
    flex-direction: column;
    gap: 14px;
    flex: 1;
    min-width: 0;
  }
  .pr-card__note-slot {
    min-height: 0;
    padding-inline: 4px;
  }
  @media (min-width: 640px) {
    .pr-card__note-slot {
      min-height: 2.8em;
    }
  }
  .pr-card__note {
    margin: 0;
    text-align: center;
    line-height: 1.35;
  }
  .pr-card__head { display: flex; flex-direction: column; gap: 6px; align-items: flex-start; }
  .pr-list { list-style: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 8px; font-size: 0.9rem; }
  .pr-list li { display: flex; align-items: center; gap: 8px; }
  .pr-card > .btn { margin-top: auto; }
  .pr-presets { display: flex; flex-wrap: wrap; gap: 8px; }
  .pr-presets .is-picked { border-color: var(--accent, #e4b467); }
</style>
