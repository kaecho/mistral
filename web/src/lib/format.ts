export type Locale = 'zh' | 'en';

function intlLocale(locale: Locale): string {
  return locale === 'en' ? 'en-US' : 'zh-CN';
}

const numberFormatters = new Map<string, Intl.NumberFormat>();
const compactFormatters = new Map<string, Intl.NumberFormat>();
const dateTimeFormatters = new Map<string, Intl.DateTimeFormat>();

function getNumberFormatter(locale: Locale, maxFractionDigits = 0): Intl.NumberFormat {
  const key = `${locale}:${maxFractionDigits}`;
  let fmt = numberFormatters.get(key);
  if (!fmt) {
    fmt = new Intl.NumberFormat(intlLocale(locale), {
      maximumFractionDigits: maxFractionDigits,
    });
    numberFormatters.set(key, fmt);
  }
  return fmt;
}

function getCompactFormatter(locale: Locale): Intl.NumberFormat {
  let fmt = compactFormatters.get(locale);
  if (!fmt) {
    fmt = new Intl.NumberFormat(intlLocale(locale), {
      notation: 'compact',
      maximumFractionDigits: 1,
    });
    compactFormatters.set(locale, fmt);
  }
  return fmt;
}

function getDateTimeFormatter(
  locale: Locale,
  variant: 'full' | 'short' | 'time',
): Intl.DateTimeFormat {
  const key = `${locale}:${variant}`;
  let fmt = dateTimeFormatters.get(key);
  if (!fmt) {
    const options: Intl.DateTimeFormatOptions =
      variant === 'full'
        ? {
            year: 'numeric',
            month: '2-digit',
            day: '2-digit',
            hour: '2-digit',
            minute: '2-digit',
            second: '2-digit',
            hour12: false,
          }
        : variant === 'short'
          ? {
              month: '2-digit',
              day: '2-digit',
              hour: '2-digit',
              minute: '2-digit',
              hour12: false,
            }
          : {
              month: '2-digit',
              day: '2-digit',
              hour: '2-digit',
              minute: '2-digit',
              second: '2-digit',
              hour12: false,
            };
    fmt = new Intl.DateTimeFormat(intlLocale(locale), options);
    dateTimeFormatters.set(key, fmt);
  }
  return fmt;
}

export function formatNumber(value: number | undefined | null, locale: Locale): string {
  const n = Number(value ?? 0);
  if (!Number.isFinite(n)) return '—';
  return getNumberFormatter(locale, 0).format(n);
}

export function formatTokenCount(value: number | undefined | null, locale: Locale): string {
  const n = Number(value ?? 0);
  if (!Number.isFinite(n) || n <= 0) return '—';
  return getNumberFormatter(locale, 0).format(n);
}

export function formatCompact(value: number | undefined | null, locale: Locale): string {
  const n = Number(value ?? 0);
  if (!Number.isFinite(n)) return '—';
  if (n < 1000) return getNumberFormatter(locale, 0).format(n);
  return getCompactFormatter(locale).format(n);
}

export function formatCompactTokens(value: number | undefined | null, locale: Locale): string {
  const n = Number(value ?? 0);
  if (!Number.isFinite(n) || n <= 0) return '—';
  return formatCompact(n, locale);
}

export function formatPercent(
  ratio: number | undefined | null,
  locale: Locale,
  digits = 1,
): string {
  if (ratio === undefined || ratio === null || !Number.isFinite(ratio)) return '—';
  const clamped = ratio * 100;
  return `${getNumberFormatter(locale, digits).format(clamped)}%`;
}

export function formatUsagePercent(percentValue: number | undefined | null): string {
  const n = Number(percentValue ?? 0);
  if (!Number.isFinite(n) || n <= 0) return '0%';
  if (n >= 100) return '100%';
  return `${n.toFixed(1)}%`;
}

export function formatCurrency(
  amount: number | undefined | null,
  currency: string | undefined,
  locale: Locale,
): string {
  const n = Number(amount ?? 0);
  if (!Number.isFinite(n)) return '—';
  const code = (currency ?? '').trim().toUpperCase();
  if (code && code.length === 3) {
    try {
      return new Intl.NumberFormat(intlLocale(locale), {
        style: 'currency',
        currency: code,
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      }).format(n);
    } catch {
      // Fallback for non-ISO codes
    }
  }
  return `${code ? `${code} ` : ''}${n.toFixed(2)}`;
}

export function formatDurationMs(ms: number | undefined | null): string {
  const n = Number(ms ?? 0);
  if (!Number.isFinite(n) || n <= 0) return '—';
  if (n < 1000) return `${Math.round(n)}ms`;
  return `${(n / 1000).toFixed(n >= 10000 ? 1 : 2)}s`;
}

export function formatTimestamp(
  iso: string | undefined | null,
  locale: Locale,
  variant: 'full' | 'short' | 'time' = 'time',
): string {
  if (!iso) return '—';
  const parsed = Date.parse(iso);
  if (Number.isNaN(parsed)) return iso;
  return getDateTimeFormatter(locale, variant).format(new Date(parsed));
}

export function getStatusTone(status: number): 'ok' | 'warn' | 'bad' {
  if (status >= 200 && status < 400) return 'ok';
  if (status === 499 || status === 429) return 'warn';
  return 'bad';
}

export function computeDaysUntil(iso: string | undefined | null): number | null {
  if (!iso) return null;
  const target = Date.parse(iso);
  if (Number.isNaN(target)) return null;
  const diff = Math.ceil((target - Date.now()) / 86_400_000);
  return diff > 0 ? diff : 0;
}
