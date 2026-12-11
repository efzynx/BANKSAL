import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import ToastHost from './ToastHost.svelte';
import { clearToasts, showToast } from '../lib/toast.svelte';

describe('ToastHost', () => {
  beforeEach(() => {
    clearToasts();
  });

  it('menampilkan toast popover=manual dengan tombol tutup dan bisa ditutup', async () => {
    const user = userEvent.setup();
    const { container } = render(ToastHost);

    showToast('Pengaturan disimpan.', 'success');

    const popoverEl = await screen.findByRole('group');
    expect(popoverEl).toHaveAttribute('popover', 'manual');
    expect(popoverEl).toHaveTextContent('Pengaturan disimpan.');

    const liveRegion = container.querySelector('[aria-live="polite"]');
    expect(liveRegion).toHaveTextContent('Pengaturan disimpan.');

    await user.click(screen.getByRole('button', { name: 'Tutup notifikasi' }));
    expect(container.querySelector('[popover="manual"]')).not.toBeInTheDocument();
  });
});
