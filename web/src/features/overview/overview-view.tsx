import { ArrowUpRight, Cpu, KeyRound, Radio, ShieldCheck, ShieldAlert } from 'lucide-react';
import { QuotaCompactSummary } from '../../components/quota-meter';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { EmptyState } from '../../components/ui/empty-state';
import { MetricStrip } from '../../components/ui/metric-strip';
import { Panel } from '../../components/ui/panel';
import { useConsole } from '../../context/console-context';
import { cn } from '../../lib/cn';
import {
  formatCompact,
  formatCompactTokens,
  formatDurationMs,
  formatNumber,
  formatPercent,
  formatTimestamp,
  getStatusTone,
} from '../../lib/format';
import { useI18n } from '../../lib/i18n';
import type { CredentialView } from '../../lib/types';

function resolveCredentialStatus(
  item: CredentialView,
  t: ReturnType<typeof useI18n>['t'],
): { tone: 'ok' | 'warn' | 'bad' | 'neutral'; label: string } {
  const health = item.health;
  const quota = item.quota;
  if (item.disabled || health?.state === 'disabled') {
    return { tone: 'neutral', label: t('stateDisabled') };
  }
  if (!item.has_key || health?.state === 'no_key') {
    return { tone: 'warn', label: t('stateNoKey') };
  }
  if (quota?.auto_disabled || health?.state === 'quota_paused') {
    return { tone: 'bad', label: t('stateQuotaPaused') };
  }
  if ((health?.cooldown_left_seconds ?? 0) > 0 || health?.state === 'cooling') {
    return {
      tone: 'warn',
      label: t('stateCooling', { n: health?.cooldown_left_seconds ?? 0 }),
    };
  }
  return { tone: 'ok', label: t('stateHealthy') };
}

function FactRow({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex items-center justify-between gap-3 py-2 text-xs">
      <span className="text-[var(--text-muted)]">{label}</span>
      <span
        className={cn(
          'text-right font-medium text-[var(--text-primary)]',
          mono && 'font-mono tabular-nums',
        )}
      >
        {value}
      </span>
    </div>
  );
}

export function OverviewView() {
  const { state, actions } = useConsole();
  const { locale, t } = useI18n();
  const data = state.data;
  if (!data) return null;

  const stats = data.stats;
  const creds = data.credentials ?? [];
  const models = data.models ?? [];
  const recent = data.recent ?? [];
  const hasRequests = (stats?.requests ?? 0) > 0;

  const healthyCount = creds.filter(
    (c) =>
      !c.disabled &&
      c.has_key &&
      (c.health?.cooldown_left_seconds ?? 0) <= 0 &&
      !c.quota?.auto_disabled,
  ).length;
  const degradedCount = creds.filter(
    (c) => (c.health?.cooldown_left_seconds ?? 0) > 0 || Boolean(c.quota?.auto_disabled),
  ).length;

  const pulseItems = recent.filter((r) => !r.probe).slice(0, 30).reverse();
  const maxDuration = pulseItems.reduce((acc, item) => Math.max(acc, item.duration_ms || 0), 1);

  const cacheRatePct =
    hasRequests && stats.cache_hit_rate !== undefined
      ? Math.max(0, Math.min(100, stats.cache_hit_rate * 100))
      : 0;

  const strategyText =
    data.routing_strategy === 'round-robin' ? t('strategyRoundRobin') : t('strategyPriority');

  const routeNote = data.configured
    ? data.active_label
      ? t('activeCredentialNote', { label: data.active_label, strategy: strategyText })
      : strategyText
    : t('setupRequiredNote');

  const ttfbSub =
    hasRequests && stats.p95_ttfb_ms
      ? `P95 ${formatDurationMs(stats.p95_ttfb_ms)}`
      : undefined;

  const durationSub =
    hasRequests && stats.p95_duration_ms
      ? `P95 ${formatDurationMs(stats.p95_duration_ms)}`
      : undefined;

  return (
    <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
      <div className="space-y-5 lg:col-span-8 min-w-0">
        <Panel.Root>
          <div className="flex flex-wrap items-start justify-between gap-4 border-b border-[var(--border-default)] px-5 py-4">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs font-medium text-[var(--text-muted)]">
                  {t('upstreamRoute')}
                </span>
                <Badge tone={data.ignore_proxy ? 'accent' : 'neutral'}>
                  {data.ignore_proxy ? t('transportDirect') : t('transportHostBridge')}
                </Badge>
                {data.transport?.http2_enabled ? (
                  <Badge tone="outline">HTTP/2</Badge>
                ) : null}
                {data.vibe_billing ? (
                  <Badge tone="accent">Vibe</Badge>
                ) : (
                  <Badge tone="outline">API</Badge>
                )}
              </div>
              <div
                translate="no"
                className="mt-1.5 font-mono text-sm sm:text-base font-semibold text-[var(--text-primary)] break-all"
              >
                {data.chat_endpoint || data.base_url}
              </div>
              <p className="mt-1 text-xs text-[var(--text-muted)] text-pretty">{routeNote}</p>
            </div>

            <div className="shrink-0">
              {data.configured && healthyCount > 0 ? (
                degradedCount > 0 ? (
                  <Badge tone="warn" dot>
                    <ShieldAlert className="size-3.5" aria-hidden="true" />
                    {t('statusDegraded')}
                  </Badge>
                ) : (
                  <Badge tone="ok" dot>
                    <ShieldCheck className="size-3.5" aria-hidden="true" />
                    {t('statusReady')}
                  </Badge>
                )
              ) : (
                <Badge tone="warn" dot>
                  <ShieldAlert className="size-3.5" aria-hidden="true" />
                  {t('statusSetup')}
                </Badge>
              )}
            </div>
          </div>

          <Panel.Body className="space-y-5">
            <MetricStrip.Root columns={6}>
              <MetricStrip.Item
                label={t('metricRequests')}
                value={formatNumber(stats?.requests ?? 0, locale)}
                subValue={
                  hasRequests && stats.errors > 0
                    ? `${formatNumber(stats.errors, locale)} err`
                    : undefined
                }
              />
              <MetricStrip.Item
                label={t('metricSuccess')}
                value={hasRequests ? formatPercent(stats.success_rate, locale, 1) : '—'}
                tone={
                  !hasRequests
                    ? 'default'
                    : (stats.success_rate ?? 0) >= 0.98
                      ? 'ok'
                      : (stats.success_rate ?? 0) >= 0.9
                        ? 'warn'
                        : 'bad'
                }
              />
              <MetricStrip.Item
                label={t('metricTtfb')}
                value={hasRequests ? formatDurationMs(stats.avg_ttfb_ms) : '—'}
                subValue={ttfbSub}
              />
              <MetricStrip.Item
                label={t('metricDuration')}
                value={hasRequests ? formatDurationMs(stats.avg_duration_ms) : '—'}
                subValue={durationSub}
              />
              <MetricStrip.Item
                label={t('metricSpeed')}
                value={
                  hasRequests && (stats.tokens_per_second ?? 0) > 0
                    ? `${stats.tokens_per_second!.toFixed(1)}`
                    : '—'
                }
                subValue={hasRequests && (stats.tokens_per_second ?? 0) > 0 ? 'tok/s' : undefined}
              />
              <MetricStrip.Item
                label={t('metricCache')}
                value={
                  hasRequests && stats.cache_hit_rate !== undefined
                    ? formatPercent(stats.cache_hit_rate, locale, 1)
                    : '—'
                }
              />
            </MetricStrip.Root>

            <div>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h3 className="text-xs font-semibold text-[var(--text-primary)]">
                  {t('requestPulse')}
                </h3>
                <span className="text-xs text-[var(--text-muted)]">
                  {t('requestPulseHint', { n: pulseItems.length })}
                </span>
              </div>

              {pulseItems.length > 0 ? (
                <div
                  className="mt-2.5 flex h-14 items-end gap-1 rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/50 px-2.5 py-2"
                  role="list"
                  aria-label={t('requestPulse')}
                >
                  {pulseItems.map((item, idx) => {
                    const tone = getStatusTone(item.status);
                    const ratio = Math.sqrt(Math.max(0, item.duration_ms || 0) / maxDuration);
                    const pctHeight = Math.max(16, Math.round(ratio * 100));
                    const barColor =
                      tone === 'ok'
                        ? 'bg-emerald-600/85 hover:bg-emerald-600 dark:bg-emerald-400/85 dark:hover:bg-emerald-400'
                        : tone === 'warn'
                          ? 'bg-amber-500/85 hover:bg-amber-500'
                          : 'bg-red-600/90 hover:bg-red-600 dark:bg-red-500';
                    const tooltip = `${formatTimestamp(item.time, locale, 'time')} · ${item.model} · HTTP ${item.status} · ${formatDurationMs(item.duration_ms)}`;
                    return (
                      <button
                        key={`${item.time}-${idx}`}
                        type="button"
                        onClick={() => actions.openLogInspector(item)}
                        title={tooltip}
                        aria-label={tooltip}
                        className="group relative flex h-full flex-1 min-w-[6px] items-end cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)] rounded-xs"
                      >
                        <span
                          className={cn('w-full rounded-t-[2px] transition-colors', barColor)}
                          style={{ height: `${pctHeight}%` }}
                        />
                      </button>
                    );
                  })}
                </div>
              ) : (
                <div className="mt-2.5 flex h-14 items-center rounded-lg border border-dashed border-[var(--border-default)] px-3.5 text-xs text-[var(--text-muted)]">
                  {t('requestPulseEmpty')}
                </div>
              )}
            </div>

            <div className="border-t border-[var(--border-default)] pt-4">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h3 className="text-xs font-semibold text-[var(--text-primary)]">
                  {t('tokenLedger')}
                </h3>
                {hasRequests ? (
                  <span className="font-mono text-xs font-semibold text-[var(--accent-text)] tabular-nums">
                    {formatPercent(stats.cache_hit_rate, locale, 1)} {t('metricCache')}
                  </span>
                ) : null}
              </div>

              {hasRequests ? (
                <div className="mt-2.5 space-y-3">
                  <div className="h-2 w-full overflow-hidden rounded-full border border-[var(--border-default)] bg-[var(--bg-subtle)]">
                    <div
                      className="h-full rounded-full bg-[var(--accent)]"
                      style={{ width: `${cacheRatePct.toFixed(1)}%` }}
                    />
                  </div>
                  <div className="grid grid-cols-3 gap-3">
                    <div>
                      <div className="text-xs text-[var(--text-muted)]">{t('tokenInput')}</div>
                      <div className="mt-0.5 font-mono text-sm font-semibold text-[var(--text-primary)] tabular-nums">
                        {formatCompact(stats.prompt_tokens, locale)}
                      </div>
                    </div>
                    <div>
                      <div className="text-xs text-[var(--text-muted)]">{t('tokenCached')}</div>
                      <div className="mt-0.5 font-mono text-sm font-semibold text-[var(--accent-text)] tabular-nums">
                        {formatCompact(stats.cached_tokens, locale)}
                      </div>
                    </div>
                    <div>
                      <div className="text-xs text-[var(--text-muted)]">{t('tokenOutput')}</div>
                      <div className="mt-0.5 font-mono text-sm font-semibold text-[var(--text-primary)] tabular-nums">
                        {formatCompact(stats.completion_tokens, locale)}
                      </div>
                    </div>
                  </div>
                </div>
              ) : (
                <p className="mt-2 text-xs text-[var(--text-muted)]">{t('tokenNoUsage')}</p>
              )}
            </div>

            {stats?.by_model && stats.by_model.length > 0 ? (
              <div className="border-t border-[var(--border-default)] pt-4">
                <h3 className="mb-2 text-xs font-semibold text-[var(--text-primary)]">
                  {t('topModels')}
                </h3>
                <div className="overflow-x-auto">
                  <table className="w-full border-collapse text-xs">
                    <thead>
                      <tr className="border-b border-[var(--border-default)] text-left text-[11px] text-[var(--text-muted)]">
                        <th className="py-1.5 pr-3 font-medium">{t('colModel')}</th>
                        <th className="py-1.5 px-2 text-right font-medium">{t('metricRequests')}</th>
                        <th className="py-1.5 px-2 text-right font-medium">{t('colTtfb')}</th>
                        <th className="py-1.5 pl-2 text-right font-medium">{t('colCacheRate')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--border-default)]">
                      {stats.by_model.slice(0, 5).map((row) => {
                        const rate =
                          row.prompt_tokens > 0 ? row.cached_tokens / row.prompt_tokens : null;
                        return (
                          <tr key={row.model}>
                            <td
                              translate="no"
                              className="py-2 pr-3 font-mono font-medium text-[var(--text-primary)] truncate max-w-[220px]"
                            >
                              {row.model}
                            </td>
                            <td className="py-2 px-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                              {formatNumber(row.requests, locale)}
                              {row.errors > 0 ? (
                                <span className="ml-1 text-[var(--status-bad)]">
                                  ({row.errors})
                                </span>
                              ) : null}
                            </td>
                            <td className="py-2 px-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                              {formatDurationMs(row.avg_ttfb_ms)}
                            </td>
                            <td className="py-2 pl-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                              {formatPercent(rate, locale, 1)}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              </div>
            ) : null}
          </Panel.Body>
        </Panel.Root>

        <Panel.Root>
          <Panel.Header>
            <div>
              <Panel.Title>{t('recentRequests')}</Panel.Title>
              <Panel.Description>{t('recentRequestsHint')}</Panel.Description>
            </div>
            <Button variant="secondary" size="sm" onClick={() => actions.setActiveTab('logs')}>
              {t('viewAllLogs')}
              <ArrowUpRight className="size-3.5" aria-hidden="true" />
            </Button>
          </Panel.Header>

          {recent.length > 0 ? (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--border-default)] bg-[var(--bg-subtle)]/50 text-left text-[11px] text-[var(--text-muted)]">
                    <th className="py-2.5 pl-5 pr-3 font-medium">{t('colTime')}</th>
                    <th className="py-2.5 px-3 font-medium">{t('colModel')}</th>
                    <th className="py-2.5 px-3 font-medium">{t('colStatus')}</th>
                    <th className="py-2.5 px-3 text-right font-medium">{t('colTtfb')}</th>
                    <th className="py-2.5 px-3 text-right font-medium">{t('colDuration')}</th>
                    <th className="py-2.5 pl-3 pr-5 text-right font-medium">{t('colTokens')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--border-default)]">
                  {recent.slice(0, 8).map((item, idx) => (
                    <tr
                      key={`${item.time}-${idx}`}
                      onClick={() => actions.openLogInspector(item)}
                      className="cursor-pointer transition-colors hover:bg-[var(--bg-subtle)]/70"
                    >
                      <td className="py-2.5 pl-5 pr-3 font-mono text-[var(--text-muted)] whitespace-nowrap tabular-nums">
                        {formatTimestamp(item.time, locale, 'short')}
                      </td>
                      <td
                        translate="no"
                        title={item.model}
                        className="py-2.5 px-3 font-mono font-medium text-[var(--text-primary)] max-w-[180px] truncate"
                      >
                        {item.model}
                      </td>
                      <td className="py-2.5 px-3 whitespace-nowrap">
                        <div className="flex items-center gap-1.5">
                          <Badge tone={getStatusTone(item.status)}>{item.status}</Badge>
                          {item.probe ? <Badge tone="outline">{t('probeTag')}</Badge> : null}
                          {item.affinity_dropped ? (
                            <Badge tone="warn">{t('escapedTag')}</Badge>
                          ) : null}
                          {item.affinity_epoch && item.affinity_epoch > 0 ? (
                            <Badge tone="accent">
                              {t('affinityEpochTag', { n: item.affinity_epoch })}
                            </Badge>
                          ) : null}
                        </div>
                      </td>
                      <td className="py-2.5 px-3 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                        {formatDurationMs(item.ttfb_ms)}
                      </td>
                      <td className="py-2.5 px-3 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                        {formatDurationMs(item.duration_ms)}
                      </td>
                      <td className="py-2.5 pl-3 pr-5 text-right font-mono tabular-nums text-[var(--text-muted)] whitespace-nowrap">
                        {formatCompactTokens(item.prompt_tokens, locale)} /{' '}
                        {formatCompactTokens(item.cached_tokens, locale)} /{' '}
                        {formatCompactTokens(item.completion_tokens, locale)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <Panel.Body>
              <EmptyState
                icon={<Radio className="size-5" />}
                title={t('noRequestsTitle')}
                description={t('noRequestsBody')}
                action={
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => actions.setActiveTab('models')}
                  >
                    <Cpu className="size-3.5" aria-hidden="true" />
                    {t('goToModels')}
                  </Button>
                }
              />
            </Panel.Body>
          )}
        </Panel.Root>
      </div>

      <div className="space-y-5 lg:col-span-4 min-w-0">
        <Panel.Root>
          <Panel.Header className="py-3.5">
            <div>
              <Panel.Title className="text-sm">{t('credentialPool')}</Panel.Title>
              <p className="mt-0.5 text-xs text-[var(--text-muted)] tabular-nums">
                {t('credentialsAvailable', { healthy: healthyCount, total: creds.length })}
              </p>
            </div>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => actions.setActiveTab('credentials')}
            >
              {t('manageCredentials')}
            </Button>
          </Panel.Header>

          <Panel.Body className="divide-y divide-[var(--border-default)] py-1">
            {creds.length > 0 ? (
              creds.map((item) => {
                const st = resolveCredentialStatus(item, t);
                const isActive = item.id === data.active;
                return (
                  <div key={item.id} className="py-3.5 first:pt-2 last:pb-2">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="truncate text-sm font-medium text-[var(--text-primary)]">
                            {item.label}
                          </span>
                          {isActive ? <Badge tone="accent">{t('activeBadge')}</Badge> : null}
                        </div>
                        <div className="mt-0.5 font-mono text-[11px] text-[var(--text-muted)] tabular-nums">
                          <span translate="no">{item.mask || t('stateNoKey')}</span> ·{' '}
                          {t('priorityLabel', { n: item.priority })}
                        </div>
                      </div>
                      <Badge tone={st.tone} dot>
                        {st.label}
                      </Badge>
                    </div>

                    <QuotaCompactSummary quota={item.quota} />

                    {item.health?.last_error ? (
                      <p
                        title={item.health.last_error}
                        className="mt-1.5 truncate text-[11px] text-[var(--status-bad)]"
                      >
                        {item.health.last_error}
                      </p>
                    ) : null}
                  </div>
                );
              })
            ) : (
              <div className="py-4">
                <EmptyState
                  icon={<KeyRound className="size-5" />}
                  title={t('noCredentialsTitle')}
                  description={t('noCredentialsBody')}
                  action={
                    <Button
                      variant="primary"
                      size="sm"
                      onClick={() => actions.setActiveTab('credentials')}
                    >
                      {t('addCredential')}
                    </Button>
                  }
                />
              </div>
            )}
          </Panel.Body>
        </Panel.Root>

        <Panel.Root>
          <Panel.Header className="py-3.5">
            <Panel.Title className="text-sm">{t('runtimeSnapshot')}</Panel.Title>
            <div className="flex items-center gap-1">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => actions.setActiveTab('diagnostics')}
              >
                {t('openDiagnostics')}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => actions.setActiveTab('settings')}
              >
                {t('openSettings')}
              </Button>
            </div>
          </Panel.Header>

          <Panel.Body className="divide-y divide-[var(--border-default)] py-2">
            <FactRow label={t('modelsTitle')} value={String(models.length)} mono />
            <FactRow label={t('fieldRoutingStrategy')} value={strategyText} />
            <FactRow
              label={t('fieldFailover')}
              value={
                data.failover
                  ? `${t('enabledText')} · ${data.cooldown_seconds}s`
                  : t('disabledText')
              }
              mono={data.failover}
            />
            <FactRow
              label={t('fieldFirstByte')}
              value={
                data.first_byte_seconds > 0
                  ? `${data.first_byte_seconds}s (retry ${data.first_byte_retries ?? 0})`
                  : t('disabledText')
              }
              mono
            />
            <FactRow
              label={t('diagAffinityRotation')}
              value={data.affinity_rotate_on_timeout ? t('enabledText') : t('disabledText')}
            />
            <FactRow
              label={t('fieldStreamIdle')}
              value={
                data.stream_idle_seconds > 0
                  ? `${data.stream_idle_seconds}s`
                  : t('disabledText')
              }
              mono
            />
            <FactRow
              label={t('fieldH2Ping')}
              value={
                (data.h2_ping_interval_seconds ?? 15) > 0
                  ? `${data.h2_ping_interval_seconds ?? 15}s`
                  : t('disabledText')
              }
              mono
            />
            <FactRow
              label={t('fieldIdleConn')}
              value={
                (data.idle_conn_timeout_seconds ?? 45) > 0
                  ? `${data.idle_conn_timeout_seconds ?? 45}s`
                  : t('disabledText')
              }
              mono
            />
            <FactRow
              label={t('fieldQuotaMonitoring')}
              value={
                data.quota_monitoring
                  ? `${t('enabledText')} · ${data.quota_refresh_seconds}s`
                  : t('disabledText')
              }
              mono={data.quota_monitoring}
            />
            <FactRow label={t('fieldLogRetention')} value={String(data.log_retention)} mono />
          </Panel.Body>
        </Panel.Root>
      </div>
    </div>
  );
}
