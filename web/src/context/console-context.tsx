import {
  createContext,
  startTransition,
  use,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { createManagementClient, ManagementApiError, type ManagementClient } from '../lib/api';
import type { ConsoleTab, PublicState, RequestLog } from '../lib/types';

const VALID_TABS: readonly ConsoleTab[] = [
  'overview',
  'credentials',
  'models',
  'logs',
  'diagnostics',
  'settings',
];

function readTabFromUrl(): ConsoleTab {
  try {
    const params = new URLSearchParams(window.location.search);
    const q = params.get('tab');
    if (q && (VALID_TABS as readonly string[]).includes(q)) {
      return q as ConsoleTab;
    }
    const h = window.location.hash.replace(/^#/, '');
    if (h && (VALID_TABS as readonly string[]).includes(h)) {
      return h as ConsoleTab;
    }
  } catch {
    // ignore URL errors
  }
  return 'overview';
}

function writeTabToUrl(tab: ConsoleTab): void {
  try {
    const url = new URL(window.location.href);
    if (tab === 'overview') {
      url.searchParams.delete('tab');
    } else {
      url.searchParams.set('tab', tab);
    }
    window.history.replaceState(null, '', url.toString());
  } catch {
    // ignore history errors inside sandboxed iframes
  }
}

export interface ToastMessage {
  id: number;
  text: string;
  tone: 'neutral' | 'ok' | 'bad';
}

export interface ConsoleState {
  data: PublicState | null;
  loading: boolean;
  refreshing: boolean;
  authMissing: boolean;
  loadError: string;
  activeTab: ConsoleTab;
  selectedLog: RequestLog | null;
  toast: ToastMessage | null;
  quotaBusy: boolean;
}

export interface ConsoleActions {
  setActiveTab: (tab: ConsoleTab) => void;
  refreshState: (silent?: boolean) => Promise<void>;
  retryAuth: () => Promise<void>;
  applyState: (next: PublicState) => void;
  refreshQuota: (id?: string, successMsg?: string) => Promise<void>;
  openLogInspector: (entry: RequestLog) => void;
  closeLogInspector: () => void;
  notify: (text: string, tone?: ToastMessage['tone']) => void;
  clearToast: () => void;
  pausePolling: (paused: boolean) => void;
}

export interface ConsoleMeta {
  client: ManagementClient;
}

export interface ConsoleContextValue {
  state: ConsoleState;
  actions: ConsoleActions;
  meta: ConsoleMeta;
}

const ConsoleContext = createContext<ConsoleContextValue | null>(null);

export function ConsoleProvider({
  children,
  client: providedClient,
}: {
  children: ReactNode;
  client?: ManagementClient;
}) {
  const client = useMemo(() => providedClient ?? createManagementClient(), [providedClient]);

  const [data, setData] = useState<PublicState | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [authMissing, setAuthMissing] = useState(() => !client.getKey());
  const [loadError, setLoadError] = useState('');
  const [activeTab, setActiveTabState] = useState<ConsoleTab>(readTabFromUrl);
  const [selectedLog, setSelectedLog] = useState<RequestLog | null>(null);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const [quotaBusy, setQuotaBusy] = useState(false);

  const pollPausedRef = useRef(false);
  const quotaBusyRef = useRef(false);
  const initialQuotaPulledRef = useRef(false);
  const toastTimerRef = useRef<number | null>(null);
  const toastIdRef = useRef(0);

  const notify = useCallback((text: string, tone: ToastMessage['tone'] = 'neutral') => {
    toastIdRef.current += 1;
    setToast({ id: toastIdRef.current, text, tone });
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current);
    }
    toastTimerRef.current = window.setTimeout(() => {
      setToast(null);
      toastTimerRef.current = null;
    }, 4500);
  }, []);

  const clearToast = useCallback(() => {
    if (toastTimerRef.current !== null) {
      window.clearTimeout(toastTimerRef.current);
      toastTimerRef.current = null;
    }
    setToast(null);
  }, []);

  const pausePolling = useCallback((paused: boolean) => {
    pollPausedRef.current = paused;
  }, []);

  const setActiveTab = useCallback((tab: ConsoleTab) => {
    startTransition(() => {
      setActiveTabState(tab);
    });
    writeTabToUrl(tab);
  }, []);

  const applyState = useCallback((next: PublicState) => {
    setData(next);
    setAuthMissing(false);
    setLoadError('');
  }, []);

  const refreshQuota = useCallback(
    async (id?: string, successMsg?: string) => {
      if (quotaBusyRef.current) return;
      quotaBusyRef.current = true;
      setQuotaBusy(true);
      try {
        const next = await client.refreshQuota(id);
        setData(next);
        if (successMsg) {
          notify(successMsg, 'ok');
        }
      } catch (err) {
        notify(err instanceof Error ? err.message : String(err), 'bad');
      } finally {
        quotaBusyRef.current = false;
        setQuotaBusy(false);
      }
    },
    [client, notify],
  );

  const refreshState = useCallback(
    async (silent = false) => {
      if (!silent) setRefreshing(true);
      try {
        const next = await client.getState();
        setData(next);
        setAuthMissing(false);
        setLoadError('');

        if (
          !initialQuotaPulledRef.current &&
          next.quota_monitoring &&
          (next.credentials ?? []).some((c) => c.has_key && !c.quota)
        ) {
          initialQuotaPulledRef.current = true;
          void refreshQuota();
        }
      } catch (err) {
        if (err instanceof ManagementApiError && err.isAuthMissing) {
          setAuthMissing(true);
          setLoadError('');
        } else {
          const message = err instanceof Error ? err.message : String(err);
          setLoadError(message);
          if (!silent) {
            notify(message, 'bad');
          }
        }
      } finally {
        setLoading(false);
        if (!silent) setRefreshing(false);
      }
    },
    [client, notify, refreshQuota],
  );

  const retryAuth = useCallback(async () => {
    const key = client.refreshKey();
    if (!key) {
      setAuthMissing(true);
      setLoading(false);
      return;
    }
    setAuthMissing(false);
    setLoading(true);
    await refreshState(false);
  }, [client, refreshState]);

  useEffect(() => {
    void refreshState(false);
    return () => {
      if (toastTimerRef.current !== null) {
        window.clearTimeout(toastTimerRef.current);
      }
    };
  }, [refreshState]);

  useEffect(() => {
    const onPopState = () => setActiveTabState(readTabFromUrl());
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.hidden || pollPausedRef.current || quotaBusyRef.current || authMissing) {
        return;
      }
      const active = document.activeElement;
      if (active && (active.tagName === 'INPUT' || active.tagName === 'SELECT' || active.tagName === 'TEXTAREA')) {
        return;
      }
      void refreshState(true);
    }, 30_000);
    return () => window.clearInterval(timer);
  }, [authMissing, refreshState]);

  const openLogInspector = useCallback((entry: RequestLog) => {
    setSelectedLog(entry);
  }, []);

  const closeLogInspector = useCallback(() => {
    setSelectedLog(null);
  }, []);

  const value = useMemo<ConsoleContextValue>(
    () => ({
      state: {
        data,
        loading,
        refreshing,
        authMissing,
        loadError,
        activeTab,
        selectedLog,
        toast,
        quotaBusy,
      },
      actions: {
        setActiveTab,
        refreshState,
        retryAuth,
        applyState,
        refreshQuota,
        openLogInspector,
        closeLogInspector,
        notify,
        clearToast,
        pausePolling,
      },
      meta: { client },
    }),
    [
      data,
      loading,
      refreshing,
      authMissing,
      loadError,
      activeTab,
      selectedLog,
      toast,
      quotaBusy,
      setActiveTab,
      refreshState,
      retryAuth,
      applyState,
      refreshQuota,
      openLogInspector,
      closeLogInspector,
      notify,
      clearToast,
      pausePolling,
      client,
    ],
  );

  return <ConsoleContext value={value}>{children}</ConsoleContext>;
}

export function useConsole(): ConsoleContextValue {
  const ctx = use(ConsoleContext);
  if (!ctx) throw new Error('useConsole must be used within ConsoleProvider');
  return ctx;
}
