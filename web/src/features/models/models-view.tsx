import { useDeferredValue, useEffect, useMemo, useState, type FormEvent } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Cpu,
  Download,
  Pencil,
  Play,
  Plus,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { ConfirmDialog } from '../../components/ui/alert-dialog';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import { ModalDialog } from '../../components/ui/dialog';
import { EmptyState } from '../../components/ui/empty-state';
import { Panel } from '../../components/ui/panel';
import { useConsole } from '../../context/console-context';
import { cn } from '../../lib/cn';
import { formatDurationMs, formatNumber, getStatusTone } from '../../lib/format';
import { useI18n } from '../../lib/i18n';
import type { ModelMapping, TestModelResponse, UpstreamModel } from '../../lib/types';

const REASONING_LEVELS = ['', 'none', 'low', 'medium', 'high', 'xhigh', 'max'] as const;

export function ModelsView() {
  const { state, actions, meta } = useConsole();
  const { locale, t } = useI18n();
  const data = state.data;

  const credsWithKey = useMemo(
    () => (data?.credentials ?? []).filter((c) => c.has_key),
    [data?.credentials],
  );
  const models = useMemo(() => data?.models ?? [], [data?.models]);

  const [selectedCredId, setSelectedCredId] = useState('');
  const effectiveCredId = useMemo(() => {
    if (selectedCredId && credsWithKey.some((c) => c.id === selectedCredId)) {
      return selectedCredId;
    }
    return credsWithKey[0]?.id ?? '';
  }, [credsWithKey, selectedCredId]);

  // Upstream catalog state
  const [fetchingCatalog, setFetchingCatalog] = useState(false);
  const [upstreamModels, setUpstreamModels] = useState<UpstreamModel[]>([]);
  const [upstreamSourceLabel, setUpstreamSourceLabel] = useState('');
  const [upstreamError, setUpstreamError] = useState('');
  const [catalogSearch, setCatalogSearch] = useState('');
  const deferredSearch = useDeferredValue(catalogSearch);
  const [selectedUpstream, setSelectedUpstream] = useState<Set<string>>(() => new Set());
  const [batchAdding, setBatchAdding] = useState(false);

  // Per-row quick test state
  const [rowTests, setRowTests] = useState<
    Record<string, { pending?: boolean; result?: TestModelResponse }>
  >({});

  // Add/Edit mapping dialog
  const [modalOpen, setModalOpen] = useState(false);
  const [editingModel, setEditingModel] = useState<ModelMapping | null>(null);
  const [clientId, setClientId] = useState('');
  const [upstreamId, setUpstreamId] = useState('');
  const [reasoning, setReasoning] = useState('');
  const [formError, setFormError] = useState('');
  const [savingModel, setSavingModel] = useState(false);

  // Delete dialog
  const [deleteTarget, setDeleteTarget] = useState<ModelMapping | null>(null);
  const [deleting, setDeleting] = useState(false);

  // Playground state
  const [pgModel, setPgModel] = useState('');
  const effectivePgModel = useMemo(() => {
    if (pgModel && models.some((m) => m.id === pgModel)) return pgModel;
    return models[0]?.id ?? '';
  }, [models, pgModel]);
  const [pgReasoning, setPgReasoning] = useState('');
  const [pgMaxTokens, setPgMaxTokens] = useState('256');
  const [pgSystemPrompt, setPgSystemPrompt] = useState('');
  const [pgPrompt, setPgPrompt] = useState(() => t('playgroundDefaultPrompt'));
  const [pgRunning, setPgRunning] = useState(false);
  const [pgResult, setPgResult] = useState<TestModelResponse | null>(null);
  const [showReasoningText, setShowReasoningText] = useState(true);

  useEffect(() => {
    actions.pausePolling(modalOpen || deleteTarget !== null);
    return () => actions.pausePolling(false);
  }, [actions, modalOpen, deleteTarget]);

  const existingUpstreamSet = useMemo(
    () => new Set(models.map((m) => m.upstream_id)),
    [models],
  );

  const filteredCatalog = useMemo(() => {
    const q = deferredSearch.trim().toLowerCase();
    if (!q) return upstreamModels;
    return upstreamModels.filter(
      (item) =>
        item.id.toLowerCase().includes(q) ||
        (item.owned_by ?? '').toLowerCase().includes(q),
    );
  }, [deferredSearch, upstreamModels]);

  if (!data) return null;

  const openAddModal = () => {
    setEditingModel(null);
    setClientId('');
    setUpstreamId('');
    setReasoning('');
    setFormError('');
    setModalOpen(true);
  };

  const openEditModal = (item: ModelMapping) => {
    setEditingModel(item);
    setClientId(item.id);
    setUpstreamId(item.upstream_id);
    setReasoning(item.reasoning || '');
    setFormError('');
    setModalOpen(true);
  };

  const handleSaveMapping = async (event: FormEvent) => {
    event.preventDefault();
    const id = clientId.trim();
    const up = upstreamId.trim();
    if (!id || !up) {
      setFormError(t('modelFieldsRequiredErr'));
      return;
    }
    setFormError('');
    setSavingModel(true);
    try {
      const next = await meta.client.putModel({
        id,
        original_id: editingModel && editingModel.id !== id ? editingModel.id : undefined,
        upstream_id: up,
        reasoning,
      });
      actions.applyState(next);
      actions.notify(t('modelSaved'), 'ok');
      setModalOpen(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingModel(false);
    }
  };

  const handleInlineReasoning = async (item: ModelMapping, nextReasoning: string) => {
    try {
      const next = await meta.client.putModel({
        id: item.id,
        upstream_id: item.upstream_id,
        reasoning: nextReasoning,
      });
      actions.applyState(next);
      actions.notify(t('modelSaved'), 'ok');
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const next = await meta.client.deleteModel(deleteTarget.id);
      actions.applyState(next);
      actions.notify(t('modelDeleted'), 'ok');
      setDeleteTarget(null);
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setDeleting(false);
    }
  };

  const handleFetchUpstream = async () => {
    setFetchingCatalog(true);
    setUpstreamError('');
    try {
      const res = await meta.client.fetchModels(effectiveCredId || undefined);
      if (!res.ok) {
        setUpstreamModels([]);
        setUpstreamError(res.error || 'Fetch failed');
        return;
      }
      setUpstreamModels(res.models ?? []);
      setUpstreamSourceLabel(res.credential_label || effectiveCredId);
      setSelectedUpstream(new Set());
    } catch (err) {
      setUpstreamError(err instanceof Error ? err.message : String(err));
    } finally {
      setFetchingCatalog(false);
    }
  };

  const toggleCatalogItem = (id: string) => {
    setSelectedUpstream((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAllUnadded = () => {
    const next = new Set<string>();
    for (const item of filteredCatalog) {
      if (!existingUpstreamSet.has(item.id)) {
        next.add(item.id);
      }
    }
    setSelectedUpstream(next);
  };

  const handleBatchAdd = async () => {
    const items = Array.from(selectedUpstream)
      .filter((id) => !existingUpstreamSet.has(id))
      .map((id) => ({ id, upstream_id: id }));
    if (items.length === 0) return;
    setBatchAdding(true);
    try {
      const next = await meta.client.putModels(items);
      actions.applyState(next);
      setSelectedUpstream(new Set());
      actions.notify(t('modelsAddedBatch', { n: items.length }), 'ok');
    } catch (err) {
      actions.notify(err instanceof Error ? err.message : String(err), 'bad');
    } finally {
      setBatchAdding(false);
    }
  };

  const handleQuickTest = async (modelId: string) => {
    setRowTests((prev) => ({ ...prev, [modelId]: { pending: true } }));
    try {
      const res = await meta.client.testModel({
        id: modelId,
        credential_id: effectiveCredId || undefined,
      });
      setRowTests((prev) => ({ ...prev, [modelId]: { pending: false, result: res } }));
      void actions.refreshState(true);
    } catch (err) {
      setRowTests((prev) => ({
        ...prev,
        [modelId]: {
          pending: false,
          result: { ok: false, error: err instanceof Error ? err.message : String(err) },
        },
      }));
    }
  };

  const handleRunPlayground = async (event: FormEvent) => {
    event.preventDefault();
    if (!effectivePgModel) return;
    setPgRunning(true);
    try {
      const parsedTokens = Number(pgMaxTokens);
      const res = await meta.client.testModel({
        id: effectivePgModel,
        credential_id: effectiveCredId || undefined,
        prompt: pgPrompt.trim() || undefined,
        system_prompt: pgSystemPrompt.trim() || undefined,
        reasoning: pgReasoning || undefined,
        max_tokens:
          Number.isFinite(parsedTokens) && parsedTokens >= 1 && parsedTokens <= 4096
            ? parsedTokens
            : 256,
      });
      setPgResult(res);
      void actions.refreshState(true);
    } catch (err) {
      setPgResult({ ok: false, error: err instanceof Error ? err.message : String(err) });
    } finally {
      setPgRunning(false);
    }
  };

  return (
    <div className="space-y-5">
      <Panel.Root>
        <Panel.Header>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <Panel.Title>{t('modelsTitle')}</Panel.Title>
              <Badge tone="neutral">{models.length}</Badge>
            </div>
            <Panel.Description>{t('modelsDesc')}</Panel.Description>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor="catalog-cred-select" className="sr-only">
              {t('selectCredential')}
            </label>
            <select
              id="catalog-cred-select"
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
                    {c.disabled ? ` (${t('stateDisabled')})` : ''}
                  </option>
                ))
              )}
            </select>

            <Button
              variant="secondary"
              size="sm"
              loading={fetchingCatalog}
              disabled={!effectiveCredId}
              onClick={() => void handleFetchUpstream()}
            >
              <Download className="size-3.5" aria-hidden="true" />
              {fetchingCatalog ? t('fetchingUpstream') : t('fetchUpstream')}
            </Button>

            <Button variant="primary" size="sm" onClick={openAddModal}>
              <Plus className="size-3.5" aria-hidden="true" />
              {t('addMapping')}
            </Button>
          </div>
        </Panel.Header>

        {upstreamError ? (
          <div className="mx-5 mt-4 rounded-lg border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-3.5 py-2.5 text-xs text-[var(--status-bad)]">
            {upstreamError}
          </div>
        ) : null}

        {upstreamModels.length > 0 ? (
          <div className="mx-5 mt-4 rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/50 p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h3 className="text-xs font-semibold text-[var(--text-primary)]">
                  {t('upstreamCatalogTitle')}
                </h3>
                <p className="text-[11px] text-[var(--text-muted)]">
                  {t('upstreamCatalogMeta', {
                    n: upstreamModels.length,
                    label: upstreamSourceLabel,
                  })}
                </p>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <Button variant="secondary" size="sm" onClick={selectAllUnadded}>
                  {t('selectAllUnadded')}
                </Button>
                <Button
                  variant="primary"
                  size="sm"
                  loading={batchAdding}
                  disabled={selectedUpstream.size === 0}
                  onClick={() => void handleBatchAdd()}
                >
                  {t('addSelectedCount', { n: selectedUpstream.size })}
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t('close')}
                  onClick={() => {
                    setUpstreamModels([]);
                    setSelectedUpstream(new Set());
                    setCatalogSearch('');
                  }}
                >
                  <X className="size-3.5" aria-hidden="true" />
                </Button>
              </div>
            </div>

            <div className="relative">
              <Search
                className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-[var(--text-muted)]"
                aria-hidden="true"
              />
              <input
                type="search"
                aria-label={t('filterModelsPlaceholder')}
                value={catalogSearch}
                onChange={(e) => setCatalogSearch(e.target.value)}
                placeholder={t('filterModelsPlaceholder')}
                spellCheck={false}
                className="h-8 w-full rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] pl-8 pr-3 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
              />
            </div>

            <div className="grid max-h-64 grid-cols-1 gap-1.5 overflow-y-auto overscroll-contain sm:grid-cols-2 lg:grid-cols-3">
              {filteredCatalog.map((item) => {
                const alreadyAdded = existingUpstreamSet.has(item.id);
                const checked = selectedUpstream.has(item.id);
                return (
                  <label
                    key={item.id}
                    className={cn(
                      'flex items-center gap-2 rounded-md border px-2.5 py-2 text-xs transition-colors',
                      alreadyAdded
                        ? 'border-transparent bg-[var(--bg-surface)]/50 opacity-55 cursor-not-allowed'
                        : checked
                          ? 'border-[var(--accent-border)] bg-[var(--accent-soft)] cursor-pointer'
                          : 'border-[var(--border-default)] bg-[var(--bg-surface)] hover:border-[var(--border-strong)] cursor-pointer',
                    )}
                  >
                    <input
                      type="checkbox"
                      disabled={alreadyAdded}
                      checked={checked}
                      onChange={() => toggleCatalogItem(item.id)}
                      className="size-3.5 accent-[var(--accent)]"
                    />
                    <span translate="no" className="min-w-0 flex-1 truncate font-mono text-[11px]">
                      {item.id}
                    </span>
                    {alreadyAdded ? (
                      <Badge tone="neutral">{t('alreadyAdded')}</Badge>
                    ) : null}
                  </label>
                );
              })}
            </div>
          </div>
        ) : null}

        {models.length > 0 ? (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-xs">
              <thead>
                <tr className="border-b border-[var(--border-default)] bg-[var(--bg-subtle)]/50 text-left text-[11px] text-[var(--text-muted)]">
                  <th className="py-2.5 pl-5 pr-3 font-medium">{t('colClientModel')}</th>
                  <th className="py-2.5 px-3 font-medium">{t('colUpstreamModel')}</th>
                  <th className="py-2.5 px-3 font-medium">{t('colReasoning')}</th>
                  <th className="py-2.5 px-3 font-medium">{t('colLastTest')}</th>
                  <th className="py-2.5 pl-3 pr-5 text-right font-medium">{t('colActions')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-default)]">
                {models.map((item) => {
                  const rowTest = rowTests[item.id];
                  return (
                    <tr key={item.id} className="hover:bg-[var(--bg-subtle)]/50 transition-colors">
                      <td
                        translate="no"
                        className="py-2.5 pl-5 pr-3 font-mono font-semibold text-[var(--text-primary)] whitespace-nowrap"
                      >
                        {item.id}
                      </td>
                      <td
                        translate="no"
                        className="py-2.5 px-3 font-mono text-[var(--text-secondary)] whitespace-nowrap"
                      >
                        {item.upstream_id}
                      </td>
                      <td className="py-2.5 px-3">
                        <select
                          aria-label={`${t('colReasoning')} ${item.id}`}
                          value={item.reasoning || ''}
                          onChange={(e) => void handleInlineReasoning(item, e.target.value)}
                          className="h-8 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] px-2 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                        >
                          {REASONING_LEVELS.map((lvl) => (
                            <option key={lvl || 'passthrough'} value={lvl}>
                              {lvl || t('passthrough')}
                            </option>
                          ))}
                        </select>
                      </td>
                      <td className="py-2.5 px-3 min-w-[160px]">
                        {rowTest?.pending ? (
                          <span className="text-[var(--text-muted)]">{t('testing')}</span>
                        ) : rowTest?.result?.ok ? (
                          <div className="space-y-0.5">
                            <div className="flex items-center gap-1.5">
                              <Badge tone="ok">{rowTest.result.status ?? 200}</Badge>
                              <span className="font-mono text-[var(--text-muted)] tabular-nums">
                                {formatDurationMs(rowTest.result.duration_ms)}
                              </span>
                            </div>
                            {rowTest.result.reply ? (
                              <div className="max-w-[240px] truncate text-[11px] text-[var(--text-muted)]">
                                {rowTest.result.reply}
                              </div>
                            ) : null}
                          </div>
                        ) : rowTest?.result ? (
                          <div className="space-y-0.5">
                            <Badge tone="bad">{t('testFailed')}</Badge>
                            <div
                              title={rowTest.result.error}
                              className="max-w-[240px] truncate text-[11px] text-[var(--status-bad)]"
                            >
                              {rowTest.result.error}
                            </div>
                          </div>
                        ) : (
                          <span className="text-[var(--text-muted)]">{t('notTested')}</span>
                        )}
                      </td>
                      <td className="py-2.5 pl-3 pr-5 text-right whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <Button
                            variant="secondary"
                            size="sm"
                            loading={rowTest?.pending}
                            disabled={!effectiveCredId}
                            onClick={() => void handleQuickTest(item.id)}
                          >
                            <Play className="size-3" aria-hidden="true" />
                            {t('quickTest')}
                          </Button>
                          <Button
                            variant="secondary"
                            size="icon"
                            aria-label={`${t('actionEdit')} ${item.id}`}
                            title={t('actionEdit')}
                            onClick={() => openEditModal(item)}
                          >
                            <Pencil className="size-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            variant="danger"
                            size="icon"
                            aria-label={`${t('actionDelete')} ${item.id}`}
                            title={t('actionDelete')}
                            onClick={() => setDeleteTarget(item)}
                          >
                            <Trash2 className="size-3.5" aria-hidden="true" />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ) : (
          <Panel.Body>
            <EmptyState
              icon={<Cpu className="size-5" />}
              title={t('noModelsTitle')}
              description={t('noModelsBody')}
              action={
                <Button variant="primary" size="sm" onClick={openAddModal}>
                  <Plus className="size-3.5" aria-hidden="true" />
                  {t('addMapping')}
                </Button>
              }
            />
          </Panel.Body>
        )}
      </Panel.Root>

      <Panel.Root>
        <Panel.Header>
          <div>
            <Panel.Title>{t('playgroundTitle')}</Panel.Title>
            <Panel.Description>{t('playgroundDesc')}</Panel.Description>
          </div>
        </Panel.Header>

        <Panel.Body>
          <form onSubmit={(e) => void handleRunPlayground(e)} className="space-y-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <div className="space-y-1">
                <label
                  htmlFor="pg-model"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundModel')}
                </label>
                <select
                  id="pg-model"
                  value={effectivePgModel}
                  onChange={(e) => setPgModel(e.target.value)}
                  disabled={models.length === 0}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 font-mono text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                >
                  {models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.id}
                    </option>
                  ))}
                </select>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="pg-cred"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundCred')}
                </label>
                <select
                  id="pg-cred"
                  value={effectiveCredId}
                  onChange={(e) => setSelectedCredId(e.target.value)}
                  disabled={credsWithKey.length === 0}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                >
                  {credsWithKey.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="pg-reasoning"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundReasoning')}
                </label>
                <select
                  id="pg-reasoning"
                  value={pgReasoning}
                  onChange={(e) => setPgReasoning(e.target.value)}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-2.5 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                >
                  {REASONING_LEVELS.map((lvl) => (
                    <option key={lvl || 'default'} value={lvl}>
                      {lvl || t('passthrough')}
                    </option>
                  ))}
                </select>
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="pg-max-tokens"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundMaxTokens')}
                </label>
                <input
                  id="pg-max-tokens"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={4096}
                  value={pgMaxTokens}
                  onChange={(e) => setPgMaxTokens(e.target.value)}
                  className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-xs tabular-nums text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                />
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
              <div className="space-y-1">
                <label
                  htmlFor="pg-system"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundSystemPrompt')}
                </label>
                <textarea
                  id="pg-system"
                  rows={2}
                  value={pgSystemPrompt}
                  onChange={(e) => setPgSystemPrompt(e.target.value)}
                  placeholder={t('playgroundSystemPlaceholder')}
                  className="w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] p-2.5 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                />
              </div>

              <div className="space-y-1">
                <label
                  htmlFor="pg-prompt"
                  className="block text-xs font-medium text-[var(--text-primary)]"
                >
                  {t('playgroundPrompt')}
                </label>
                <textarea
                  id="pg-prompt"
                  rows={2}
                  value={pgPrompt}
                  onChange={(e) => setPgPrompt(e.target.value)}
                  placeholder={t('playgroundPromptPlaceholder')}
                  className="w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] p-2.5 text-xs text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
                />
              </div>
            </div>

            <div className="flex items-center justify-end">
              <Button
                type="submit"
                variant="primary"
                size="sm"
                loading={pgRunning}
                disabled={!effectivePgModel || !effectiveCredId}
              >
                <Play className="size-3.5" aria-hidden="true" />
                {pgRunning ? t('runningPlayground') : t('runPlayground')}
              </Button>
            </div>
          </form>

          {pgResult ? (
            <div className="mt-5 rounded-lg border border-[var(--border-default)] bg-[var(--bg-subtle)]/40 p-4 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge tone={pgResult.ok ? getStatusTone(pgResult.status ?? 200) : 'bad'}>
                    {pgResult.ok ? `HTTP ${pgResult.status ?? 200}` : t('testFailed')}
                  </Badge>
                  <span className="text-[var(--text-secondary)] tabular-nums">
                    {t('playgroundResultMeta', {
                      status: pgResult.status ?? 0,
                      dur: formatDurationMs(pgResult.duration_ms),
                      ttfb: formatDurationMs(pgResult.ttfb_ms ?? pgResult.duration_ms),
                      billing: pgResult.billing === 'vibe' ? 'Vibe' : 'API',
                    })}
                  </span>
                </div>
                {pgResult.ok ? (
                  <span className="font-mono text-[11px] text-[var(--text-muted)] tabular-nums">
                    in {formatNumber(pgResult.prompt_tokens, locale)} · cached{' '}
                    {formatNumber(pgResult.cached_tokens, locale)} · out{' '}
                    {formatNumber(pgResult.completion_tokens, locale)}
                  </span>
                ) : null}
              </div>

              {pgResult.reasoning ? (
                <div className="rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)]">
                  <button
                    type="button"
                    aria-expanded={showReasoningText}
                    onClick={() => setShowReasoningText((prev) => !prev)}
                    className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-medium text-[var(--text-secondary)] cursor-pointer hover:text-[var(--text-primary)]"
                  >
                    {showReasoningText ? (
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    ) : (
                      <ChevronRight className="size-3.5" aria-hidden="true" />
                    )}
                    <span>{t('playgroundThinking')}</span>
                  </button>
                  {showReasoningText ? (
                    <pre className="max-h-48 overflow-auto border-t border-[var(--border-default)] px-3 py-2.5 font-mono text-xs text-[var(--text-muted)] whitespace-pre-wrap break-words">
                      {pgResult.reasoning}
                    </pre>
                  ) : null}
                </div>
              ) : null}

              {pgResult.ok ? (
                <div className="rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] p-3">
                  <div className="mb-1 text-[11px] font-medium text-[var(--text-muted)]">
                    {t('playgroundReply')}
                  </div>
                  <p className="text-sm text-[var(--text-primary)] whitespace-pre-wrap break-words text-pretty">
                    {pgResult.reply || '—'}
                  </p>
                </div>
              ) : (
                <pre
                  translate="no"
                  className="overflow-auto rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] p-3 font-mono text-xs text-[var(--status-bad)] whitespace-pre-wrap break-all"
                >
                  {pgResult.error || 'Request failed'}
                </pre>
              )}
            </div>
          ) : null}
        </Panel.Body>
      </Panel.Root>

      <ModalDialog
        open={modalOpen}
        onOpenChange={setModalOpen}
        title={editingModel ? t('editMapping') : t('addMapping')}
        closeLabel={t('close')}
      >
        <form onSubmit={(e) => void handleSaveMapping(e)} className="space-y-4">
          <div className="space-y-1.5">
            <label
              htmlFor="model-client-id"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('colClientModel')}
              <span className="ml-1 text-[var(--status-bad)]">*</span>
            </label>
            <input
              id="model-client-id"
              name="id"
              type="text"
              autoComplete="off"
              spellCheck={false}
              value={clientId}
              onChange={(e) => setClientId(e.target.value)}
              placeholder={t('clientModelPlaceholder')}
              aria-invalid={Boolean(formError) || undefined}
              className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-xs text-[var(--text-primary)] placeholder:font-sans placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            />
          </div>

          <div className="space-y-1.5">
            <label
              htmlFor="model-upstream-id"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('colUpstreamModel')}
              <span className="ml-1 text-[var(--status-bad)]">*</span>
            </label>
            <input
              id="model-upstream-id"
              name="upstream_id"
              type="text"
              autoComplete="off"
              spellCheck={false}
              value={upstreamId}
              onChange={(e) => setUpstreamId(e.target.value)}
              placeholder={t('upstreamModelPlaceholder')}
              aria-invalid={Boolean(formError) || undefined}
              className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 font-mono text-xs text-[var(--text-primary)] placeholder:font-sans placeholder:text-[var(--text-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            />
          </div>

          <div className="space-y-1.5">
            <label
              htmlFor="model-reasoning"
              className="block text-xs font-medium text-[var(--text-primary)]"
            >
              {t('colReasoning')}
            </label>
            <select
              id="model-reasoning"
              value={reasoning}
              onChange={(e) => setReasoning(e.target.value)}
              className="h-9 w-full rounded-lg border border-[var(--border-default)] bg-[var(--bg-surface)] px-3 text-xs text-[var(--text-primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              {REASONING_LEVELS.map((lvl) => (
                <option key={lvl || 'passthrough'} value={lvl}>
                  {lvl || t('passthrough')}
                </option>
              ))}
            </select>
          </div>

          {formError ? (
            <p
              role="alert"
              className="rounded-md border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] px-3 py-2 text-xs text-[var(--status-bad)]"
            >
              {formError}
            </p>
          ) : null}

          <div className="flex items-center justify-end gap-2 pt-2">
            <Button variant="secondary" disabled={savingModel} onClick={() => setModalOpen(false)}>
              {t('cancel')}
            </Button>
            <Button variant="primary" type="submit" loading={savingModel}>
              {t('saveChanges')}
            </Button>
          </div>
        </form>
      </ModalDialog>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title={t('confirmDeleteModelTitle')}
        description={t('confirmDeleteModelDesc', { id: deleteTarget?.id ?? '' })}
        confirmLabel={t('actionDelete')}
        cancelLabel={t('cancel')}
        loading={deleting}
        onConfirm={handleConfirmDelete}
      />
    </div>
  );
}
