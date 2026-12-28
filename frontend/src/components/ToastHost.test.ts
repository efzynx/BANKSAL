import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import ToastHost from './ToastHost.svelte';
import { clearToasts, showToast } from '../lib/toast.svelte';

describe('ToastHost', () => {
  beforeEach(() => {
    clearToasts();
  });

  it('merender satu wadah popover=manual saat ada toast, menumpuk beberapa toast, dan menghapus wadah saat kosong', async () => {
    const user = userEvent.setup();
    const { container } = render(ToastHost);

    // Saat tidak ada toast, tidak boleh ada elemen popover di DOM.
    expect(container.querySelector('[popover="manual"]')).not.toBeInTheDocument();

    showToast('Pengaturan disimpan.', 'success');
    showToast('Key baru dibuat.', 'info');

    const items = await screen.findAllByRole('group');
    expect(items).toHaveLength(2);
    expect(items[0]).not.toHaveAttribute('popover');
    expect(items[0]).toHaveTextContent('Pengaturan disimpan.');
    expect(items[1]).toHaveTextContent('Key baru dibuat.');

    const popovers = container.querySelectorAll('[popover="manual"]');
    expect(popovers).toHaveLength(1);
    expect(popovers[0]).toHaveClass('toast-region');

    const liveRegion = container.querySelector('[aria-live="polite"]');
    expect(liveRegion).toHaveTextContent('Key baru dibuat.');

    const closeBtns = screen.getAllByRole('button', { name: 'Dismiss notification' });
    await user.click(closeBtns[0]);
    expect(screen.getAllByRole('group')).toHaveLength(1);

    await user.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(container.querySelector('[popover="manual"]')).not.toBeInTheDocument();
  });
});
