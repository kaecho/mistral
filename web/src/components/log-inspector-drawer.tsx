import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { useConsole } from '../context/console-context';
import {
  formatDurationMs,
  formatPercent,
  formatTimestamp,
  formatTokenCount,
  getStatusTone,
} from '../lib/format';
import { useI18n, type TranslationKey } from '../lib/i18n';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { DrawerSheet } from './ui/dialog';

function cacheSourceKey(source: string | undefined): TranslationKey {
  switch (source) {
    case 'client':
      return 'cacheKeyClient';
    case 'affinity':
      return 'cacheKeyAffinity';
    case 'root':
      return 'cacheKeyRoot';
    case 'instructions':
      return 'cacheKeyInstructions';
    case 'session':
      return 'cacheKeySession';
    case 'user':
      return 'cacheKeyUser';
    default:
      return 'cacheKeyNone';
  }
}

function DetailRow({
  label,
  value,
  mono = false,
  noTranslate = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
  noTranslate?: boolean;
}) {
  return (
    <div className="flex items-start justify-between gap-4 py-1.5 text-xs">
      <dt className="shrink-0 text-[var(--text-muted)]">{label}</dt>
      <dd
        translate={noTranslate ? 'no' : undefined}
        className={
          mono
            ? 'min-w-0 text-right font-mono text-[var(--text-primary)] tabular-nums break-all'
            : 'min-w-0 text-right font-medium text-[var(--text-primary)] break-words'
        }
      >
        {value}
      </dd>
    </div>
  );
}

export function LogInspectorDrawer() {
  const { state, actions } = useConsole();
  const { locale, t } = useI18n();
  const [copiedError, setCopiedError] = useState(false);

  const entry = state.selectedLog;
  const open = entry !== null;

  const handleCopyError = async () => {
    if (!entry?.error) return;
    try {
      await navigator.clipboard.writeText(entry.error);
      setCopiedError(true);
      window.setTimeout(() => setCopiedError(false), 1800);
    } catch {
      // clipboard unavailable
    }
  };

  const genMs =
    entry && entry.duration_ms > 0 && entry.ttfb_ms > 0 && entry.duration_ms > entry.ttfb_ms
      ? entry.duration_ms - entry.ttfb_ms
      : 0;

  const computedCacheRate =
    entry && entry.prompt_tokens && entry.prompt_tokens > 0
      ? (entry.cached_tokens ?? 0) / entry.prompt_tokens
      : entry?.cache_hit_rate;

  return (
    <DrawerSheet
      open={open}
      onOpenChange={(next) => {
        if (!next) actions.closeLogInspector();
      }}
      title={t('inspectorTitle')}
      description={entry ? formatTimestamp(entry.time, locale, 'full') : t('inspectorSubtitle')}
      closeLabel={t('close')}
    >
      {entry ? (
        <div className="space-y-5">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone={getStatusTone(entry.status)} dot>
              HTTP {entry.status}
            </Badge>
            {entry.stream ? <Badge tone="neutral">{t('streamTag')}</Badge> : null}
            {entry.probe ? <Badge tone="outline">{t('probeTag')}</Badge> : null}
            {entry.billing ? (
              <Badge tone={entry.billing === 'vibe' ? 'accent' : 'neutral'}>
                {entry.billing.toUpperCase()}
              </Badge>
            ) : null}
            {(entry.attempts ?? 1) > 1 ? (
              <Badge tone="warn">{t('retriedTag', { n: (entry.attempts ?? 1) - 1 })}</Badge>
            ) : null}
          </div>

          {entry.error ? (
            <section className="rounded-lg border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] p-3.5">
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-xs font-semibold text-[var(--status-bad)]">
                  {t('inspectorSectionError')}
                </h3>
                <Button variant="secondary" size="sm" onClick={() => void handleCopyError()}>
                  {copiedError ? (
                    <Check className="size-3.5" aria-hidden="true" />
                  ) : (
                    <Copy className="size-3.5" aria-hidden="true" />
                  )}
                  {copiedError ? t('copied') : t('copyError')}
                </Button>
              </div>
              <pre
                translate="no"
                className="mt-2 max-h-40 overflow-auto rounded-md border border-[var(--status-bad-border)] bg-[var(--bg-surface)] p-2.5 font-mono text-xs text-[var(--status-bad)] whitespace-pre-wrap break-all"
              >
                {entry.error}
              </pre>
            </section>
          ) : null}

          {entry.retry_reasons && entry.retry_reasons.length > 0 ? (
            <section className="rounded-lg border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)]/45 px-3.5 py-2.5">
              <div className="flex items-center justify-between gap-2">
                <h3 className="text-xs font-semibold text-[var(--text-primary)]">
                  {t('inspectorSectionRetries')}
                </h3>
                <Badge tone="warn">
                  {t('inspectorRetriesCount', { n: entry.retry_reasons.length })}
                </Badge>
              </div>
              <ol className="mt-2 space-y-1.5">
                {entry.retry_reasons.map((reason, idx) => {
                  const durMatch = /@(\d+)ms$/.exec(reason);
                  const durMs = durMatch ? Number(durMatch[1]) : null;
                  return (
                    <li
                      key={`${idx}-${reason}`}
                      className="flex items-center justify-between gap-3 rounded-md border border-[var(--status-warn-border)] bg-[var(--bg-surface)] px-2.5 py-1.5 text-xs"
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="shrink-0 rounded bg-[var(--status-warn-bg)] px-1.5 py-0.5 font-mono text-[10px] font-semibold text-[var(--status-warn)] tabular-nums">
                          #{idx + 1}
                        </span>
                        <span
                          translate="no"
                          className="min-w-0 font-mono text-[11px] text-[var(--text-primary)] break-all"
                        >
                          {reason}
                        </span>
                      </div>
                      {durMs !== null ? (
                        <span className="shrink-0 font-mono text-[11px] text-[var(--text-muted)] tabular-nums">
                          {formatDurationMs(durMs)}
                        </span>
                      ) : null}
                    </li>
                  );
                })}
              </ol>
            </section>
          ) : null}

          <section className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5">
            <h3 className="mb-1.5 text-xs font-semibold text-[var(--text-primary)]">
              {t('inspectorSectionSummary')}
            </h3>
            <dl className="divide-y divide-[var(--border-default)]">
              <DetailRow label={t('colModel')} value={entry.model || '—'} mono noTranslate />
              <DetailRow
                label={t('fieldUpstream')}
                value={entry.upstream || '—'}
                mono
                noTranslate
              />
              <DetailRow label={t('colCredential')} value={entry.credential || '—'} />
              <DetailRow label={t('colAttempts')} value={String(entry.attempts || 1)} mono />
              <DetailRow
                label={t('fieldBilling')}
                value={entry.billing === 'vibe' ? 'Vibe' : 'API'}
              />
              {entry.endpoint ? (
                <DetailRow label={t('fieldEndpoint')} value={entry.endpoint} mono noTranslate />
              ) : null}
            </dl>
          </section>

          <section className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5">
            <h3 className="mb-1.5 text-xs font-semibold text-[var(--text-primary)]">
              {t('inspectorSectionTiming')}
            </h3>
            <dl className="divide-y divide-[var(--border-default)]">
              <DetailRow label={t('fieldDialMs')} value={formatDurationMs(entry.dial_ms)} mono />
              <DetailRow
                label={t('fieldWroteMs')}
                value={formatDurationMs(entry.wrote_request_ms)}
                mono
              />
              <DetailRow label={t('fieldTtfbMs')} value={formatDurationMs(entry.ttfb_ms)} mono />
              <DetailRow label={t('fieldGenMs')} value={formatDurationMs(genMs)} mono />
              <DetailRow
                label={t('fieldTotalMs')}
                value={formatDurationMs(entry.duration_ms)}
                mono
              />
            </dl>
          </section>

          <section className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5">
            <h3 className="mb-1.5 text-xs font-semibold text-[var(--text-primary)]">
              {t('inspectorSectionNetwork')}
            </h3>
            <dl className="divide-y divide-[var(--border-default)]">
              <DetailRow
                label={t('fieldTransport')}
                value={
                  entry.transport === 'direct'
                    ? t('transportDirect')
                    : entry.transport === 'host_bridge'
                      ? t('transportHostBridge')
                      : entry.transport || '—'
                }
              />
              <DetailRow
                label={t('fieldProtocol')}
                value={entry.protocol || '—'}
                mono
                noTranslate
              />
              <DetailRow
                label={t('fieldReusedConn')}
                value={
                  entry.reused_conn === undefined
                    ? '—'
                    : entry.reused_conn
                      ? t('yes')
                      : t('no')
                }
              />
              {entry.conn_idle_ms !== undefined && entry.conn_idle_ms > 0 ? (
                <DetailRow
                  label={t('fieldConnIdle')}
                  value={formatDurationMs(entry.conn_idle_ms)}
                  mono
                />
              ) : null}
              <DetailRow
                label={t('fieldRemoteAddr')}
                value={entry.remote_addr || '—'}
                mono
                noTranslate
              />
              <DetailRow
                label={t('fieldRequestId')}
                value={entry.upstream_request_id || '—'}
                mono
                noTranslate
              />
            </dl>
          </section>

          {(entry.prompt_tokens ?? 0) > 0 || (entry.completion_tokens ?? 0) > 0 ? (
            <section className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5">
              <h3 className="mb-1.5 text-xs font-semibold text-[var(--text-primary)]">
                {t('inspectorSectionTokens')}
              </h3>
              <dl className="divide-y divide-[var(--border-default)]">
                <DetailRow
                  label={t('tokenInput')}
                  value={formatTokenCount(entry.prompt_tokens, locale)}
                  mono
                />
                <DetailRow
                  label={t('tokenCached')}
                  value={formatTokenCount(entry.cached_tokens, locale)}
                  mono
                />
                <DetailRow
                  label={t('colCacheRate')}
                  value={formatPercent(computedCacheRate, locale, 1)}
                  mono
                />
                <DetailRow
                  label={t('tokenOutput')}
                  value={formatTokenCount(entry.completion_tokens, locale)}
                  mono
                />
                {entry.reasoning_tokens ? (
                  <DetailRow
                    label={t('fieldReasoningTokens')}
                    value={formatTokenCount(entry.reasoning_tokens, locale)}
                    mono
                  />
                ) : null}
                <DetailRow
                  label={t('colSpeed')}
                  value={
                    entry.tokens_per_second && entry.tokens_per_second > 0
                      ? `${entry.tokens_per_second.toFixed(1)} tok/s`
                      : '—'
                  }
                  mono
                />
              </dl>
            </section>
          ) : null}

          <section className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-3.5 py-2.5">
            <h3 className="mb-1.5 text-xs font-semibold text-[var(--text-primary)]">
              {t('inspectorSectionCache')}
            </h3>
            <dl className="divide-y divide-[var(--border-default)]">
              <DetailRow
                label={t('fieldCacheKey')}
                value={
                  entry.cache_key
                    ? `${entry.cache_key} (${t(cacheSourceKey(entry.cache_key_source))})`
                    : '—'
                }
                mono
              />
              <DetailRow
                label={t('fieldCacheAffinity')}
                value={
                  entry.cache_affinity
                    ? `${entry.cache_affinity} (${t(cacheSourceKey(entry.cache_affinity_source))})`
                    : '—'
                }
                mono
              />
              <DetailRow
                label={t('fieldPrefixHash')}
                value={entry.prefix_hash || '—'}
                mono
                noTranslate
              />
            </dl>
          </section>
        </div>
      ) : null}
    </DrawerSheet>
  );
}
