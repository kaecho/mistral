import { AlertTriangle, RefreshCw, X } from 'lucide-react';
import { AuthBanner } from './components/layout/auth-banner';
import { ConsoleHeader } from './components/layout/console-header';
import { LogInspectorDrawer } from './components/log-inspector-drawer';
import { Button } from './components/ui/button';
import { Skeleton } from './components/ui/empty-state';
import { ConsoleProvider, useConsole } from './context/console-context';
import { CredentialsView } from './features/credentials/credentials-view';
import { DiagnosticsView } from './features/diagnostics/diagnostics-view';
import { LogsView } from './features/logs/logs-view';
import { ModelsView } from './features/models/models-view';
import { OverviewView } from './features/overview/overview-view';
import { SettingsView } from './features/settings/settings-view';
import { cn } from './lib/cn';
import { I18nProvider, useI18n } from './lib/i18n';
import { ThemeProvider } from './lib/theme';

function ConsoleSkeleton() {
  return (
    <div className="space-y-5" aria-busy="true">
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
        <div className="space-y-5 lg:col-span-8">
          <div className="rounded-xl border border-[var(--border-default)] bg-[var(--bg-surface)] p-5 space-y-4">
            <Skeleton className="h-5 w-48" />
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
              {Array.from({ length: 6 }).map((_, i) => (
                <Skeleton key={i} className="h-16" />
              ))}
            </div>
            <Skeleton className="h-16 w-full" />
          </div>
          <div className="rounded-xl border border-[var(--border-default)] bg-[var(--bg-surface)] p-5 space-y-3">
            <Skeleton className="h-5 w-40" />
            <Skeleton className="h-36 w-full" />
          </div>
        </div>
        <div className="space-y-5 lg:col-span-4">
          <div className="rounded-xl border border-[var(--border-default)] bg-[var(--bg-surface)] p-5 space-y-3">
            <Skeleton className="h-5 w-32" />
            <Skeleton className="h-24 w-full" />
            <Skeleton className="h-24 w-full" />
          </div>
        </div>
      </div>
    </div>
  );
}

function ConsoleShell() {
  const { state, actions } = useConsole();
  const { t } = useI18n();

  return (
    <div className="min-h-dvh bg-[var(--bg-canvas)] text-[var(--text-primary)]">
      <ConsoleHeader />

      <main
        id="main-content"
        className="mx-auto max-w-7xl px-4 py-6 pb-20 sm:px-6"
      >
        {state.authMissing ? (
          <AuthBanner />
        ) : state.loading && !state.data ? (
          <ConsoleSkeleton />
        ) : !state.data && state.loadError ? (
          <div
            role="alert"
            className="mx-auto my-10 max-w-xl rounded-xl border border-[var(--status-bad-border)] bg-[var(--bg-surface)] p-6"
          >
            <div className="flex items-start gap-3.5">
              <div
                className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] text-[var(--status-bad)]"
                aria-hidden="true"
              >
                <AlertTriangle className="size-5" />
              </div>
              <div className="min-w-0 flex-1">
                <h2 className="text-base font-semibold text-[var(--text-primary)] text-balance">
                  {t('loadFailedTitle')}
                </h2>
                <p className="mt-1.5 font-mono text-xs text-[var(--status-bad)] break-words">
                  {state.loadError}
                </p>
                <div className="mt-4">
                  <Button
                    variant="primary"
                    size="sm"
                    loading={state.refreshing}
                    onClick={() => void actions.refreshState(false)}
                  >
                    <RefreshCw className="size-3.5" aria-hidden="true" />
                    {t('retryAction')}
                  </Button>
                </div>
              </div>
            </div>
          </div>
        ) : (
          <>
            {state.activeTab === 'overview' ? <OverviewView /> : null}
            {state.activeTab === 'credentials' ? <CredentialsView /> : null}
            {state.activeTab === 'models' ? <ModelsView /> : null}
            {state.activeTab === 'logs' ? <LogsView /> : null}
            {state.activeTab === 'diagnostics' ? <DiagnosticsView /> : null}
            {state.activeTab === 'settings' ? <SettingsView /> : null}
          </>
        )}
      </main>

      <LogInspectorDrawer />

      <div
        role="status"
        aria-live="polite"
        aria-atomic="true"
        className="pointer-events-none fixed inset-x-0 bottom-5 z-50 flex justify-center px-4"
        style={{ paddingBottom: 'env(safe-area-inset-bottom)' }}
      >
        {state.toast ? (
          <div
            key={state.toast.id}
            className={cn(
              'pointer-events-auto flex items-center gap-2.5 rounded-lg border px-3.5 py-2 text-xs font-medium shadow-lg max-w-[min(92vw,560px)]',
              state.toast.tone === 'bad'
                ? 'border-[var(--status-bad-border)] bg-[var(--status-bad-bg)] text-[var(--status-bad)]'
                : state.toast.tone === 'ok'
                  ? 'border-zinc-900 bg-zinc-950 text-white dark:border-zinc-200 dark:bg-zinc-100 dark:text-zinc-950'
                  : 'border-[var(--border-strong)] bg-[var(--bg-elevated)] text-[var(--text-primary)]',
            )}
          >
            <span className="min-w-0 break-words">{state.toast.text}</span>
            <button
              type="button"
              onClick={actions.clearToast}
              aria-label={t('close')}
              className="inline-flex size-5 shrink-0 items-center justify-center rounded opacity-70 hover:opacity-100 cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]"
            >
              <X className="size-3" aria-hidden="true" />
            </button>
          </div>
        ) : null}
      </div>
    </div>
  );
}

export function App() {
  return (
    <ThemeProvider>
      <I18nProvider>
        <ConsoleProvider>
          <ConsoleShell />
        </ConsoleProvider>
      </I18nProvider>
    </ThemeProvider>
  );
}
