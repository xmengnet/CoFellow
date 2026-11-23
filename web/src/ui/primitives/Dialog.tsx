import type { FormEvent, ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { Dialog } from '@base-ui/react/dialog';
import { AlertDialog } from '@base-ui/react/alert-dialog';

export interface FormDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: ReactNode;
  children: ReactNode;
  submitLabel: string;
  submitting?: boolean;
  error?: string | null;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
}

export function FormDialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  submitLabel,
  submitting,
  error,
  onSubmit,
}: FormDialogProps) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop className="ui-dialog-backdrop" />
        <Dialog.Popup className="ui-dialog-popup">
          <div>
            <Dialog.Title className="ui-dialog-title">{title}</Dialog.Title>
            {description && (
              <Dialog.Description className="ui-dialog-description">
                {description}
              </Dialog.Description>
            )}
          </div>
          <form className="ui-dialog-form" onSubmit={onSubmit}>
            {children}
            {error && <div className="ui-field__error">{error}</div>}
            <div className="ui-dialog-actions">
              <Dialog.Close className="ui-button ui-button--ghost" type="button">
                取消
              </Dialog.Close>
              <button className="ui-button ui-button--primary" disabled={submitting} type="submit">
                {submitting ? '处理中…' : submitLabel}
              </button>
            </div>
          </form>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void> | void;
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  danger,
  onConfirm,
}: ConfirmDialogProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setBusy(false);
      setError(null);
    }
  }, [open]);

  const handleConfirm = async () => {
    setBusy(true);
    setError(null);
    try {
      await onConfirm();
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <AlertDialog.Root open={open} onOpenChange={onOpenChange}>
      <AlertDialog.Portal>
        <AlertDialog.Backdrop className="ui-dialog-backdrop" />
        <AlertDialog.Popup className="ui-dialog-popup">
          <div>
            <AlertDialog.Title className="ui-dialog-title">{title}</AlertDialog.Title>
            {description && (
              <AlertDialog.Description className="ui-dialog-description">
                {description}
              </AlertDialog.Description>
            )}
          </div>
          {error && <div className="ui-field__error">{error}</div>}
          <div className="ui-dialog-actions">
            <AlertDialog.Close className="ui-button ui-button--ghost" type="button">
              取消
            </AlertDialog.Close>
            <button
              className={`ui-button ${danger ? 'ui-button--danger' : 'ui-button--primary'}`}
              disabled={busy}
              type="button"
              onClick={handleConfirm}
            >
              {busy ? '处理中…' : confirmLabel}
            </button>
          </div>
        </AlertDialog.Popup>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
