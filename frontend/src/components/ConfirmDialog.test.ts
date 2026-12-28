import { describe, it, expect, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import ConfirmDialog from './ConfirmDialog.svelte';

describe('ConfirmDialog', () => {
  it('merender native <dialog> tanpa role/aria-modal duplikat dan memanggil callback', async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    const onCancel = vi.fn();

    const { container } = render(ConfirmDialog, {
      props: {
        open: true,
        title: 'Hapus API key?',
        message: 'Key akan dihapus permanen.',
        details: [{ label: 'Nama', value: 'StudioEQ' }],
        confirmLabel: 'Hapus permanen',
        onConfirm,
        onCancel,
      },
    });

    const dialog = container.querySelector('dialog');
    expect(dialog).toBeInTheDocument();
    expect(dialog).toHaveAttribute('open');
    expect(dialog).not.toHaveAttribute('role');
    expect(dialog).not.toHaveAttribute('aria-modal');
    expect(dialog).toHaveAttribute('closedby', 'any');

    expect(screen.getByText('Hapus API key?')).toBeInTheDocument();
    expect(screen.getByText('StudioEQ')).toBeInTheDocument();

    const cancelBtn = screen.getByRole('button', { name: 'Cancel' });
    expect(cancelBtn).toHaveAttribute('autofocus');

    await user.click(screen.getByRole('button', { name: /Hapus permanen/i }));
    expect(onConfirm).toHaveBeenCalledTimes(1);

    await user.click(cancelBtn);
    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});
