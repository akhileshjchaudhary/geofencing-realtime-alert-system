import { useCallback, useState } from 'react';

export type ToastTone = 'success' | 'error' | 'info' | 'danger';

export interface Toast {
  id: number;
  tone: ToastTone;
  title: string;
  body?: string;
}

export type Notify = (toast: Omit<Toast, 'id'>) => void;

const VISIBLE_MS = 7_000;
const MAX_VISIBLE = 5;

let nextId = 1;

export function useToasts() {
  const [toasts, setToasts] = useState<Toast[]>([]);

  const dismiss = useCallback((id: number) => {
    setToasts((current) => current.filter((toast) => toast.id !== id));
  }, []);

  const notify: Notify = useCallback(
    (toast) => {
      const id = nextId++;
      setToasts((current) => [...current, { ...toast, id }].slice(-MAX_VISIBLE));
      setTimeout(() => dismiss(id), VISIBLE_MS);
    },
    [dismiss],
  );

  return { toasts, notify, dismiss };
}
