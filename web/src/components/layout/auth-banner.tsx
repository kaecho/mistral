import { KeyRound, RefreshCw } from 'lucide-react';
import { useConsole } from '../../context/console-context';
import { useI18n } from '../../lib/i18n';
import { Button } from '../ui/button';

export function AuthBanner() {
  const { actions, state } = useConsole();
  const { t } = useI18n();

  return (
    <div
      role="alert"
      className="mx-auto my-10 max-w-xl rounded-xl border border-[var(--status-warn-border)] bg-[var(--bg-surface)] p-6"
    >
      <div className="flex items-start gap-3.5">
        <div
          className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-[var(--status-warn-border)] bg-[var(--status-warn-bg)] text-[var(--status-warn)]"
          aria-hidden="true"
        >
          <KeyRound className="size-5" />
        </div>
        <div className="min-w-0 flex-1">
          <h2 className="text-base font-semibold text-[var(--text-primary)] text-balance">
            {t('authMissingTitle')}
          </h2>
          <p className="mt-1.5 text-sm text-[var(--text-secondary)] text-pretty">
            {t('authMissingBody')}
          </p>
          <div className="mt-4">
            <Button
              variant="primary"
              size="sm"
              loading={state.refreshing}
              onClick={() => void actions.retryAuth()}
            >
              <RefreshCw className="size-3.5" aria-hidden="true" />
              {t('authRetry')}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
