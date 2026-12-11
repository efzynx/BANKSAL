// Store toast mengikuti panduan persistent-toast-notifications:
// - Tidak memunculkan toast di belakang dialog modal (antre sampai dialog tutup)
// - Mengumumkan ke pembaca layar via ariaNotify() atau fallback ARIA live region
// - Menunda auto-dismiss selama fokus/hover ada di dalam toast

export type ToastKind = 'success' | 'info' | 'warning' | 'error';

export interface ToastItem {
  id: number;
  kind: ToastKind;
  text: string;
  persistent: boolean;
}

interface QueuedToast {
  kind: ToastKind;
  text: string;
  persistent: boolean;
}

export const toastState = $state<{
  items: ToastItem[];
  announcement: string;
}>({
  items: [],
  announcement: '',
});

let nextId = 1;
const pendingWhileModal: QueuedToast[] = [];
const timers = new Map<number, ReturnType<typeof setTimeout>>();

function hasOpenModal(): boolean {
  if (typeof document === 'undefined') return false;
  try {
    return document.querySelector('dialog:modal') !== null;
  } catch {
    return document.querySelector('dialog[open]') !== null;
  }
}

function announce(text: string, kind: ToastKind) {
  if (typeof document !== 'undefined') {
    const doc = document as Document & {
      ariaNotify?: (msg: string, opts?: { priority?: 'normal' | 'high' }) => void;
    };
    if (typeof doc.ariaNotify === 'function') {
      doc.ariaNotify(text, { priority: kind === 'error' ? 'high' : 'normal' });
      return;
    }
  }
  // Fallback ARIA live region untuk browser tanpa ariaNotify().
  toastState.announcement = '';
  queueMicrotask(() => {
    toastState.announcement = text;
  });
}

function pushNow(item: QueuedToast) {
  const id = nextId++;
  toastState.items = [...toastState.items, { id, ...item }];
  announce(item.text, item.kind);
  if (!item.persistent) {
    scheduleDismiss(id, 5000);
  }
}

export function scheduleDismiss(id: number, delayMs = 5000) {
  pauseDismiss(id);
  const handle = setTimeout(() => {
    dismissToast(id);
  }, delayMs);
  timers.set(id, handle);
}

export function pauseDismiss(id: number) {
  const existing = timers.get(id);
  if (existing !== undefined) {
    clearTimeout(existing);
    timers.delete(id);
  }
}

export function showToast(
  text: string,
  kind: ToastKind = 'info',
  opts?: { persistent?: boolean },
) {
  const entry: QueuedToast = {
    kind,
    text,
    persistent: opts?.persistent ?? kind === 'error',
  };
  if (hasOpenModal()) {
    pendingWhileModal.push(entry);
    return;
  }
  pushNow(entry);
}

export function flushDeferredToasts() {
  if (hasOpenModal() || pendingWhileModal.length === 0) return;
  const queued = pendingWhileModal.splice(0, pendingWhileModal.length);
  for (const item of queued) {
    pushNow(item);
  }
}

export function dismissToast(id: number) {
  pauseDismiss(id);
  toastState.items = toastState.items.filter((t) => t.id !== id);
}

export function clearToasts() {
  for (const h of timers.values()) clearTimeout(h);
  timers.clear();
  pendingWhileModal.length = 0;
  toastState.items = [];
  toastState.announcement = '';
}
