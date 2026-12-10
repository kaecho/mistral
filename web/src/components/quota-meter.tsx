import { cn } from '../lib/cn';
import {
  computeDaysUntil,
  formatCurrency,
  formatTimestamp,
  formatUsagePercent,
  type Locale,
} from '../lib/format';
import { useI18n } from '../lib/i18n';
import type { QuotaBudget, QuotaView } from '../lib/types';
import { Badge } from './ui/badge';

function formatQuotaAge(seconds: number | undefined, t: ReturnType<typeof useI18n>['t']): string {
  const n = Math.max(0, Math.floor(Number(seconds ?? 0)));
  if (n < 10) return t('quotaJustNow');
  if (n < 60) return t('quotaSecondsAgo', { n });
  if (n < 3600) return t('quotaMinutesAgo', { n: Math.floor(n / 60) });
  return t('quotaHoursAgo', { n: Math.floor(n / 3600) });
}

function scopeLabel(scope: string | undefined, t: ReturnType<typeof useI18n>['t']): string {
  switch ((scope ?? '').toUpperCase()) {
    case 'CHAT':
      return t('quotaScopeChat');
    case 'API':
      return t('quotaScopeApi');
    case 'MISTRAL_CODE':
      return t('quotaScopeCode');
    default:
      return '';
  }
}

function resetLabel(
  iso: string | undefined,
  locale: Locale,
  t: ReturnType<typeof useI18n>['t'],
): string {
  if (!iso) return '';
  const time = formatTimestamp(iso, locale, 'short');
  const days = computeDaysUntil(iso);
  if (days && days > 0) {
    return `${t('quotaResets', { time })} (${t('quotaDaysLeft', { n: days })})`;
  }
  return t('quotaResets', { time });
}

function QuotaProgressRow({
  label,
  budget,
  activeBucket,
}: {
  label: string;
  budget: QuotaBudget;
  activeBucket: boolean;
}) {
  const { locale, t } = useI18n();
  const rawPct = Number(budget.usage_percentage ?? 0);
  const widthPct = Math.max(0, Math.min(100, rawPct));
  const barTone = budget.exhausted
    ? 'bg-[var(--status-bad)]'
    : widthPct >= 90
      ? 'bg-amber-500'
      : activeBucket
        ? 'bg-[var(--accent)]'
        : 'bg-zinc-400 dark:bg-zinc-500';

  return (
    <div className="space-y-1.5">
      <div className="flex min-h-[22px] flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex items-center gap-1.5 min-w-0">
          <span className="font-medium text-[var(--text-secondary)]">{label}</span>
          {activeBucket ? <Badge tone="accent">{t('quotaActiveBucket')}</Badge> : null}
        </div>
        <span className="font-mono text-xs font-medium text-[var(--text-primary)] tabular-nums">
          {formatCurrency(budget.used, budget.currency, locale)} /{' '}
          {formatCurrency(budget.initial_budget, budget.currency, locale)}
        </span>
      </div>

      <div
        role="progressbar"
        aria-label={label}
        aria-valuenow={Math.round(widthPct)}
        aria-valuemin={0}
        aria-valuemax={100}
        className="h-2 w-full overflow-hidden rounded-full border border-[var(--border-default)] bg-[var(--bg-subtle)]"
      >
        <div
          className={cn('h-full rounded-full transition-[width] duration-200', barTone)}
          style={{ width: `${widthPct.toFixed(1)}%` }}
        />
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
        <span className={cn(budget.exhausted && 'font-medium text-[var(--status-bad)]')}>
          {budget.exhausted
            ? t('quotaExhausted')
            : budget.payg_enabled
              ? `${formatUsagePercent(rawPct)} · ${t('quotaPayg')}`
              : formatUsagePercent(rawPct)}
        </span>
        <span className="tabular-nums">{resetLabel(budget.reset_at, locale, t)}</span>
      </div>
    </div>
  );
}

/** Explicit variant for dense Overview rail summary */
export function QuotaCompactSummary({ quota }: { quota?: QuotaView | null }) {
  const { locale, t } = useI18n();
  if (!quota || (!quota.api && !quota.vibe)) return null;

  const activeBudget = quota.applicable === 'vibe' ? quota.vibe : quota.api;
  const secondaryBudget = quota.applicable === 'vibe' ? quota.api : quota.vibe;
  const activeTitle = quota.applicable === 'vibe' ? 'Vibe' : 'API';
  const secondaryTitle = quota.applicable === 'vibe' ? 'API' : 'Vibe';

  return (
    <div className="mt-2 space-y-1.5">
      {activeBudget ? (
        <div className="space-y-1">
          <div className="flex items-center justify-between gap-2 text-[11px]">
            <span className="font-medium text-[var(--text-secondary)]">
              {activeTitle}{' '}
              <span className="text-[var(--accent-text)]">({formatUsagePercent(activeBudget.usage_percentage)})</span>
            </span>
            <span className="font-mono text-[var(--text-muted)] tabular-nums">
              {formatCurrency(activeBudget.used, activeBudget.currency, locale)} /{' '}
              {formatCurrency(activeBudget.initial_budget, activeBudget.currency, locale)}
            </span>
          </div>
          <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--bg-subtle)]">
            <div
              className={cn(
                'h-full rounded-full',
                activeBudget.exhausted
                  ? 'bg-[var(--status-bad)]'
                  : activeBudget.usage_percentage >= 90
                    ? 'bg-amber-500'
                    : 'bg-[var(--accent)]',
              )}
              style={{ width: `${Math.max(0, Math.min(100, activeBudget.usage_percentage)).toFixed(1)}%` }}
            />
          </div>
        </div>
      ) : null}
      {secondaryBudget ? (
        <div className="flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
          <span>{secondaryTitle}</span>
          <span className="font-mono tabular-nums">
            {formatCurrency(secondaryBudget.used, secondaryBudget.currency, locale)} /{' '}
            {formatCurrency(secondaryBudget.initial_budget, secondaryBudget.currency, locale)}
          </span>
        </div>
      ) : null}
      {quota.auto_disabled ? (
        <div className="text-[11px] font-medium text-[var(--status-bad)]">
          {t('quotaAutoDisabled', { time: formatTimestamp(quota.reset_at, locale, 'short') })}
        </div>
      ) : null}
    </div>
  );
}

/** Explicit variant for full Credentials detail view */
export function QuotaDetailPanel({
  quota,
  monitoringEnabled,
}: {
  quota?: QuotaView | null;
  monitoringEnabled: boolean;
}) {
  const { locale, t } = useI18n();

  if (!monitoringEnabled) {
    return (
      <div className="mt-3 rounded-lg border border-dashed border-[var(--border-default)] px-3 py-2 text-xs text-[var(--text-muted)]">
        {t('quotaMonitoringOff')}
      </div>
    );
  }

  if (!quota) {
    return (
      <div className="mt-3 rounded-lg border border-dashed border-[var(--border-default)] px-3 py-2 text-xs text-[var(--text-muted)]">
        {t('quotaNone')}
      </div>
    );
  }

  const scope = scopeLabel(quota.scope, t);

  return (
    <div className="mt-3.5 rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/50 p-3.5 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex flex-wrap items-center gap-1.5">
          {quota.plan ? (
            <span className="font-medium text-[var(--text-primary)]">
              {t('quotaPlan', { plan: quota.plan })}
            </span>
          ) : null}
          {scope ? <Badge tone="outline">{scope}</Badge> : null}
        </div>
        {quota.fetched_at ? (
          <span className="text-[11px] text-[var(--text-muted)] tabular-nums">
            {t('quotaUpdated', { age: formatQuotaAge(quota.age_seconds, t) })}
          </span>
        ) : null}
      </div>

      {quota.api || quota.vibe ? (
        <div className="grid gap-3.5 sm:grid-cols-2">
          {quota.vibe ? (
            <QuotaProgressRow
              label={t('quotaVibe')}
              budget={quota.vibe}
              activeBucket={quota.applicable === 'vibe'}
            />
          ) : null}
          {quota.api ? (
            <QuotaProgressRow
              label={t('quotaApi')}
              budget={quota.api}
              activeBucket={quota.applicable === 'api'}
            />
          ) : null}
        </div>
      ) : null}

      {quota.auto_disabled ? (
        <div className="rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-2.5 py-1.5 text-xs text-[var(--status-bad)]">
          {t('quotaAutoDisabled', { time: formatTimestamp(quota.reset_at, locale, 'short') })}
        </div>
      ) : null}

      {quota.suspect_until ? (
        <div className="rounded-md border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] px-2.5 py-1.5 text-xs text-[var(--status-warn)]">
          {t('quotaSuspectNotice')}
        </div>
      ) : null}

      {quota.error ? (
        <div className="rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-2.5 py-1.5 text-xs text-[var(--status-bad)] break-words">
          {t('quotaError', { error: quota.error })}
        </div>
      ) : null}
    </div>
  );
}
