import { Tabs } from '@base-ui/react/tabs';
import {
  Activity,
  Cpu,
  FileText,
  KeyRound,
  LayoutDashboard,
  Monitor,
  Moon,
  RefreshCw,
  Settings,
  Sun,
} from 'lucide-react';
import { useConsole } from '../../context/console-context';
import { cn } from '../../lib/cn';
import { useI18n, type TranslationKey } from '../../lib/i18n';
import { useTheme, type ThemeMode } from '../../lib/theme';
import type { ConsoleTab } from '../../lib/types';
import { Badge } from '../ui/badge';
import { Button } from '../ui/button';

interface TabItem {
  id: ConsoleTab;
  labelKey: TranslationKey;
  icon: typeof LayoutDashboard;
}

const NAV_TABS: readonly TabItem[] = [
  { id: 'overview', labelKey: 'navOverview', icon: LayoutDashboard },
  { id: 'credentials', labelKey: 'navCredentials', icon: KeyRound },
  { id: 'models', labelKey: 'navModels', icon: Cpu },
  { id: 'logs', labelKey: 'navLogs', icon: FileText },
  { id: 'diagnostics', labelKey: 'navDiagnostics', icon: Activity },
  { id: 'settings', labelKey: 'navSettings', icon: Settings },
];

const THEME_OPTIONS: ReadonlyArray<{ mode: ThemeMode; icon: typeof Sun; labelKey: TranslationKey }> = [
  { mode: 'light', icon: Sun, labelKey: 'themeLight' },
  { mode: 'dark', icon: Moon, labelKey: 'themeDark' },
  { mode: 'system', icon: Monitor, labelKey: 'themeSystem' },
];

export function ConsoleHeader() {
  const { state, actions } = useConsole();
  const { locale, setLocale, t } = useI18n();
  const { mode, setMode } = useTheme();

  const data = state.data;
  const creds = data?.credentials ?? [];
  const coolingOrPausedCount = creds.filter((c) => {
    const s = c.health?.state;
    return (
      s === 'cooling' ||
      s === 'quota_paused' ||
      (c.health?.cooldown_left_seconds ?? 0) > 0 ||
      Boolean(c.quota?.auto_disabled)
    );
  }).length;
  const healthyCount = creds.filter(
    (c) =>
      !c.disabled &&
      c.has_key &&
      (c.health?.cooldown_left_seconds ?? 0) <= 0 &&
      !c.quota?.auto_disabled,
  ).length;

  let statusBadge: { tone: 'ok' | 'warn' | 'bad' | 'neutral'; label: string } = {
    tone: 'neutral',
    label: '…',
  };
  if (data) {
    if (!data.configured || healthyCount === 0) {
      statusBadge = { tone: 'warn', label: t('statusSetup') };
    } else if (coolingOrPausedCount > 0) {
      statusBadge = { tone: 'warn', label: t('statusDegraded') };
    } else {
      statusBadge = { tone: 'ok', label: t('statusReady') };
    }
  }

  const transportErrors =
    (data?.transport?.counters?.first_byte_timeouts ?? 0) +
    (data?.transport?.counters?.h2_ping_failures ?? 0);

  return (
    <header className="sticky top-0 z-20 border-b border-[var(--border-default)] bg-[var(--bg-surface)]">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-zinc-950 focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-white"
      >
        {t('skipToContent')}
      </a>

      <div className="mx-auto flex h-14 max-w-7xl items-center justify-between gap-3 px-4 sm:px-6">
        <div className="flex min-w-0 items-center gap-3">
          <div
            className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-[var(--accent-border)] bg-[var(--accent-soft)] text-[var(--accent)]"
            aria-hidden="true"
          >
            <svg viewBox="0 0 24 24" className="size-4.5" fill="currentColor">
              <rect x="3" y="4" width="3.6" height="3.6" rx="0.4" />
              <rect x="17.4" y="4" width="3.6" height="3.6" rx="0.4" />
              <rect x="3" y="8.2" width="7.2" height="3.6" rx="0.4" />
              <rect x="13.8" y="8.2" width="7.2" height="3.6" rx="0.4" />
              <rect x="3" y="12.4" width="18" height="3.6" rx="0.4" />
              <rect x="3" y="16.6" width="3.6" height="3.6" rx="0.4" />
              <rect x="10.2" y="16.6" width="3.6" height="3.6" rx="0.4" />
              <rect x="17.4" y="16.6" width="3.6" height="3.6" rx="0.4" />
            </svg>
          </div>

          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <h1 className="truncate text-sm font-semibold text-[var(--text-primary)] leading-none" translate="no">
                Mistral
              </h1>
              {data ? (
                <Badge tone={statusBadge.tone} dot>
                  {statusBadge.label}
                </Badge>
              ) : null}
              {data?.version ? (
                <span
                  translate="no"
                  className="hidden sm:inline-flex items-center rounded-md border border-[var(--border-default)] bg-[var(--bg-subtle)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--text-muted)] tabular-nums"
                >
                  v{data.version}
                </span>
              ) : null}
            </div>
            <p className="mt-0.5 hidden truncate text-xs text-[var(--text-muted)] sm:block">
              {t('brandSubtitle')}
            </p>
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button
            variant="secondary"
            size="icon"
            onClick={() => void actions.refreshState(false)}
            disabled={state.refreshing || state.authMissing}
            aria-label={state.refreshing ? t('refreshing') : t('refresh')}
            title={state.refreshing ? t('refreshing') : t('refresh')}
          >
            <RefreshCw
              className={cn('size-3.5', state.refreshing && 'animate-spin')}
              aria-hidden="true"
            />
          </Button>

          <div
            role="group"
            aria-label={t('themeLabel')}
            className="inline-flex items-center rounded-md border border-[var(--border-default)] bg-[var(--bg-subtle)] p-0.5"
          >
            {THEME_OPTIONS.map((opt) => {
              const Icon = opt.icon;
              const active = mode === opt.mode;
              return (
                <button
                  key={opt.mode}
                  type="button"
                  onClick={() => setMode(opt.mode)}
                  aria-label={t(opt.labelKey)}
                  aria-pressed={active}
                  title={t(opt.labelKey)}
                  className={cn(
                    'inline-flex size-7 items-center justify-center rounded-[5px] cursor-pointer transition-colors duration-150',
                    'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]',
                    active
                      ? 'bg-[var(--bg-surface)] text-[var(--text-primary)] shadow-2xs'
                      : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]',
                  )}
                >
                  <Icon className="size-3.5" aria-hidden="true" />
                </button>
              );
            })}
          </div>

          <div
            role="group"
            aria-label={t('languageLabel')}
            className="inline-flex items-center rounded-md border border-[var(--border-default)] bg-[var(--bg-subtle)] p-0.5"
          >
            {(['zh', 'en'] as const).map((code) => {
              const active = locale === code;
              return (
                <button
                  key={code}
                  type="button"
                  onClick={() => setLocale(code)}
                  aria-pressed={active}
                  className={cn(
                    'h-7 rounded-[5px] px-2 text-xs font-medium cursor-pointer transition-colors duration-150',
                    'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent)]',
                    active
                      ? 'bg-[var(--bg-surface)] text-[var(--text-primary)] shadow-2xs'
                      : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]',
                  )}
                >
                  {code === 'zh' ? '中文' : 'EN'}
                </button>
              );
            })}
          </div>
        </div>
      </div>

      <div className="border-t border-[var(--border-default)]">
        <div className="mx-auto max-w-7xl px-4 sm:px-6">
          <Tabs.Root
            value={state.activeTab}
            onValueChange={(value) => actions.setActiveTab(value as ConsoleTab)}
          >
            <Tabs.List
              aria-label="Mistral Console Sections"
              className="flex items-center gap-1 overflow-x-auto"
            >
              {NAV_TABS.map((item) => {
                const Icon = item.icon;
                const active = state.activeTab === item.id;
                const showWarnDot =
                  (item.id === 'credentials' && coolingOrPausedCount > 0) ||
                  (item.id === 'diagnostics' && transportErrors > 0);
                return (
                  <Tabs.Tab
                    key={item.id}
                    value={item.id}
                    className={cn(
                      'relative inline-flex h-11 shrink-0 items-center gap-2 border-b-2 px-3 text-xs sm:text-sm font-medium whitespace-nowrap cursor-pointer transition-colors duration-150',
                      'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--accent)]',
                      active
                        ? 'border-[var(--accent)] text-[var(--text-primary)]'
                        : 'border-transparent text-[var(--text-muted)] hover:border-[var(--border-strong)] hover:text-[var(--text-primary)]',
                    )}
                  >
                    <Icon
                      className={cn(
                        'size-3.5 shrink-0',
                        active ? 'text-[var(--accent)]' : 'text-[var(--text-muted)]',
                      )}
                      aria-hidden="true"
                    />
                    <span>{t(item.labelKey)}</span>
                    {showWarnDot ? (
                      <span
                        className="size-1.5 rounded-full bg-[var(--status-warn)]"
                        aria-hidden="true"
                      />
                    ) : null}
                  </Tabs.Tab>
                );
              })}
            </Tabs.List>
          </Tabs.Root>
        </div>
      </div>
    </header>
  );
}
