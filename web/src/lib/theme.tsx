import { createContext, use, useCallback, useEffect, useState, type ReactNode } from 'react';

export type ThemeMode = 'system' | 'light' | 'dark';
export type ResolvedTheme = 'light' | 'dark';

const THEME_STORAGE_KEY = 'mistral-console-theme';

function detectHostDark(): boolean | null {
  try {
    if (window.parent && window.parent !== window) {
      const pDoc = window.parent.document.documentElement;
      const attr = (pDoc.getAttribute('data-theme') || '').toLowerCase();
      if (attr === 'dark' || pDoc.classList.contains('dark')) return true;
      if (attr === 'light' || pDoc.classList.contains('light')) return false;
    }
  } catch {
    // ignore cross-origin parent
  }
  try {
    const cpaTheme = (localStorage.getItem('cli-proxy-theme') || '').toLowerCase();
    if (cpaTheme.includes('dark')) return true;
    if (cpaTheme.includes('light')) return false;
  } catch {
    // ignore storage errors
  }
  return null;
}

function resolveTheme(mode: ThemeMode): ResolvedTheme {
  if (mode === 'light' || mode === 'dark') return mode;
  const hostDark = detectHostDark();
  if (hostDark !== null) return hostDark ? 'dark' : 'light';
  if (typeof window !== 'undefined' && window.matchMedia) {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  return 'light';
}

function readStoredMode(): ThemeMode {
  try {
    const raw = localStorage.getItem(THEME_STORAGE_KEY);
    if (raw === 'light' || raw === 'dark' || raw === 'system') return raw;
  } catch {
    // ignore
  }
  return 'system';
}

interface ThemeContextValue {
  mode: ThemeMode;
  resolved: ResolvedTheme;
  setMode: (next: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setModeState] = useState<ThemeMode>(readStoredMode);
  const [resolved, setResolved] = useState<ResolvedTheme>(() => resolveTheme(readStoredMode()));

  useEffect(() => {
    const apply = (nextResolved: ResolvedTheme) => {
      setResolved(nextResolved);
      const root = document.documentElement;
      root.classList.toggle('dark', nextResolved === 'dark');
      root.setAttribute('data-theme', nextResolved);
      root.style.colorScheme = nextResolved;
      const meta = document.getElementById('theme-color-meta');
      if (meta) {
        meta.setAttribute('content', nextResolved === 'dark' ? '#09090b' : '#fafafa');
      }
    };

    apply(resolveTheme(mode));

    if (mode !== 'system') return;

    const mql = window.matchMedia?.('(prefers-color-scheme: dark)');
    const onChange = () => apply(resolveTheme('system'));
    mql?.addEventListener('change', onChange);
    window.addEventListener('storage', onChange);

    let observer: MutationObserver | null = null;
    try {
      if (window.parent && window.parent !== window) {
        observer = new MutationObserver(onChange);
        observer.observe(window.parent.document.documentElement, {
          attributes: true,
          attributeFilter: ['class', 'data-theme'],
        });
      }
    } catch {
      // ignore cross-origin parent
    }

    return () => {
      mql?.removeEventListener('change', onChange);
      window.removeEventListener('storage', onChange);
      observer?.disconnect();
    };
  }, [mode]);

  const setMode = useCallback((next: ThemeMode) => {
    setModeState(next);
    try {
      localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // ignore
    }
  }, []);

  return <ThemeContext value={{ mode, resolved, setMode }}>{children}</ThemeContext>;
}

export function useTheme(): ThemeContextValue {
  const ctx = use(ThemeContext);
  if (!ctx) throw new Error('useTheme must be used within ThemeProvider');
  return ctx;
}
