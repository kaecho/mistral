import { AlertDialog as BaseAlertDialog } from '@base-ui/react/alert-dialog';
import { Button } from './button';

export interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel: string;
  cancelLabel: string;
  destructive?: boolean;
  loading?: boolean;
  onConfirm: () => void | Promise<void>;
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  cancelLabel,
  destructive = true,
  loading = false,
  onConfirm,
}: ConfirmDialogProps) {
  return (
    <BaseAlertDialog.Root open={open} onOpenChange={onOpenChange}>
      <BaseAlertDialog.Portal>
        <BaseAlertDialog.Backdrop className="fixed inset-0 z-40 bg-zinc-950/50 transition-opacity duration-150 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0" />
        <BaseAlertDialog.Popup className="fixed top-1/2 left-1/2 z-50 w-[min(92vw,440px)] -translate-x-1/2 -translate-y-1/2 rounded-xl border border-[var(--border-default)] bg-[var(--bg-elevated)] p-5 shadow-xl transition-[transform,opacity] duration-150 ease-out data-[starting-style]:opacity-0 data-[starting-style]:scale-95 data-[ending-style]:opacity-0 data-[ending-style]:scale-95 focus-visible:outline-none">
          <BaseAlertDialog.Title className="text-base font-semibold text-[var(--text-primary)] text-balance">
            {title}
          </BaseAlertDialog.Title>
          <BaseAlertDialog.Description className="mt-2 text-sm text-[var(--text-secondary)] text-pretty">
            {description}
          </BaseAlertDialog.Description>
          <div className="mt-5 flex items-center justify-end gap-2">
            <BaseAlertDialog.Close
              render={<Button variant="secondary" disabled={loading} />}
            >
              {cancelLabel}
            </BaseAlertDialog.Close>
            <Button
              variant={destructive ? 'danger' : 'primary'}
              loading={loading}
              className={
                destructive
                  ? 'border-[var(--status-bad)] bg-[var(--status-bad)] text-white hover:bg-red-700 hover:border-red-700 dark:bg-red-600 dark:border-red-600 dark:hover:bg-red-500'
                  : undefined
              }
              onClick={() => void onConfirm()}
            >
              {confirmLabel}
            </Button>
          </div>
        </BaseAlertDialog.Popup>
      </BaseAlertDialog.Portal>
    </BaseAlertDialog.Root>
  );
}
