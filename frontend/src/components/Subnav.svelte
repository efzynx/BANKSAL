<script lang="ts">
  import Icon from './Icon.svelte';
  import { linkClick } from '../lib/router.svelte';
  import { tr } from '../lib/i18n.svelte';

  interface Props {
    kind: 'member' | 'admin';
    active: 'saya' | 'saya_profil' | 'saya_key' | 'saya_pengaturan' | 'ringkasan' | 'keys' | 'pengguna' | 'storage' | 'pengaturan';
  }

  let { kind, active }: Props = $props();

  let items = $derived(
    kind === 'admin'
      ? ([
          { key: 'ringkasan', href: '/app/admin', label: tr('Overview', 'Ringkasan'), icon: 'monitoring' },
          { key: 'keys', href: '/app/admin/key', label: 'API Keys', icon: 'vpn_key' },
          { key: 'pengguna', href: '/app/admin/pengguna', label: tr('Users', 'Pengguna'), icon: 'verified_user' },
          { key: 'storage', href: '/app/admin/storage', label: tr('Storage', 'Penyimpanan'), icon: 'cloud' },
          { key: 'pengaturan', href: '/app/admin/pengaturan', label: tr('Settings', 'Pengaturan'), icon: 'shield_lock' },
        ] as const)
      : ([
          { key: 'saya', href: '/app/saya', label: tr('Dashboard', 'Dashboard'), icon: 'monitoring' },
          { key: 'saya_profil', href: '/app/saya/profil', label: tr('Profile', 'Profil'), icon: 'person' },
          { key: 'saya_key', href: '/app/saya/key', label: 'API Keys', icon: 'vpn_key' },
          { key: 'saya_pengaturan', href: '/app/saya/pengaturan', label: tr('Settings', 'Pengaturan'), icon: 'tune' },
        ] as const),
  );
</script>

<nav class="subnav" aria-label={kind === 'admin' ? tr('Admin navigation', 'Menu admin') : tr('Account navigation', 'Menu akun')}>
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
