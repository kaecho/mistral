import { useCallback, useEffect, useMemo, useState } from 'react';
import { Activity, Radar, RefreshCw, RotateCcw } from 'lucide-react';
import { ConfirmDialog } from '../../components/ui/alert-dialog';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { EmptyState } from '../../components/ui/empty-state';
import { Panel } from '../../components/ui/panel';
import { useConsole } from '../../context/console-context';
import { cn } from '../../lib/cn';
import { formatDurationMs, formatNumber, formatTimestamp } from '../../lib/format';
import { useI18n, type TranslationKey } from '../../lib/i18n';
import type { EndpointProbe, TransportDiagnostics } from '../../lib/types';

function probeTargetName(target: string, t: ReturnType<typeof useI18n>['t']): string {
  switch (target) {
    case 'models':
      return t('probeTargetModels');
    case 'billing':
      return t('probeTargetBilling');
    case 'console':
      return t('probeTargetConsole');
    default:
      return target;
  }
}

export function DiagnosticsView() {
  const { state, actions, meta } = useConsole();
  const { locale, t } = useI18n();
  const data = state.data;

  const [transport, setTransport] = useState<TransportDiagnostics | null>(
    () => data?.transport ?? null,
  );
  const [probes, setProbes] = useState<EndpointProbe[]>([]);
  const [loading, setLoading] = useState(false);
  const [probing, setProbing] = useState(false);
  const [resetConfirmOpen, setResetConfirmOpen] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [selectedCredId, setSelectedCredId] = useState('');

  const credsWithKey = useMemo(
    () => (data?.credentials ?? []).filter((c) => c.has_key),
    [data?.credentials],
  );
  const effectiveCredId = useMemo(() => {
    if (selectedCredId && credsWithKey.some((c) => c.id === selectedCredId)) {
      return selectedCredId;
    }
    return credsWithKey[0]?.id ?? '';
  }, [credsWithKey, selectedCredId]);

  const loadDiagnostics = useCallback(async () => {
    setLoading(true);
    try {
      const res = await meta.client.getDiagnostics({ probe: false });
      setTransport(res.transport);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setLoading(false);
    }
  }, [actions, meta.client]);

  useEffect(() => {
    void loadDiagnostics();
  }, [loadDiagnostics]);

  const handleRunProbe = async () => {
    setProbing(true);
    try {
      const res = await meta.client.getDiagnostics({
        probe: true,
        credential_id: effectiveCredId || undefined,
      });
      setTransport(res.transport);
      setProbes(res.probes ?? []);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setProbing(false);
    }
  };

  const handleResetPool = async () => {
    setResetting(true);
    try {
      const res = await meta.client.resetTransport();
      setTransport(res.transport);
      actions.notify(t('transportPoolReset'), 'ok');
      setResetConfirmOpen(false);
      void actions.refreshState(true);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setResetting(false);
    }
  };

  const diag = transport ?? data?.transport;
  const counters = diag?.counters;

  type CounterSpec = {
    key: TranslationKey;
    value: number;
    tone?: 'default' | 'warn' | 'bad';
  };

  const trafficCounters: CounterSpec[] = counters
    ? [
        { key: 'counterRequestsTotal', value: counters.requests_total },
        { key: 'counterDirectStreams', value: counters.direct_streams_opened },
        { key: 'counterUpstreamRetries', value: counters.upstream_retries },
        { key: 'counterFailovers', value: counters.failovers },
      ]
    : [];

  const timeoutCounters: CounterSpec[] = counters
    ? [
        {
          key: 'counterFirstByteTimeouts',
          value: counters.first_byte_timeouts,
          tone: counters.first_byte_timeouts > 0 ? 'bad' : 'default',
        },
        {
          key: 'counterReusedTimeouts',
          value: counters.reused_conn_timeouts,
          tone: counters.reused_conn_timeouts > 0 ? 'bad' : 'default',
        },
        {
          key: 'counterFreshTimeouts',
          value: counters.fresh_conn_timeouts,
          tone: counters.fresh_conn_timeouts > 0 ? 'warn' : 'default',
        },
        {
          key: 'counterIdleCutoffs',
          value: counters.idle_cutoffs,
          tone: counters.idle_cutoffs > 0 ? 'warn' : 'default',
        },
        {
          key: 'counterDownstreamCancels',
          value: counters.downstream_cancels,
          tone: counters.downstream_cancels > 0 ? 'warn' : 'default',
        },
      ]
    : [];

  const poolCounters: CounterSpec[] = counters
    ? [
        {
          key: 'counterH2Errors',
          value: counters.h2_errors,
          tone: counters.h2_errors > 0 ? 'bad' : 'default',
        },
        {
          key: 'counterH2PingFailures',
          value: counters.h2_ping_failures,
          tone: counters.h2_ping_failures > 0 ? 'warn' : 'default',
        },
        { key: 'counterAffinityEscapes', value: counters.affinity_escapes },
        {
          key: 'counterAffinityRotations',
          value: counters.affinity_rotations ?? 0,
          tone: (counters.affinity_rotations ?? 0) > 0 ? 'warn' : 'default',
        },
        { key: 'counterPoolResets', value: counters.pool_resets },
      ]
    : [];

  return (
    <div className="space-y-5">
      <Panel.Root>
        <Panel.Header>
          <div>
            <Panel.Title>{t('diagTitle')}</Panel.Title>
            <Panel.Description>{t('diagDesc')}</Panel.Description>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              loading={loading}
              onClick={() => void loadDiagnostics()}
            >
              <RefreshCw className="size-3.5" aria-hidden="true" />
              {t('refresh')}
            </Button>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => setResetConfirmOpen(true)}
            >
              <RotateCcw className="size-3.5" aria-hidden="true" />
              {t('resetTransportPool')}
            </Button>
          </div>
        </Panel.Header>

        {diag ? (
          <Panel.Body className="space-y-6">
            <div>
              <h3 className="mb-3 text-xs font-semibold text-[var(--text-primary)]">
                {t('diagTopology')}
              </h3>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                <div className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-3.5">
                  <div className="text-xs text-[var(--text-muted)]">{t('fieldTransport')}</div>
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                    <Badge tone={diag.ignore_proxy ? 'accent' : 'neutral'}>
                      {diag.mode === 'direct'
                        ? t('transportDirect')
                        : t('transportHostBridge')}
                    </Badge>
                    <Badge tone={diag.http2_enabled ? 'ok' : 'neutral'}>
                      {diag.http2_enabled ? 'HTTP/2' : 'HTTP/1.1'}
                    </Badge>
                  </div>
                  <div
                    translate="no"
                    className="mt-2 truncate font-mono text-[11px] text-[var(--text-muted)]"
                    title={diag.chat_endpoint}
                  >
                    {diag.chat_endpoint}
                  </div>
                </div>

                <div className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-3.5 space-y-1.5 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('fieldFirstByte')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {diag.first_byte_seconds > 0 ? `${diag.first_byte_seconds}s` : t('disabledText')}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('fieldFirstByteRetries')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {diag.first_byte_retries ?? 0}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('diagAffinityRotation')}</span>
                    <Badge tone={diag.affinity_rotate_on_timeout ? 'accent' : 'neutral'}>
                      {diag.affinity_rotate_on_timeout ? t('enabledText') : t('disabledText')}
                    </Badge>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('fieldStreamIdle')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {diag.stream_idle_seconds > 0 ? `${diag.stream_idle_seconds}s` : t('disabledText')}
                    </span>
                  </div>
                </div>

                <div className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-3.5 space-y-1.5 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('fieldH2Ping')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {diag.h2_ping_interval_seconds > 0
                        ? `${diag.h2_ping_interval_seconds}s / ${diag.h2_ping_timeout_seconds}s`
                        : t('disabledText')}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('fieldIdleConn')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {diag.idle_conn_timeout_seconds > 0
                        ? `${diag.idle_conn_timeout_seconds}s`
                        : t('disabledText')}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('diagActiveRotatedSessions')}</span>
                    <span className="font-mono font-medium tabular-nums">
                      {formatNumber(diag.active_affinity_rotations ?? 0, locale)}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--text-muted)]">{t('diagContextDone')}</span>
                    <Badge tone={diag.host_context_done_supported ? 'ok' : 'warn'}>
                      {diag.host_context_done_supported
                        ? `${t('diagSupported')} (v${diag.schema_version})`
                        : `${t('diagUnsupported')} (v${diag.schema_version})`}
                    </Badge>
                  </div>
                </div>
              </div>
            </div>

            {diag.last_error || diag.last_pool_reset_at ? (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {diag.last_pool_reset_at ? (
                  <div className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5 text-xs">
                    <span className="text-[var(--text-muted)]">{t('diagLastPoolReset')}: </span>
                    <span className="font-mono text-[var(--text-primary)] tabular-nums">
                      {formatTimestamp(diag.last_pool_reset_at, locale, 'full')}
                    </span>
                  </div>
                ) : null}
                {diag.last_error ? (
                  <div className="rounded-lg border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-3.5 py-2.5 text-xs text-[var(--status-bad)]">
                    <div className="flex items-center justify-between gap-2 font-medium">
                      <span>{t('diagLastError')}</span>
                      {diag.last_error_at ? (
                        <span className="font-mono text-[11px] tabular-nums">
                          {formatTimestamp(diag.last_error_at, locale, 'time')}
                        </span>
                      ) : null}
                    </div>
                    <p className="mt-1 font-mono text-[11px] break-words">{diag.last_error}</p>
                  </div>
                ) : null}
              </div>
            ) : null}

            <div className="space-y-3">
              <h3 className="text-xs font-semibold text-[var(--text-primary)]">
                {t('diagCounters')}
              </h3>

              {[
                { items: trafficCounters, cols: 'grid-cols-2 sm:grid-cols-4' },
                { items: timeoutCounters, cols: 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-5' },
                { items: poolCounters, cols: 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-5' },
              ].map((band, bIdx) => (
                <div
                  key={bIdx}
                  className={cn(
                    'grid gap-px overflow-hidden rounded-lg border border-[var(--border-default)] bg-[var(--border-default)]',
                    band.cols,
                  )}
                >
                  {band.items.map((item) => (
                    <div
                      key={item.key}
                      className="min-w-0 bg-[var(--bg-surface)] px-3.5 py-3"
                    >
                      <div className="truncate text-xs text-[var(--text-muted)]">
                        {t(item.key)}
                      </div>
                      <div
                        className={cn(
                          'mt-1 font-mono text-lg font-semibold tabular-nums',
                          item.tone === 'bad'
                            ? 'text-[var(--status-bad)]'
                            : item.tone === 'warn'
                              ? 'text-[var(--status-warn)]'
                              : 'text-[var(--text-primary)]',
                        )}
                      >
                        {formatNumber(item.value, locale)}
                      </div>
                    </div>
                  ))}
                </div>
              ))}
            </div>
          </Panel.Body>
        ) : (
          <Panel.Body>
            <EmptyState
              icon={<Activity className="size-5" />}
              title={t('diagTitle')}
              description={t('loadingConsole')}
            />
          </Panel.Body>
        )}
      </Panel.Root>

      <Panel.Root>
        <Panel.Header>
          <div>
            <Panel.Title>{t('diagProbesTitle')}</Panel.Title>
            <Panel.Description>{t('diagProbesEmpty')}</Panel.Description>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <select
              aria-label={t('selectCredential')}
              value={effectiveCredId}
              onChange={(e) => setSelectedCredId(e.target.value)}
              disabled={credsWithKey.length === 0}
              className="h-8 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              {credsWithKey.length === 0 ? (
                <option value="">{t('noCredentialOption')}</option>
              ) : (
                credsWithKey.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.label}
                  </option>
                ))
              )}
            </select>

            <Button
              variant="primary"
              size="sm"
              loading={probing}
              disabled={!effectiveCredId}
              onClick={() => void handleRunProbe()}
            >
              <Radar className="size-3.5" aria-hidden="true" />
              {probing ? t('probingEndpoints') : t('runConnectivityProbe')}
            </Button>
          </div>
        </Panel.Header>

        <Panel.Body>
          {probes.length > 0 ? (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              {probes.map((probe) => (
                <div
                  key={probe.target}
                  className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-4 space-y-2"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-[var(--text-primary)]">
                      {probeTargetName(probe.target, t)}
                    </span>
                    {probe.skipped ? (
                      <Badge tone="neutral">{t('probeSkipped')}</Badge>
                    ) : (
                      <Badge tone={probe.ok ? 'ok' : 'bad'} dot>
                        {probe.status > 0 ? `HTTP ${probe.status}` : t('testFailed')}
                      </Badge>
                    )}
                  </div>

                  <div
                    translate="no"
                    title={probe.url}
                    className="truncate font-mono text-[11px] text-[var(--text-muted)]"
                  >
                    {probe.url || '—'}
                  </div>

                  <div className="flex items-center justify-between gap-2 text-xs text-[var(--text-secondary)]">
                    <span className="font-mono tabular-nums">
                      {formatDurationMs(probe.duration_ms)}
                    </span>
                    {probe.protocol ? (
                      <Badge tone="outline">{probe.protocol}</Badge>
                    ) : null}
                  </div>

                  {probe.error ? (
                    <p className="rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-2.5 py-1.5 font-mono text-[11px] text-[var(--status-bad)] break-words">
                      {probe.error}
                    </p>
                  ) : null}
                </div>
              ))}
            </div>
          ) : (
            <EmptyState
              icon={<Radar className="size-5" />}
              title={t('diagProbesTitle')}
              description={t('diagProbesEmpty')}
              action={
                <Button
                  variant="secondary"
                  size="sm"
                  loading={probing}
                  disabled={!effectiveCredId}
                  onClick={() => void handleRunProbe()}
                >
                  <Radar className="size-3.5" aria-hidden="true" />
                  {t('runConnectivityProbe')}
                </Button>
              }
            />
          )}
        </Panel.Body>
      </Panel.Root>

      <ConfirmDialog
        open={resetConfirmOpen}
        onOpenChange={setResetConfirmOpen}
        title={t('confirmResetPoolTitle')}
        description={t('confirmResetPoolDesc')}
        confirmLabel={t('resetTransportPool')}
        cancelLabel={t('cancel')}
        destructive={false}
        loading={resetting}
        onConfirm={handleResetPool}
      />
    </div>
  );
}
