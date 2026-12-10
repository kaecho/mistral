import type { HTMLAttributes, ReactNode } from 'react';
import { cn } from '../../lib/cn';

function Root({
  className,
  children,
  ...props
}: HTMLAttributes<HTMLDivElement> & { children: ReactNode }) {
  return (
    <section
      className={cn(
        'rounded-xl border border-[var(--border-default)] bg-[var(--bg-surface)]',
        className,
      )}
      {...props}
    >
      {children}
    </section>
  );
}

function Header({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-start justify-between gap-3 border-b border-[var(--border-default)] px-5 py-4',
        className,
      )}
    >
      {children}
    </div>
  );
}

function Title({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <h2
      className={cn(
        'text-base font-semibold text-[var(--text-primary)] text-balance leading-snug',
        className,
      )}
    >
      {children}
    </h2>
  );
}

function Description({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <p className={cn('mt-1 text-xs text-[var(--text-muted)] text-pretty max-w-3xl', className)}>
      {children}
    </p>
  );
}

function Body({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return <div className={cn('p-5', className)}>{children}</div>;
}

export const Panel = {
  Root,
  Header,
  Title,
  Description,
  Body,
};
