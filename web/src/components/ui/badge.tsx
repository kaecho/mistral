import type { ReactNode } from 'react';
import { cn } from '../../lib/cn';

export type BadgeTone = 'ok' | 'warn' | 'bad' | 'neutral' | 'accent' | 'outline';

const TONE_CLASSES: Record<BadgeTone, string> = {
  ok: 'text-[var(--status-ok)] bg-[var(--status-ok-bg)] border-[var(--status-ok-border)]',
  warn: 'text-[var(--status-warn)] bg-[var(--status-warn-bg)] border-[var(--status-warn-border)]',
  bad: 'text-[var(--status-bad)] bg-[var(--status-bad-bg)] border-[var(--status-bad-border)]',
  accent: 'text-[var(--accent-text)] bg-[var(--accent-soft)] border-[var(--accent-border)]',
  neutral: 'text-[var(--text-secondary)] bg-[var(--bg-subtle)] border-[var(--border-default)]',
  outline: 'text-[var(--text-muted)] bg-transparent border-[var(--border-default)]',
};

export interface BadgeProps {
  tone?: BadgeTone;
  dot?: boolean;
  className?: string;
  children: ReactNode;
  title?: string;
}

export function Badge({ tone = 'neutral', dot = false, className, children, title }: BadgeProps) {
  return (
    <span
      title={title}
      className={cn(
        'inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs font-medium leading-4 whitespace-nowrap',
        TONE_CLASSES[tone],
        className,
      )}
    >
      {dot ? (
        <span className="size-1.5 rounded-full bg-current shrink-0" aria-hidden="true" />
      ) : null}
      {children}
    </span>
  );
}
