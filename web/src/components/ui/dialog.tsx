import type { ReactNode } from 'react';
import { Dialog as BaseDialog } from '@base-ui/react/dialog';
import { X } from 'lucide-react';
import { cn } from '../../lib/cn';

export interface ModalDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  className?: string;
  closeLabel?: string;
}

export function ModalDialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  className,
  closeLabel = 'Close',
}: ModalDialogProps) {
  return (
    <BaseDialog.Root open={open} onOpenChange={onOpenChange}>
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className="fixed inset-0 z-40 bg-zinc-950/50 transition-opacity duration-150 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0" />
        <BaseDialog.Popup
          className={cn(
            'fixed top-1/2 left-1/2 z-50 w-[min(92vw,540px)] max-h-[88dvh] -translate-x-1/2 -translate-y-1/2',
            'flex flex-col rounded-xl border border-[var(--border-default)] bg-[var(--bg-elevated)] shadow-xl',
            'transition-[transform,opacity] duration-150 ease-out data-[starting-style]:opacity-0 data-[starting-style]:scale-95 data-[ending-style]:opacity-0 data-[ending-style]:scale-95',
            'focus-visible:outline-none',
            className,
          )}
        >
          <div className="flex items-start justify-between gap-3 border-b border-[var(--border-default)] px-5 py-4">
            <div className="min-w-0">
              <BaseDialog.Title className="text-base font-semibold text-[var(--text-primary)] text-balance">
                {title}
              </BaseDialog.Title>
              {description ? (
                <BaseDialog.Description className="mt-1 text-xs text-[var(--text-muted)] text-pretty">
                  {description}
                </BaseDialog.Description>
              ) : null}
            </div>
            <BaseDialog.Close
              aria-label={closeLabel}
              className="inline-flex size-8 shrink-0 items-center justify-center rounded-md border border-transparent text-[var(--text-muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--text-primary)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <X className="size-4" aria-hidden="true" />
            </BaseDialog.Close>
          </div>
          <div className="overflow-y-auto overscroll-contain px-5 py-4">{children}</div>
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  );
}

export interface DrawerSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  closeLabel?: string;
}

export function DrawerSheet({
  open,
  onOpenChange,
  title,
  description,
  children,
  closeLabel = 'Close',
}: DrawerSheetProps) {
  return (
    <BaseDialog.Root open={open} onOpenChange={onOpenChange}>
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className="fixed inset-0 z-40 bg-zinc-950/45 transition-opacity duration-150 data-[starting-style]:opacity-0 data-[ending-style]:opacity-0" />
        <BaseDialog.Popup
          className={cn(
            'fixed inset-y-0 right-0 z-50 flex h-dvh w-[min(94vw,540px)] flex-col',
            'border-l border-[var(--border-default)] bg-[var(--bg-elevated)] shadow-2xl',
            'transition-[transform,opacity] duration-200 ease-out data-[starting-style]:translate-x-8 data-[starting-style]:opacity-0 data-[ending-style]:translate-x-8 data-[ending-style]:opacity-0',
            'focus-visible:outline-none',
          )}
        >
          <div className="flex items-start justify-between gap-3 border-b border-[var(--border-default)] px-5 py-4">
            <div className="min-w-0">
              <BaseDialog.Title className="text-base font-semibold text-[var(--text-primary)] text-balance">
                {title}
              </BaseDialog.Title>
              {description ? (
                <BaseDialog.Description className="mt-1 text-xs text-[var(--text-muted)] text-pretty">
                  {description}
                </BaseDialog.Description>
              ) : null}
            </div>
            <BaseDialog.Close
              aria-label={closeLabel}
              className="inline-flex size-8 shrink-0 items-center justify-center rounded-md border border-transparent text-[var(--text-muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--text-primary)] cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <X className="size-4" aria-hidden="true" />
            </BaseDialog.Close>
          </div>
          <div className="flex-1 overflow-y-auto overscroll-contain px-5 py-4">{children}</div>
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  );
}
