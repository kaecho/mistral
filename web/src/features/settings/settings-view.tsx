import { useEffect, useMemo, useState, type FormEvent } from 'react';
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  Copy,
  Download,
  FileCode2,
  Save,
  Undo2,
} from 'lucide-react';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { ModalDialog } from '../../components/ui/dialog';
import { Panel } from '../../components/ui/panel';
import { SwitchControl } from '../../components/ui/switch';
import { useConsole } from '../../context/console-context';
import { useI18n } from '../../lib/i18n';
import type {
  EndpointMode,
  ExportConfigResponse,
  PublicState,
  RoutingStrategy,
  SettingsUpdatePayload,
  ValidateConfigResponse,
} from '../../lib/types';

interface FormDraft {
  base_url: string;
  console_url: string;
  endpoint: EndpointMode;
  routing_strategy: RoutingStrategy;
  log_retention: number;
  stream_idle_seconds: number;
  first_byte_seconds: number;
  first_byte_retries: number;
  affinity_rotate_on_timeout: boolean;
  h2_ping_interval_seconds: number;
  idle_conn_timeout_seconds: number;
  failover: boolean;
  ignore_proxy: boolean;
  cooldown_seconds: number;
  quota_monitoring: boolean;
  quota_refresh_seconds: number;
  vibe_billing: boolean;
}

function stateToDraft(data: PublicState): FormDraft {
  return {
    base_url: data.base_url || '',
    console_url: data.console_url ?? '',
    endpoint: data.endpoint || 'auto',
    routing_strategy: data.routing_strategy || 'priority',
    log_retention: data.log_retention ?? 200,
    stream_idle_seconds: data.stream_idle_seconds ?? 300,
    first_byte_seconds: data.first_byte_seconds ?? 300,
    first_byte_retries: data.first_byte_retries ?? 0,
    affinity_rotate_on_timeout: Boolean(data.affinity_rotate_on_timeout),
    h2_ping_interval_seconds: data.h2_ping_interval_seconds ?? 15,
    idle_conn_timeout_seconds: data.idle_conn_timeout_seconds ?? 45,
    failover: Boolean(data.failover),
    ignore_proxy: Boolean(data.ignore_proxy),
    cooldown_seconds: data.cooldown_seconds ?? 60,
    quota_monitoring: Boolean(data.quota_monitoring),
    quota_refresh_seconds: data.quota_refresh_seconds ?? 60,
    vibe_billing: Boolean(data.vibe_billing),
  };
}

function draftsEqual(a: FormDraft, b: FormDraft): boolean {
  return (Object.keys(a) as Array<keyof FormDraft>).every((k) => a[k] === b[k]);
}

function draftToPayload(draft: FormDraft): SettingsUpdatePayload {
  return {
    base_url: draft.base_url.trim(),
    console_url: draft.console_url.trim(),
    endpoint: draft.endpoint,
    routing_strategy: draft.routing_strategy,
    log_retention: Number(draft.log_retention),
    stream_idle_seconds: Number(draft.stream_idle_seconds),
    first_byte_seconds: Number(draft.first_byte_seconds),
    first_byte_retries: Number(draft.first_byte_retries),
    affinity_rotate_on_timeout: draft.affinity_rotate_on_timeout,
    h2_ping_interval_seconds: Number(draft.h2_ping_interval_seconds),
    idle_conn_timeout_seconds: Number(draft.idle_conn_timeout_seconds),
    failover: draft.failover,
    ignore_proxy: draft.ignore_proxy,
    cooldown_seconds: Number(draft.cooldown_seconds),
    quota_monitoring: draft.quota_monitoring,
    quota_refresh_seconds: Number(draft.quota_refresh_seconds),
    vibe_billing: draft.vibe_billing,
  };
}

export function SettingsView() {
  const { state, actions, meta } = useConsole();
  const { t } = useI18n();
  const data = state.data;

  const baseline = useMemo(() => (data ? stateToDraft(data) : null), [data]);
  const [draft, setDraft] = useState<FormDraft | null>(() => (data ? stateToDraft(data) : null));
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [validation, setValidation] = useState<ValidateConfigResponse | null>(null);
  const [exportModal, setExportModal] = useState<ExportConfigResponse | null>(null);
  const [exporting, setExporting] = useState(false);
  const [copiedExport, setCopiedExport] = useState(false);

  const isDirty = Boolean(baseline && draft && !draftsEqual(baseline, draft));

  useEffect(() => {
    if (baseline && !isDirty) {
      setDraft(baseline);
    }
  }, [baseline, isDirty]);

  useEffect(() => {
    actions.pausePolling(isDirty || exportModal !== null);
    return () => actions.pausePolling(false);
  }, [actions, exportModal, isDirty]);

  useEffect(() => {
    if (!isDirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [isDirty]);

  if (!data || !draft || !baseline) return null;

  const updateField = <K extends keyof FormDraft>(key: K, value: FormDraft[K]) => {
    setDraft((prev) => (prev ? { ...prev, [key]: value } : prev));
    setValidation(null);
  };

  const handleValidate = async () => {
    setValidating(true);
    try {
      const res = await meta.client.validateConfig(draftToPayload(draft));
      setValidation(res);
      if (res.valid) {
        actions.notify(t('configValidMsg'), 'ok');
      }
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setValidating(false);
    }
  };

  const handleSave = async (event: FormEvent) => {
    event.preventDefault();
    setSaving(true);
    setValidation(null);
    try {
      const next = await meta.client.putSettings(draftToPayload(draft));
      actions.applyState(next);
      setDraft(stateToDraft(next));
      actions.notify(t('settingsSaved'), 'ok');
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setValidation({ ok: false, valid: false, errors: [message], warnings: [] });
      actions.notify(message, 'bad');
    } finally {
      setSaving(false);
    }
  };

  const handleExport = async (format: 'yaml' | 'json') => {
    setExporting(true);
    try {
      const res = await meta.client.exportConfig(format);
      setExportModal(res);
      setCopiedExport(false);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setExporting(false);
    }
  };

  const handleCopyExport = async () => {
    if (!exportModal?.content) return;
    try {
      await navigator.clipboard.writeText(exportModal.content);
      setCopiedExport(true);
      window.setTimeout(() => setCopiedExport(false), 1800);
    } catch {
      // clipboard unavailable
    }
  };

  const handleDownloadExport = () => {
    if (!exportModal) return;
    const ext = exportModal.format === 'json' ? 'json' : 'yaml';
    const blob = new Blob([exportModal.content], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `mistral-config-redacted.${ext}`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  };

  return (
    <form onSubmit={(e) => void handleSave(e)} className="space-y-5">
      <Panel.Root>
        <Panel.Header>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <Panel.Title>{t('settingsTitle')}</Panel.Title>
              {isDirty ? <Badge tone="warn">{t('unsavedBanner')}</Badge> : null}
            </div>
            <Panel.Description>{t('settingsDesc')}</Panel.Description>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="secondary"
              size="sm"
              loading={validating}
              onClick={() => void handleValidate()}
            >
              <CheckCircle2 className="size-3.5" aria-hidden="true" />
              {validating ? t('validatingConfig') : t('validateConfig')}
            </Button>
            {isDirty ? (
              <Button
                variant="secondary"
                size="sm"
                disabled={saving}
                onClick={() => {
                  setDraft(baseline);
                  setValidation(null);
                }}
              >
                <Undo2 className="size-3.5" aria-hidden="true" />
                {t('discardChanges')}
              </Button>
            ) : null}
            <Button variant="primary" size="sm" type="submit" loading={saving}>
              <Save className="size-3.5" aria-hidden="true" />
              {saving ? t('savingSettings') : t('saveSettings')}
            </Button>
          </div>
        </Panel.Header>

        {validation ? (
          <div className="border-b border-[var(--border-default)] px-5 py-3.5 space-y-2">
            {validation.errors.length > 0 ? (
              <div
                role="alert"
                className="rounded-lg border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] p-3 text-xs text-[var(--status-bad)]"
              >
                <div className="font-semibold">{t('validationErrors')}</div>
                <ul className="mt-1 list-disc pl-4 space-y-0.5">
                  {validation.errors.map((e, i) => (
                    <li key={i}>{e}</li>
                  ))}
                </ul>
              </div>
            ) : null}
            {validation.warnings.length > 0 ? (
              <div className="rounded-lg border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] p-3 text-xs text-[var(--status-warn)]">
                <div className="font-semibold">{t('validationWarnings')}</div>
                <ul className="mt-1 list-disc pl-4 space-y-0.5">
                  {validation.warnings.map((w, i) => (
                    <li key={i}>{w}</li>
                  ))}
                </ul>
              </div>
            ) : null}
          </div>
        ) : null}

        <Panel.Body className="space-y-8">
          <fieldset className="space-y-4">
            <legend className="text-sm font-semibold text-[var(--text-primary)]">
              {t('sectionRouting')}
            </legend>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="space-y-1 md:col-span-2">
                <label
                  htmlFor="set-base-url"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('fieldBaseUrl')}
                </label>
                <input
                  id="set-base-url"
                  type="url"
                  spellCheck={false}
                  autoComplete="off"
                  value={draft.base_url}
                  onChange={(e) => updateField('base_url', e.target.value)}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                />
                <p className="text-xs text-[var(--text-muted)]">{t('fieldBaseUrlHint')}</p>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="set-endpoint"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('fieldEndpointMode')}
                </label>
                <select
                  id="set-endpoint"
                  value={draft.endpoint}
                  onChange={(e) => updateField('endpoint', e.target.value as EndpointMode)}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                >
                  <option value="auto">{t('endpointAuto')}</option>
                  <option value="openai">{t('endpointOpenAI')}</option>
                  <option value="native">{t('endpointNative')}</option>
                </select>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldEndpointHint')}</p>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="set-routing-strategy"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('fieldRoutingStrategy')}
                </label>
                <select
                  id="set-routing-strategy"
                  value={draft.routing_strategy}
                  onChange={(e) =>
                    updateField('routing_strategy', e.target.value as RoutingStrategy)
                  }
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                >
                  <option value="priority">{t('strategyPriority')}</option>
                  <option value="round-robin">{t('strategyRoundRobin')}</option>
                </select>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldRoutingStrategyHint')}</p>
              </div>

              <div className="space-y-1 md:col-span-2">
                <label
                  htmlFor="set-console-url"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('fieldConsoleUrl')}
                </label>
                <input
                  id="set-console-url"
                  type="url"
                  spellCheck={false}
                  autoComplete="off"
                  value={draft.console_url}
                  onChange={(e) => updateField('console_url', e.target.value)}
                  placeholder="https://console.mistral.ai…"
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                />
                <p className="text-xs text-[var(--text-muted)]">{t('fieldConsoleUrlHint')}</p>
              </div>

              <div className="flex items-start justify-between gap-4 rounded-lg border border-[var(--border-default)] p-3.5">
                <div>
                  <label
                    htmlFor="set-failover"
                    className="block text-xs font-medium text-[var(--text-primary)] cursor-pointer"
                  >
                    {t('fieldFailover')}
                  </label>
                  <p className="mt-0.5 text-xs text-[var(--text-muted)] text-pretty">
                    {t('fieldFailoverHint')}
                  </p>
                </div>
                <SwitchControl
                  id="set-failover"
                  checked={draft.failover}
                  onCheckedChange={(v) => updateField('failover', v)}
                />
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-cooldown"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldCooldown')}
                  </label>
                  <input
                    id="set-cooldown"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={3600}
                    value={draft.cooldown_seconds}
                    onChange={(e) => updateField('cooldown_seconds', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldCooldownHint')}</p>
              </div>
            </div>
          </fieldset>

          <fieldset className="space-y-4 border-t border-[var(--border-default)] pt-6">
            <legend className="text-sm font-semibold text-[var(--text-primary)]">
              {t('sectionTransport')}
            </legend>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="flex items-start justify-between gap-4 rounded-lg border border-[var(--border-default)] p-3.5 md:col-span-2">
                <div>
                  <label
                    htmlFor="set-ignore-proxy"
                    className="block text-xs font-medium text-[var(--text-primary)] cursor-pointer"
                  >
                    {t('fieldIgnoreProxy')}
                  </label>
                  <p className="mt-0.5 text-xs text-[var(--text-muted)] text-pretty">
                    {t('fieldIgnoreProxyHint')}
                  </p>
                </div>
                <SwitchControl
                  id="set-ignore-proxy"
                  checked={draft.ignore_proxy}
                  onCheckedChange={(v) => updateField('ignore_proxy', v)}
                />
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-first-byte"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldFirstByte')}
                  </label>
                  <input
                    id="set-first-byte"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={900}
                    value={draft.first_byte_seconds}
                    onChange={(e) => updateField('first_byte_seconds', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldFirstByteHint')}</p>
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-first-byte-retries"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldFirstByteRetries')}
                  </label>
                  <select
                    id="set-first-byte-retries"
                    value={draft.first_byte_retries}
                    onChange={(e) => updateField('first_byte_retries', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2 font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  >
                    <option value={0}>0</option>
                    <option value={1}>1</option>
                  </select>
                </div>
                <p className="text-xs text-[var(--text-muted)] text-pretty">
                  {t('fieldFirstByteRetriesHint')}
                </p>
              </div>

              <div className="flex items-start justify-between gap-4 rounded-lg border border-[var(--border-default)] p-3.5 md:col-span-2">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <label
                      htmlFor="set-affinity-rotate"
                      className="block text-xs font-medium text-[var(--text-primary)] cursor-pointer"
                    >
                      {t('fieldAffinityRotate')}
                    </label>
                    <Badge tone={draft.affinity_rotate_on_timeout ? 'accent' : 'neutral'}>
                      {draft.affinity_rotate_on_timeout ? t('enabledText') : t('disabledText')}
                    </Badge>
                  </div>
                  <p
                    id="set-affinity-rotate-hint"
                    className="text-xs text-[var(--text-muted)] text-pretty leading-relaxed"
                  >
                    {t('fieldAffinityRotateHint')}
                  </p>
                </div>
                <SwitchControl
                  id="set-affinity-rotate"
                  checked={draft.affinity_rotate_on_timeout}
                  onCheckedChange={(v) => updateField('affinity_rotate_on_timeout', v)}
                  ariaDescribedBy="set-affinity-rotate-hint"
                />
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-stream-idle"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldStreamIdle')}
                  </label>
                  <input
                    id="set-stream-idle"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={3600}
                    value={draft.stream_idle_seconds}
                    onChange={(e) => updateField('stream_idle_seconds', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldStreamIdleHint')}</p>
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-h2-ping"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldH2Ping')}
                  </label>
                  <input
                    id="set-h2-ping"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={300}
                    value={draft.h2_ping_interval_seconds}
                    onChange={(e) =>
                      updateField('h2_ping_interval_seconds', Number(e.target.value))
                    }
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldH2PingHint')}</p>
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5 md:col-span-2">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-idle-conn"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldIdleConn')}
                  </label>
                  <input
                    id="set-idle-conn"
                    type="number"
                    inputMode="numeric"
                    min={0}
                    max={600}
                    value={draft.idle_conn_timeout_seconds}
                    onChange={(e) =>
                      updateField('idle_conn_timeout_seconds', Number(e.target.value))
                    }
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldIdleConnHint')}</p>
              </div>
            </div>
          </fieldset>

          <fieldset className="space-y-4 border-t border-[var(--border-default)] pt-6">
            <legend className="text-sm font-semibold text-[var(--text-primary)]">
              {t('sectionBilling')}
            </legend>

            <div className="rounded-lg border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)]/50 p-4 space-y-2.5">
              <div className="flex items-center justify-between gap-4">
                <label
                  htmlFor="set-vibe-billing"
                  className="flex items-center gap-2 text-xs font-semibold text-[var(--text-primary)] cursor-pointer"
                >
                  <AlertTriangle
                    className="size-4 shrink-0 text-[var(--status-warn)]"
                    aria-hidden="true"
                  />
                  <span>{t('fieldVibeBilling')}</span>
                </label>
                <SwitchControl
                  id="set-vibe-billing"
                  checked={draft.vibe_billing}
                  onCheckedChange={(v) => updateField('vibe_billing', v)}
                />
              </div>
              <p className="text-xs text-[var(--text-secondary)] text-pretty leading-relaxed">
                {t('fieldVibeBillingRisk')}
              </p>
            </div>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="flex items-start justify-between gap-4 rounded-lg border border-[var(--border-default)] p-3.5">
                <div>
                  <label
                    htmlFor="set-quota-mon"
                    className="block text-xs font-medium text-[var(--text-primary)] cursor-pointer"
                  >
                    {t('fieldQuotaMonitoring')}
                  </label>
                  <p className="mt-0.5 text-xs text-[var(--text-muted)] text-pretty">
                    {t('fieldQuotaMonitoringHint')}
                  </p>
                </div>
                <SwitchControl
                  id="set-quota-mon"
                  checked={draft.quota_monitoring}
                  onCheckedChange={(v) => updateField('quota_monitoring', v)}
                />
              </div>

              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-quota-refresh"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldQuotaRefresh')}
                  </label>
                  <input
                    id="set-quota-refresh"
                    type="number"
                    inputMode="numeric"
                    min={10}
                    max={3600}
                    value={draft.quota_refresh_seconds}
                    onChange={(e) => updateField('quota_refresh_seconds', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldQuotaRefreshHint')}</p>
              </div>
            </div>
          </fieldset>

          <fieldset className="space-y-4 border-t border-[var(--border-default)] pt-6">
            <legend className="text-sm font-semibold text-[var(--text-primary)]">
              {t('sectionStorage')}
            </legend>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div className="space-y-1 rounded-lg border border-[var(--border-default)] p-3.5">
                <div className="flex items-center justify-between gap-3">
                  <label
                    htmlFor="set-log-retention"
                    className="text-xs font-medium text-[var(--text-primary)]"
                  >
                    {t('fieldLogRetention')}
                  </label>
                  <input
                    id="set-log-retention"
                    type="number"
                    inputMode="numeric"
                    min={10}
                    max={5000}
                    value={draft.log_retention}
                    onChange={(e) => updateField('log_retention', Number(e.target.value))}
                    className="h-8 w-24 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-right font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                  />
                </div>
                <p className="text-xs text-[var(--text-muted)]">{t('fieldLogRetentionHint')}</p>
              </div>

              <div className="rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-3.5 space-y-2">
                <div className="text-xs font-medium text-[var(--text-primary)]">
                  {t('fieldConfigPath')}
                </div>
                <div
                  translate="no"
                  className="truncate font-mono text-[11px] text-[var(--text-muted)]"
                  title={data.config_path}
                >
                  {data.config_path || '/CLIProxyAPI/config.yaml'}
                </div>
                <div className="flex flex-wrap items-center gap-2 pt-1">
                  <Button
                    variant="secondary"
                    size="sm"
                    loading={exporting}
                    onClick={() => void handleExport('yaml')}
                  >
                    <FileCode2 className="size-3.5" aria-hidden="true" />
                    {t('exportYaml')}
                  </Button>
                  <Button
                    variant="secondary"
                    size="sm"
                    loading={exporting}
                    onClick={() => void handleExport('json')}
                  >
                    <FileCode2 className="size-3.5" aria-hidden="true" />
                    {t('exportJsonConfig')}
                  </Button>
                </div>
              </div>
            </div>
          </fieldset>
        </Panel.Body>
      </Panel.Root>

      <ModalDialog
        open={exportModal !== null}
        onOpenChange={(open) => {
          if (!open) setExportModal(null);
        }}
        title={t('exportModalTitle')}
        description={t('exportModalDesc')}
        className="w-[min(94vw,680px)]"
        closeLabel={t('close')}
      >
        {exportModal ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Badge tone="neutral">{exportModal.format.toUpperCase()}</Badge>
                {exportModal.config_path ? (
                  <span translate="no" className="font-mono text-[11px] text-[var(--text-muted)]">
                    {exportModal.config_path}
                  </span>
                ) : null}
              </div>
              <div className="flex items-center gap-1.5">
                <Button variant="secondary" size="sm" onClick={() => void handleCopyExport()}>
                  {copiedExport ? (
                    <Check className="size-3.5" aria-hidden="true" />
                  ) : (
                    <Copy className="size-3.5" aria-hidden="true" />
                  )}
                  {copiedExport ? t('copied') : t('copyContent')}
                </Button>
                <Button variant="primary" size="sm" onClick={handleDownloadExport}>
                  <Download className="size-3.5" aria-hidden="true" />
                  {t('downloadFile')}
                </Button>
              </div>
            </div>

            <pre
              translate="no"
              className="max-h-[52dvh] overflow-auto rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)] p-3.5 font-mono text-xs text-[var(--text-primary)] whitespace-pre"
            >
              {exportModal.content}
            </pre>
          </div>
        ) : null}
      </ModalDialog>
    </form>
  );
}
