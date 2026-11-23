import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';

export type ToastKind = 'default' | 'success' | 'error';

interface ToastItem {
  id: number;
  message: string;
  kind: ToastKind;
}

let pushToast: ((item: ToastItem) => void) | null = null;
let nextId = 1;

export function toast(message: string, kind: ToastKind = 'default'): void {
  if (!pushToast) {
    console.info(`[toast] ${message}`);
    return;
  }
  pushToast({ id: nextId++, message, kind });
}

export function ToastHost() {
  const [items, setItems] = useState<ToastItem[]>([]);

  useEffect(() => {
    pushToast = (item) => setItems((previous) => [...previous.slice(-2), item]);
    return () => {
      pushToast = null;
    };
  }, []);

  useEffect(() => {
    if (items.length === 0) return;
    const timer = window.setTimeout(() => {
      setItems((previous) => previous.slice(1));
    }, 2400);
    return () => window.clearTimeout(timer);
  }, [items]);

  return createPortal(
    <div className="ui-toast-host">
      {items.map((item) => (
        <div className="ui-toast" data-kind={item.kind} key={item.id} role="status">
          <span className="ui-toast__dot" />
          <span>{item.message}</span>
        </div>
      ))}
    </div>,
    document.body
  );
}
