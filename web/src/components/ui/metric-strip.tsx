import type { ReactNode } from 'react';
import { cn } from '../../lib/cn';

function Root({
  columns = 6,
  className,
  children,
}: {
  columns?: 3 | 4 | 6;
  className?: string;
  children: ReactNode;
}) {
  const colClass =
    columns === 3
      ? 'grid-cols-1 sm:grid-cols-3'
      : columns === 4
        ? 'grid-cols-2 lg:grid-cols-4'
        : 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-6';

  return (
    <div
      className={cn(
        'grid gap-px overflow-hidden rounded-lg border border-[var(--border-default)] bg-[var(--border-default)]',
        colClass,
        className,
      )}
    >
      {children}
    </div>
  );
}

function Item({
  label,
  value,
  subValue,
  tone = 'default',
}: {
  label: string;
  value: string;
  subValue?: string;
  tone?: 'default' | 'ok' | 'warn' | 'bad';
}) {
  const valueColor =
    tone === 'ok'
      ? 'text-[var(--status-ok)]'
      : tone === 'warn'
        ? 'text-[var(--status-warn)]'
        : tone === 'bad'
          ? 'text-[var(--status-bad)]'
          : 'text-[var(--text-primary)]';

  return (
    <div className="min-w-0 bg-[var(--bg-surface)] px-3.5 py-3">
      <div className="truncate text-xs text-[var(--text-muted)]">{label}</div>
      <div className={cn('mt-1 truncate font-mono text-lg font-semibold tabular-nums leading-tight', valueColor)}>
        {value}
      </div>
      {subValue ? (
        <div className="mt-0.5 truncate font-mono text-[11px] text-[var(--text-muted)] tabular-nums">
          {subValue}
        </div>
      ) : null}
    </div>
  );
}

export const MetricStrip = {
  Root,
  Item,
};
