<script lang="ts">
  import Icon from './Icon.svelte';
  import { linkClick } from '../lib/router.svelte';

  interface Props {
    kind: 'member' | 'admin';
    active: 'saya' | 'saya_key' | 'ringkasan' | 'keys' | 'pengguna' | 'storage' | 'pengaturan';
  }

  let { kind, active }: Props = $props();

  const memberLinks = [
    { key: 'saya', href: '/app/saya', label: 'Ringkasan', icon: 'monitoring' },
    { key: 'saya_key', href: '/app/saya/key', label: 'API Key', icon: 'vpn_key' },
  ] as const;

  const adminLinks = [
    { key: 'ringkasan', href: '/app/admin', label: 'Ringkasan', icon: 'monitoring' },
    { key: 'keys', href: '/app/admin/key', label: 'API Key', icon: 'vpn_key' },
    { key: 'pengguna', href: '/app/admin/pengguna', label: 'Pengguna', icon: 'verified_user' },
    { key: 'storage', href: '/app/admin/storage', label: 'Penyimpanan', icon: 'cloud' },
    { key: 'pengaturan', href: '/app/admin/pengaturan', label: 'Pengaturan', icon: 'shield_lock' },
  ] as const;

  let items = $derived(kind === 'admin' ? adminLinks : memberLinks);
</script>

<nav class="subnav" aria-label={kind === 'admin' ? 'Menu admin' : 'Menu akun'}>
  {#each items as item}
    <a
      class="subnav__item"
      href={item.href}
      aria-current={active === item.key ? 'page' : undefined}
      onclick={(e) => linkClick(e, item.href)}
    >
      <Icon name={item.icon} filled={active === item.key} size={15} />
      <span>{item.label}</span>
    </a>
  {/each}
</nav>
