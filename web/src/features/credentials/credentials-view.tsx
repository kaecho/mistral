import { useEffect, useState, type FormEvent } from 'react';
import {
  CheckCircle2,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2,
} from 'lucide-react';
import { QuotaDetailPanel } from '../../components/quota-meter';
import { ConfirmDialog } from '../../components/ui/alert-dialog';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { ModalDialog } from '../../components/ui/dialog';
import { EmptyState } from '../../components/ui/empty-state';
import { Panel } from '../../components/ui/panel';
import { useConsole } from '../../context/console-context';
import { formatDurationMs, formatTimestamp } from '../../lib/format';
import { useI18n } from '../../lib/i18n';
import type { CredentialView } from '../../lib/types';

function credentialBadge(
  item: CredentialView,
  t: ReturnType<typeof useI18n>['t'],
): { tone: 'ok' | 'warn' | 'bad' | 'neutral'; label: string } {
  const health = item.health;
  if (item.disabled || health?.state === 'disabled') {
    return { tone: 'neutral', label: t('stateDisabled') };
  }
  if (!item.has_key || health?.state === 'no_key') {
    return { tone: 'warn', label: t('stateNoKey') };
  }
  if (item.quota?.auto_disabled || health?.state === 'quota_paused') {
    return { tone: 'bad', label: t('stateQuotaPaused') };
  }
  if ((health?.cooldown_left_seconds ?? 0) > 0 || health?.state === 'cooling') {
    return { tone: 'warn', label: t('stateCooling', { n: health?.cooldown_left_seconds ?? 0 }) };
  }
  return { tone: 'ok', label: t('stateHealthy') };
}

export function CredentialsView() {
  const { state, actions, meta } = useConsole();
  const { locale, t } = useI18n();
  const data = state.data;

  const [editorOpen, setEditorOpen] = useState(false);
  const [editing, setEditing] = useState<CredentialView | null>(null);
  const [label, setLabel] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [priority, setPriority] = useState('10');
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);

  const [probingId, setProbingId] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<CredentialView | null>(null);
  const [deleting, setDeleting] = useState(false);

  useEffect(() => {
    actions.pausePolling(editorOpen || deleteTarget !== null);
    return () => actions.pausePolling(false);
  }, [actions, editorOpen, deleteTarget]);

  if (!data) return null;

  const creds = data.credentials ?? [];
  const healthyCount = creds.filter(
    (c) =>
      !c.disabled &&
      c.has_key &&
      (c.health?.cooldown_left_seconds ?? 0) <= 0 &&
      !c.quota?.auto_disabled,
  ).length;
  const anyCooling = creds.some(
    (c) => (c.health?.cooldown_left_seconds ?? 0) > 0 || Boolean(c.quota?.suspect_until),
  );

  const openAddDialog = () => {
    setEditing(null);
    setLabel('');
    setApiKey('');
    setShowKey(false);
    setPriority('10');
    setFormError('');
    setEditorOpen(true);
  };

  const openEditDialog = (item: CredentialView) => {
    setEditing(item);
    setLabel(item.label);
    setApiKey('');
    setShowKey(false);
    setPriority(String(item.priority));
    setFormError('');
    setEditorOpen(true);
  };

  const handleSave = async (event: FormEvent) => {
    event.preventDefault();
    const trimmedKey = apiKey.trim();
    if (!editing && !trimmedKey) {
      setFormError(t('apiKeyRequiredErr'));
      return;
    }
    setFormError('');
    setSaving(true);
    try {
      const next = await meta.client.putCredential({
        id: editing?.id,
        label: label.trim(),
        api_key: trimmedKey || undefined,
        priority: Number.isFinite(Number(priority)) ? Number(priority) : 10,
      });
      actions.applyState(next);
      actions.notify(editing ? t('credSaved') : t('credAdded'), 'ok');
      setEditorOpen(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleProbe = async (item: CredentialView) => {
    setProbingId(item.id);
    try {
      const res = await meta.client.testCredential(item.id);
      await actions.refreshState(true);
      if (res.ok) {
        actions.notify(
          t('probeSuccess', {
            n: res.model_count ?? 0,
            time: formatDurationMs(res.duration_ms),
          }),
          'ok',
        );
      } else {
        actions.notify(t('probeFailed', { error: res.error || 'unknown' }), 'bad');
      }
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setProbingId(null);
    }
  };

  const handleToggleDisable = async (item: CredentialView) => {
    setBusyId(item.id);
    try {
      const next = await meta.client.putCredential({
        id: item.id,
        disabled: !item.disabled,
      });
      actions.applyState(next);
      actions.notify(item.disabled ? t('credEnabled') : t('credDisabled'), 'ok');
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setBusyId(null);
    }
  };

  const handleResetCooldown = async (id?: string) => {
    setBusyId(id ?? '__all__');
    try {
      const next = await meta.client.resetCooldown(id);
      actions.applyState(next);
      actions.notify(t('cooldownCleared'), 'ok');
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setBusyId(null);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const next = await meta.client.deleteCredential(deleteTarget.id);
      actions.applyState(next);
      actions.notify(t('credDeleted'), 'ok');
      setDeleteTarget(null);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div className="space-y-5">
      <Panel.Root>
        <Panel.Header>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <Panel.Title>{t('credentialsTitle')}</Panel.Title>
              <Badge tone="neutral">
                {t('credentialsAvailable', { healthy: healthyCount, total: creds.length })}
              </Badge>
              <Badge tone="outline">
                {data.routing_strategy === 'round-robin'
                  ? t('strategyRoundRobin')
                  : t('strategyPriority')}
              </Badge>
            </div>
            <Panel.Description>{t('credentialsDesc')}</Panel.Description>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {anyCooling ? (
              <Button
                variant="secondary"
                size="sm"
                loading={busyId === '__all__'}
                onClick={() => void handleResetCooldown()}
              >
                <RotateCcw className="size-3.5" aria-hidden="true" />
                {t('resetAllCooldowns')}
              </Button>
            ) : null}
            <Button
              variant="secondary"
              size="sm"
              loading={state.quotaBusy}
              disabled={creds.length === 0 || !data.quota_monitoring}
              onClick={() => void actions.refreshQuota(undefined, t('quotaRefreshed'))}
            >
              <RefreshCw className="size-3.5" aria-hidden="true" />
              {t('refreshAllQuotas')}
            </Button>
            <Button variant="primary" size="sm" onClick={openAddDialog}>
              <Plus className="size-3.5" aria-hidden="true" />
              {t('addCredential')}
            </Button>
          </div>
        </Panel.Header>

        {creds.length > 0 ? (
          <div className="divide-y divide-[var(--border-default)]">
            {creds.map((item) => {
              const st = credentialBadge(item, t);
              const isActive = item.id === data.active;
              const health = item.health;
              const canReset =
                (health?.cooldown_left_seconds ?? 0) > 0 ||
                (health?.failures ?? 0) > 0 ||
                Boolean(item.quota?.suspect_until);

              return (
                <article key={item.id} className="p-5">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-sm font-semibold text-[var(--text-primary)]">
                          {item.label}
                        </h3>
                        <span
                          translate="no"
                          className="font-mono text-xs text-[var(--text-muted)]"
                        >
                          {item.id}
                        </span>
                        <Badge tone={st.tone} dot>
                          {st.label}
                        </Badge>
                        {isActive ? <Badge tone="accent">{t('activeBadge')}</Badge> : null}
                      </div>

                      <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--text-muted)] tabular-nums">
                        <span className="font-mono" translate="no">
                          {item.mask || t('stateNoKey')}
                        </span>
                        <span>{t('priorityLabel', { n: item.priority })}</span>
                        {health?.successes !== undefined || health?.total_failures !== undefined ? (
                          <span>
                            {t('statsSuccessFail', {
                              ok: health?.successes ?? 0,
                              fail: health?.total_failures ?? 0,
                            })}
                          </span>
                        ) : null}
                        {health?.last_checked ? (
                          <span>
                            {t('checkedAt', {
                              time: formatTimestamp(health.last_checked, locale, 'short'),
                              latency: formatDurationMs(health.last_latency_ms),
                            })}
                          </span>
                        ) : null}
                        {(health?.failures ?? 0) > 0 ? (
                          <span className="text-[var(--status-warn)] font-medium">
                            {t('failuresCount', { n: health?.failures ?? 0 })}
                          </span>
                        ) : null}
                      </div>

                      {health?.last_error ? (
                        <div className="mt-2 rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-3 py-1.5 font-mono text-xs text-[var(--status-bad)] break-words">
                          {health.last_status &&
                          !health.last_error.includes(String(health.last_status))
                            ? `[HTTP ${health.last_status}] `
                            : ''}
                          {health.last_error}
                        </div>
                      ) : null}
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                      <Button
                        variant="secondary"
                        size="sm"
                        loading={probingId === item.id}
                        disabled={!item.has_key}
                        onClick={() => void handleProbe(item)}
                      >
                        <CheckCircle2 className="size-3.5" aria-hidden="true" />
                        {probingId === item.id ? t('probing') : t('actionProbe')}
                      </Button>

                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={!item.has_key || !data.quota_monitoring || state.quotaBusy}
                        onClick={() => void actions.refreshQuota(item.id, t('quotaRefreshed'))}
                      >
                        {t('actionRefreshQuota')}
                      </Button>

                      {canReset ? (
                        <Button
                          variant="secondary"
                          size="sm"
                          loading={busyId === item.id}
                          onClick={() => void handleResetCooldown(item.id)}
                        >
                          <RotateCcw className="size-3.5" aria-hidden="true" />
                          {t('actionResetCooldown')}
                        </Button>
                      ) : null}

                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => openEditDialog(item)}
                      >
                        <Pencil className="size-3.5" aria-hidden="true" />
                        {t('actionEdit')}
                      </Button>

                      <Button
                        variant="secondary"
                        size="sm"
                        loading={busyId === item.id}
                        onClick={() => void handleToggleDisable(item)}
                      >
                        {item.disabled ? t('actionEnable') : t('actionDisable')}
                      </Button>

                      <Button
                        variant="danger"
                        size="icon"
                        aria-label={`${t('actionDelete')} ${item.label}`}
                        title={t('actionDelete')}
                        onClick={() => setDeleteTarget(item)}
                      >
                        <Trash2 className="size-3.5" aria-hidden="true" />
                      </Button>
                    </div>
                  </div>

                  <QuotaDetailPanel
                    quota={item.quota}
                    monitoringEnabled={data.quota_monitoring}
                  />
                </article>
              );
            })}
          </div>
        ) : (
          <Panel.Body>
            <EmptyState
              icon={<KeyRound className="size-5" />}
              title={t('noCredentialsTitle')}
              description={t('noCredentialsBody')}
              action={
                <Button variant="primary" size="sm" onClick={openAddDialog}>
                  <Plus className="size-3.5" aria-hidden="true" />
                  {t('addCredential')}
                </Button>
              }
            />
          </Panel.Body>
        )}

        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-[var(--border-default)] bg-[var(--bg-subtle)]/40 px-5 py-3.5">
          <p className="text-xs text-[var(--text-muted)] text-pretty">{t('vibeKeyHint')}</p>
          <a
            href="https://chat.mistral.ai/code/extensions"
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 text-xs font-medium text-[var(--text-primary)] hover:border-[var(--border-strong)] hover:bg-[var(--bg-subtle)] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
          >
            <span>{t('createVibeKey')}</span>
            <ExternalLink className="size-3" aria-hidden="true" />
          </a>
        </div>
      </Panel.Root>

      <ModalDialog
        open={editorOpen}
        onOpenChange={setEditorOpen}
        title={editing ? `${t('editCredential')}: ${editing.label}` : t('addCredential')}
        description={t('vibeKeyHint')}
        closeLabel={t('close')}
      >
        <form onSubmit={(e) => void handleSave(e)} className="space-y-4">
          <div className="space-y-1.5">
            <label
              htmlFor="cred-label"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('fieldLabel')}
            </label>
            <input
              id="cred-label"
              name="label"
              type="text"
              autoComplete="off"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder={t('fieldLabelPlaceholder')}
              className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            />
          </div>

          <div className="space-y-1.5">
            <label
              htmlFor="cred-api-key"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('fieldApiKey')}
              {!editing ? <span className="ml-1 text-[var(--status-bad)]">*</span> : null}
            </label>
            <div className="relative">
              <input
                id="cred-api-key"
                name="api_key"
                type={showKey ? 'text' : 'password'}
                autoComplete="new-password"
                spellCheck={false}
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={
                  editing ? t('fieldApiKeyKeepPlaceholder') : t('fieldApiKeyPlaceholder')
                }
                aria-invalid={Boolean(formError) || undefined}
                aria-describedby={formError ? 'cred-form-error' : undefined}
                className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] pl-3 pr-10 font-mono text-sm text-[var(--text-primary)] placeholder:font-sans placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
              />
              <button
                type="button"
                onClick={() => setShowKey((prev) => !prev)}
                aria-label={showKey ? 'Hide API key' : 'Show API key'}
                className="absolute top-1/2 right-2 -translate-y-1/2 inline-flex size-7 items-center justify-center rounded-md text-[var(--text-muted)] hover:bg-[var(--bg-subtle)] hover:text-[var(--text-primary)] cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
              >
                {showKey ? (
                  <EyeOff className="size-3.5" aria-hidden="true" />
                ) : (
                  <Eye className="size-3.5" aria-hidden="true" />
                )}
              </button>
            </div>
          </div>

          <div className="space-y-1.5">
            <label
              htmlFor="cred-priority"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('fieldPriority')}
            </label>
            <input
              id="cred-priority"
              name="priority"
              type="number"
              inputMode="numeric"
              min={0}
              max={1000}
              value={priority}
              onChange={(e) => setPriority(e.target.value)}
              aria-describedby="cred-priority-hint"
              className="h-9 w-36 rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-sm tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            />
            <p id="cred-priority-hint" className="text-xs text-[var(--text-muted)]">
              {t('fieldPriorityHint')}
            </p>
          </div>

          {formError ? (
            <p
              id="cred-form-error"
              role="alert"
              className="rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-3 py-2 text-xs text-[var(--status-bad)]"
            >
              {formError}
            </p>
          ) : null}

          <div className="flex items-center justify-end gap-2 pt-2">
            <Button
              variant="secondary"
              disabled={saving}
              onClick={() => setEditorOpen(false)}
            >
              {t('cancel')}
            </Button>
            <Button variant="primary" type="submit" loading={saving}>
              {editing ? t('saveChanges') : t('addCredential')}
            </Button>
          </div>
        </form>
      </ModalDialog>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title={t('confirmDeleteCredTitle')}
        description={t('confirmDeleteCredDesc', { label: deleteTarget?.label ?? '' })}
        confirmLabel={t('actionDelete')}
        cancelLabel={t('cancel')}
        loading={deleting}
        onConfirm={handleConfirmDelete}
      />
    </div>
  );
}
