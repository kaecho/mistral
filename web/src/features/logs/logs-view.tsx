import { useCallback, useEffect, useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Download,
  FileText,
  RefreshCw,
  Search,
  Trash2,
} from 'lucide-react';
import { ConfirmDialog } from '../../components/ui/alert-dialog';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { EmptyState, Skeleton } from '../../components/ui/empty-state';
import { MetricStrip } from '../../components/ui/metric-strip';
import { Panel } from '../../components/ui/panel';
import { SwitchControl } from '../../components/ui/switch';
import { useConsole } from '../../context/console-context';
import { cn } from '../../lib/cn';
import {
  formatCompact,
  formatDurationMs,
  formatNumber,
  formatPercent,
  formatTimestamp,
  formatTokenCount,
  getStatusTone,
} from '../../lib/format';
import { useI18n } from '../../lib/i18n';
import type { LogsQuery, LogsResponse, LogStatusFilter, RequestLog } from '../../lib/types';

function csvEscape(value: unknown): string {
  const str = value === null || value === undefined ? '' : String(value);
  if (/[",\n\r]/.test(str)) {
    return `"${str.replace(/"/g, '""')}"`;
  }
  return str;
}

function downloadBlob(filename: string, content: string, mime: string): void {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

function exportLogsAsCsv(rows: RequestLog[]): string {
  const cols: Array<keyof RequestLog> = [
    'time',
    'model',
    'upstream',
    'credential',
    'status',
    'attempts',
    'ttfb_ms',
    'duration_ms',
    'prompt_tokens',
    'cached_tokens',
    'completion_tokens',
    'tokens_per_second',
    'cache_hit_rate',
    'billing',
    'stream',
    'probe',
    'transport',
    'protocol',
    'reused_conn',
    'affinity_dropped',
    'affinity_epoch',
    'upstream_request_id',
    'error',
  ];
  const header = cols.join(',');
  const lines = rows.map((row) => cols.map((c) => csvEscape(row[c])).join(','));
  return [header, ...lines].join('\n');
}

export function LogsView() {
  const { actions, meta } = useConsole();
  const { locale, t } = useI18n();

  const [statusFilter, setStatusFilter] = useState<LogStatusFilter>('all');
  const [modelFilter, setModelFilter] = useState('');
  const [credFilter, setCredFilter] = useState('');
  const [billingFilter, setBillingFilter] = useState<'' | 'vibe' | 'api'>('');
  const [includeProbes, setIncludeProbes] = useState(true);
  const [limit, setLimit] = useState(100);
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');

  const [response, setResponse] = useState<LogsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [showBreakdown, setShowBreakdown] = useState(false);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearing, setClearing] = useState(false);

  useEffect(() => {
    const id = window.setTimeout(() => {
      setDebouncedQuery(searchInput.trim());
    }, 240);
    return () => window.clearTimeout(id);
  }, [searchInput]);

  const fetchLogs = useCallback(async () => {
    setLoading(true);
    try {
      const q: LogsQuery = {
        limit,
        status_class: statusFilter,
        include_probes: includeProbes,
      };
      if (modelFilter) q.model = modelFilter;
      if (credFilter) q.credential = credFilter;
      if (billingFilter) q.billing = billingFilter;
      if (debouncedQuery) q.query = debouncedQuery;
      const res = await meta.client.getLogs(q);
      setResponse(res);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setLoading(false);
    }
  }, [
    actions,
    billingFilter,
    credFilter,
    debouncedQuery,
    includeProbes,
    limit,
    meta.client,
    modelFilter,
    statusFilter,
  ]);

  useEffect(() => {
    void fetchLogs();
  }, [fetchLogs]);

  const handleResetFilters = () => {
    setStatusFilter('all');
    setModelFilter('');
    setCredFilter('');
    setBillingFilter('');
    setIncludeProbes(true);
    setSearchInput('');
    setDebouncedQuery('');
  };

  const handleClearLogs = async () => {
    setClearing(true);
    try {
      const res = await meta.client.clearLogs();
      actions.notify(t('logsCleared', { n: res.cleared ?? 0 }), 'ok');
      setClearOpen(false);
      await Promise.all([fetchLogs(), actions.refreshState(true)]);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setClearing(false);
    }
  };

  const rows = response?.logs ?? [];
  const summary = response?.summary;
  const hasStats = (summary?.requests ?? 0) > 0;
  const statusCounts = summary?.status_counts;
  const availModels = response?.filters_available?.models ?? [];
  const availCreds = response?.filters_available?.credentials ?? [];

  const handleExportJson = () => {
    downloadBlob(
      `mistral-logs-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.json`,
      JSON.stringify(rows, null, 2),
      'application/json',
    );
  };

  const handleExportCsv = () => {
    downloadBlob(
      `mistral-logs-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.csv`,
      exportLogsAsCsv(rows),
      'text/csv;charset=utf-8',
    );
  };

  return (
    <div className="space-y-5">
      <Panel.Root>
        <Panel.Header>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <Panel.Title>{t('logsTitle')}</Panel.Title>
              {response ? (
                <Badge tone="neutral">
                  {t('logsMatched', {
                    matched: response.total_matched ?? rows.length,
                    stored: response.total_stored ?? rows.length,
                  })}
                </Badge>
              ) : null}
            </div>
            <Panel.Description>{t('logsDesc')}</Panel.Description>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              variant="secondary"
              size="sm"
              disabled={rows.length === 0}
              onClick={handleExportJson}
            >
              <Download className="size-3.5" aria-hidden="true" />
              {t('exportJson')}
            </Button>
            <Button
              variant="secondary"
              size="sm"
              disabled={rows.length === 0}
              onClick={handleExportCsv}
            >
              <Download className="size-3.5" aria-hidden="true" />
              {t('exportCsv')}
            </Button>
            <Button
              variant="secondary"
              size="sm"
              loading={loading}
              onClick={() => void fetchLogs()}
            >
              <RefreshCw className="size-3.5" aria-hidden="true" />
              {t('refresh')}
            </Button>
            <Button
              variant="danger"
              size="sm"
              disabled={(response?.total_stored ?? rows.length) === 0}
              onClick={() => setClearOpen(true)}
            >
              <Trash2 className="size-3.5" aria-hidden="true" />
              {t('clearLogs')}
            </Button>
          </div>
        </Panel.Header>

        <div className="border-b border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-5 py-3.5 space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[220px] flex-1">
              <Search
                className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-[var(--text-muted)]"
                aria-hidden="true"
              />
              <input
                type="search"
                aria-label={t('searchLogsPlaceholder')}
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder={t('searchLogsPlaceholder')}
                spellCheck={false}
                className="h-8 w-full rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] pl-8 pr-3 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
              />
            </div>

            <select
              aria-label={t('colStatus')}
              value={statusFilter}
              onChange={(e) => setStatusFilter(e.target.value as LogStatusFilter)}
              className="h-8 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <option value="all">{t('filterStatusAll')}</option>
              <option value="2xx">{t('filterStatus2xx')}</option>
              <option value="error">{t('filterStatusError')}</option>
              <option value="504">{t('filterStatus504')}</option>
              <option value="499">{t('filterStatus499')}</option>
              <option value="4xx">{t('filterStatus4xx')}</option>
              <option value="5xx">{t('filterStatus5xx')}</option>
            </select>

            <select
              aria-label={t('colModel')}
              value={modelFilter}
              onChange={(e) => setModelFilter(e.target.value)}
              className="h-8 max-w-[180px] rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <option value="">{t('filterModelAll')}</option>
              {availModels.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>

            <select
              aria-label={t('colCredential')}
              value={credFilter}
              onChange={(e) => setCredFilter(e.target.value)}
              className="h-8 max-w-[150px] rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <option value="">{t('filterCredAll')}</option>
              {availCreds.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>

            <select
              aria-label={t('fieldBilling')}
              value={billingFilter}
              onChange={(e) => setBillingFilter(e.target.value as '' | 'vibe' | 'api')}
              className="h-8 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <option value="">{t('filterBillingAll')}</option>
              <option value="vibe">{t('filterBillingVibe')}</option>
              <option value="api">{t('filterBillingApi')}</option>
            </select>

            <select
              aria-label="Limit"
              value={limit}
              onChange={(e) => setLimit(Number(e.target.value))}
              className="h-8 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              {[50, 100, 200, 500].map((n) => (
                <option key={n} value={n}>
                  {t('limitEntries', { n })}
                </option>
              ))}
            </select>

            <label className="inline-flex items-center gap-2 pl-1 text-xs text-[var(--text-secondary)] cursor-pointer select-none">
              <SwitchControl
                checked={includeProbes}
                onCheckedChange={setIncludeProbes}
                ariaLabel={t('includeProbes')}
              />
              <span>{t('includeProbes')}</span>
            </label>
          </div>
        </div>

        <Panel.Body className="space-y-4">
          {summary ? (
            <>
              <MetricStrip.Root columns={6}>
                <MetricStrip.Item
                  label={t('metricRequests')}
                  value={formatNumber(summary.requests, locale)}
                  subValue={
                    summary.errors > 0 ? `${formatNumber(summary.errors, locale)} err` : undefined
                  }
                />
                <MetricStrip.Item
                  label={t('metricSuccess')}
                  value={hasStats ? formatPercent(summary.success_rate, locale, 1) : '—'}
                  tone={
                    !hasStats
                      ? 'default'
                      : (summary.success_rate ?? 0) >= 0.98
                        ? 'ok'
                        : (summary.success_rate ?? 0) >= 0.9
                          ? 'warn'
                          : 'bad'
                  }
                />
                <MetricStrip.Item
                  label={t('metricTtfb')}
                  value={hasStats ? formatDurationMs(summary.avg_ttfb_ms) : '—'}
                  subValue={
                    summary.p95_ttfb_ms
                      ? `P50 ${formatDurationMs(summary.p50_ttfb_ms)} · P95 ${formatDurationMs(summary.p95_ttfb_ms)}`
                      : undefined
                  }
                />
                <MetricStrip.Item
                  label={t('metricDuration')}
                  value={hasStats ? formatDurationMs(summary.avg_duration_ms) : '—'}
                  subValue={
                    summary.p95_duration_ms
                      ? `P95 ${formatDurationMs(summary.p95_duration_ms)}`
                      : undefined
                  }
                />
                <MetricStrip.Item
                  label={t('metricCache')}
                  value={
                    hasStats && summary.cache_hit_rate !== undefined
                      ? formatPercent(summary.cache_hit_rate, locale, 1)
                      : '—'
                  }
                  subValue={
                    hasStats
                      ? `${formatCompact(summary.cached_tokens, locale)} / ${formatCompact(summary.prompt_tokens, locale)}`
                      : undefined
                  }
                />
                <MetricStrip.Item
                  label={t('metricSpeed')}
                  value={
                    hasStats && (summary.tokens_per_second ?? 0) > 0
                      ? `${summary.tokens_per_second!.toFixed(1)}`
                      : '—'
                  }
                  subValue={
                    hasStats && (summary.tokens_per_second ?? 0) > 0
                      ? `tok/s · out ${formatCompact(summary.completion_tokens, locale)}`
                      : undefined
                  }
                />
              </MetricStrip.Root>

              {statusCounts ? (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone="ok">2xx: {statusCounts['2xx'] ?? 0}</Badge>
                    {(statusCounts['4xx'] ?? 0) > 0 ? (
                      <Badge tone="bad">4xx: {statusCounts['4xx']}</Badge>
                    ) : null}
                    {(statusCounts['499'] ?? 0) > 0 ? (
                      <Badge tone="warn">499: {statusCounts['499']}</Badge>
                    ) : null}
                    {(statusCounts['504'] ?? 0) > 0 ? (
                      <Badge tone="bad">504: {statusCounts['504']}</Badge>
                    ) : null}
                    {(statusCounts['5xx'] ?? 0) > 0 ? (
                      <Badge tone="bad">5xx: {statusCounts['5xx']}</Badge>
                    ) : null}
                  </div>

                  {(summary.by_model?.length || summary.by_credential?.length) ? (
                    <button
                      type="button"
                      aria-expanded={showBreakdown}
                      onClick={() => setShowBreakdown((prev) => !prev)}
                      className="inline-flex items-center gap-1 text-xs font-medium text-[var(--text-secondary)] hover:text-[var(--text-primary)] cursor-pointer"
                    >
                      {showBreakdown ? (
                        <ChevronDown className="size-3.5" aria-hidden="true" />
                      ) : (
                        <ChevronRight className="size-3.5" aria-hidden="true" />
                      )}
                      <span>{t('breakdownToggle')}</span>
                    </button>
                  ) : null}
                </div>
              ) : null}

              {showBreakdown && (summary.by_model?.length || summary.by_credential?.length) ? (
                <div className="grid grid-cols-1 gap-4 lg:grid-cols-2 rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-3.5">
                  {summary.by_model && summary.by_model.length > 0 ? (
                    <div className="overflow-x-auto">
                      <table className="w-full border-collapse text-xs">
                        <thead>
                          <tr className="border-b border-[var(--border-default)] text-left text-[11px] text-[var(--text-muted)]">
                            <th className="pb-1.5 pr-2 font-medium">{t('colModel')}</th>
                            <th className="pb-1.5 px-2 text-right font-medium">
                              {t('metricRequests')}
                            </th>
                            <th className="pb-1.5 px-2 text-right font-medium">{t('colTtfb')}</th>
                            <th className="pb-1.5 pl-2 text-right font-medium">
                              {t('colCacheRate')}
                            </th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[var(--border-default)]">
                          {summary.by_model.map((m) => (
                            <tr key={m.model}>
                              <td
                                translate="no"
                                className="py-1.5 pr-2 font-mono text-[var(--text-primary)] truncate max-w-[180px]"
                              >
                                {m.model}
                              </td>
                              <td className="py-1.5 px-2 text-right font-mono tabular-nums">
                                {m.requests}
                                {m.errors > 0 ? (
                                  <span className="ml-1 text-[var(--status-bad)]">
                                    ({m.errors})
                                  </span>
                                ) : null}
                              </td>
                              <td className="py-1.5 px-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                                {formatDurationMs(m.avg_ttfb_ms)}
                              </td>
                              <td className="py-1.5 pl-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                                {formatPercent(
                                  m.prompt_tokens > 0 ? m.cached_tokens / m.prompt_tokens : null,
                                  locale,
                                  1,
                                )}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : null}

                  {summary.by_credential && summary.by_credential.length > 0 ? (
                    <div className="overflow-x-auto">
                      <table className="w-full border-collapse text-xs">
                        <thead>
                          <tr className="border-b border-[var(--border-default)] text-left text-[11px] text-[var(--text-muted)]">
                            <th className="pb-1.5 pr-2 font-medium">{t('colCredential')}</th>
                            <th className="pb-1.5 px-2 text-right font-medium">
                              {t('metricRequests')}
                            </th>
                            <th className="pb-1.5 pl-2 text-right font-medium">{t('colTtfb')}</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[var(--border-default)]">
                          {summary.by_credential.map((c) => (
                            <tr key={c.credential}>
                              <td className="py-1.5 pr-2 font-medium text-[var(--text-primary)]">
                                {c.credential || '—'}
                              </td>
                              <td className="py-1.5 px-2 text-right font-mono tabular-nums">
                                {c.requests}
                                {c.errors > 0 ? (
                                  <span className="ml-1 text-[var(--status-bad)]">
                                    ({c.errors})
                                  </span>
                                ) : null}
                              </td>
                              <td className="py-1.5 pl-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                                {formatDurationMs(c.avg_ttfb_ms)}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  ) : null}
                </div>
              ) : null}
            </>
          ) : null}
        </Panel.Body>

        {loading && !response ? (
          <Panel.Body className="space-y-2.5 pt-0">
            <Skeleton className="h-9 w-full" />
            <Skeleton className="h-9 w-full" />
            <Skeleton className="h-9 w-full" />
          </Panel.Body>
        ) : rows.length > 0 ? (
          <div className="overflow-x-auto border-t border-[var(--border-default)]">
            <table className="w-full border-collapse text-xs">
              <thead>
                <tr className="border-b border-[var(--border-default)] bg-[var(--bg-subtle)]/60 text-left text-[11px] text-[var(--text-muted)]">
                  <th className="py-2.5 pl-5 pr-2.5 font-medium whitespace-nowrap">
                    {t('colTime')}
                  </th>
                  <th className="py-2.5 px-2.5 font-medium">{t('colModel')}</th>
                  <th className="py-2.5 px-2.5 font-medium">{t('colCredential')}</th>
                  <th className="py-2.5 px-2.5 font-medium">{t('colStatus')}</th>
                  <th className="py-2.5 px-2 text-right font-medium">{t('colAttempts')}</th>
                  <th className="py-2.5 px-2.5 text-right font-medium">{t('colTtfb')}</th>
                  <th className="py-2.5 px-2.5 text-right font-medium">{t('colDuration')}</th>
                  <th className="py-2.5 px-2.5 text-right font-medium whitespace-nowrap">
                    {t('colTokens')}
                  </th>
                  <th className="py-2.5 px-2.5 text-right font-medium">{t('colCacheRate')}</th>
                  <th className="py-2.5 px-2.5 text-right font-medium">{t('colSpeed')}</th>
                  <th className="py-2.5 pl-2.5 pr-5 font-medium">{t('colError')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-default)]">
                {rows.map((item, idx) => {
                  const input = item.prompt_tokens ?? 0;
                  const cached = item.cached_tokens ?? 0;
                  const rate = input > 0 ? cached / input : null;
                  return (
                    <tr
                      key={`${item.time}-${idx}`}
                      onClick={() => actions.openLogInspector(item)}
                      className={cn(
                        'log-row-cv cursor-pointer transition-colors hover:bg-[var(--bg-subtle)]/70',
                        item.status >= 400 && 'bg-[var(--status-bad-bg)]/20',
                      )}
                    >
                      <td className="py-2.5 pl-5 pr-2.5 font-mono text-[var(--text-muted)] whitespace-nowrap tabular-nums">
                        {formatTimestamp(item.time, locale, 'time')}
                      </td>
                      <td
                        translate="no"
                        title={item.model}
                        className="py-2.5 px-2.5 font-mono font-medium text-[var(--text-primary)] max-w-[160px] truncate"
                      >
                        {item.model}
                      </td>
                      <td className="py-2.5 px-2.5 text-[var(--text-secondary)] whitespace-nowrap">
                        {item.credential || '—'}
                      </td>
                      <td className="py-2.5 px-2.5 whitespace-nowrap">
                        <div className="flex items-center gap-1">
                          <Badge tone={getStatusTone(item.status)}>{item.status}</Badge>
                          {item.billing === 'vibe' ? (
                            <Badge tone="accent">Vibe</Badge>
                          ) : null}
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
                      <td className="py-2.5 px-2 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                        {item.attempts || 1}
                      </td>
                      <td
                        className={cn(
                          'py-2.5 px-2.5 text-right font-mono tabular-nums whitespace-nowrap',
                          item.ttfb_ms >= 30_000
                            ? 'text-[var(--status-warn)] font-semibold'
                            : 'text-[var(--text-secondary)]',
                        )}
                      >
                        {formatDurationMs(item.ttfb_ms)}
                      </td>
                      <td className="py-2.5 px-2.5 text-right font-mono tabular-nums text-[var(--text-secondary)] whitespace-nowrap">
                        {formatDurationMs(item.duration_ms)}
                      </td>
                      <td className="py-2.5 px-2.5 text-right font-mono tabular-nums text-[var(--text-muted)] whitespace-nowrap">
                        {formatTokenCount(item.prompt_tokens, locale)} /{' '}
                        {formatTokenCount(item.cached_tokens, locale)} /{' '}
                        {formatTokenCount(item.completion_tokens, locale)}
                      </td>
                      <td className="py-2.5 px-2.5 text-right font-mono tabular-nums text-[var(--text-secondary)]">
                        {formatPercent(rate, locale, 1)}
                      </td>
                      <td className="py-2.5 px-2.5 text-right font-mono tabular-nums text-[var(--text-secondary)] whitespace-nowrap">
                        {item.tokens_per_second && item.tokens_per_second > 0
                          ? `${item.tokens_per_second.toFixed(1)}`
                          : '—'}
                      </td>
                      <td
                        title={item.error || undefined}
                        className="py-2.5 pl-2.5 pr-5 max-w-[200px] truncate text-[var(--status-bad)]"
                      >
                        {item.error || ''}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <Panel.Body className="pt-0">
            <EmptyState
              icon={<FileText className="size-5" />}
              title={t('noMatchingLogsTitle')}
              description={t('noMatchingLogsBody')}
              action={
                <Button variant="secondary" size="sm" onClick={handleResetFilters}>
                  {t('resetFilters')}
                </Button>
              }
            />
          </Panel.Body>
        )}
      </Panel.Root>

      <ConfirmDialog
        open={clearOpen}
        onOpenChange={setClearOpen}
        title={t('confirmClearLogsTitle')}
        description={t('confirmClearLogsDesc')}
        confirmLabel={t('clearLogs')}
        cancelLabel={t('cancel')}
        loading={clearing}
        onConfirm={handleClearLogs}
      />
    </div>
  );
}
