const AUTH_STORAGE_KEY = 'cli-proxy-auth';
const MAX_FIBER_NODES = 8000;
const MAX_HOOKS_PER_FIBER = 60;

export interface AuthPayload {
  managementKey?: string;
  state?: {
    managementKey?: string;
  };
}

export interface DecodeAuthOptions {
  host?: string;
  userAgent?: string;
}

/**
 * Decodes CPA WebUI's persisted `localStorage['cli-proxy-auth']` payload.
 * Supports:
 * - Plain JSON
 * - `enc::v2::` with both masks (`cli-proxy-api-webui::secure-storage|<host>` and `...|v2|<host>`)
 * - `enc::v1::` with userAgent (`cli-proxy-api-webui::secure-storage|<host>|<userAgent>`)
 */
export function decodeAuth(
  raw: string | null | undefined,
  options?: DecodeAuthOptions,
): AuthPayload | null {
  if (!raw) return null;

  const isV2 = raw.startsWith('enc::v2::');
  const isV1 = raw.startsWith('enc::v1::');
  if (!isV2 && !isV1) {
    try {
      return JSON.parse(raw) as AuthPayload;
    } catch {
      return null;
    }
  }

  const host = options?.host ?? (typeof location !== 'undefined' ? location.host : '');
  const userAgent =
    options?.userAgent ?? (typeof navigator !== 'undefined' ? navigator.userAgent : '');

  const masks = isV1
    ? [`cli-proxy-api-webui::secure-storage|${host}|${userAgent}`]
    : [
        `cli-proxy-api-webui::secure-storage|${host}`,
        `cli-proxy-api-webui::secure-storage|v2|${host}`,
      ];

  let binary = '';
  try {
    binary = atob(raw.slice(9));
  } catch {
    return null;
  }

  const encoder = new TextEncoder();
  const decoder = new TextDecoder();

  for (const maskStr of masks) {
    try {
      const mask = encoder.encode(maskStr);
      if (mask.length === 0) continue;
      const out = new Uint8Array(binary.length);
      for (let i = 0; i < binary.length; i++) {
        out[i] = binary.charCodeAt(i) ^ (mask[i % mask.length] ?? 0);
      }
      return JSON.parse(decoder.decode(out)) as AuthPayload;
    } catch {
      // Try next mask candidate
    }
  }
  return null;
}

export function readPanelKey(
  storage: Pick<Storage, 'getItem'> | null = typeof localStorage !== 'undefined'
    ? localStorage
    : null,
  options?: DecodeAuthOptions,
): string {
  if (!storage) return '';
  try {
    const parsed = decodeAuth(storage.getItem(AUTH_STORAGE_KEY), options);
    const state = parsed?.state ?? parsed;
    return typeof state?.managementKey === 'string' ? state.managementKey.trim() : '';
  } catch {
    return '';
  }
}

interface FiberLike {
  memoizedState?: unknown;
  child?: FiberLike | null;
  sibling?: FiberLike | null;
  current?: FiberLike | null;
}

interface HookLike {
  memoizedState?: unknown;
  baseState?: unknown;
  queue?: {
    value?: unknown;
    getSnapshot?: () => unknown;
  } | null;
  next?: HookLike | null;
}

/**
 * Fallback for when CPA WebUI "remember password" is off and the management key
 * lives only in the same-origin parent React fiber tree's hook/store snapshots.
 */
export function readParentKey(win: Window = window): string {
  try {
    if (!win.parent || win.parent === win) return '';
    const root = win.parent.document.getElementById('root') as
      | (HTMLElement & Record<string, unknown>)
      | null;
    if (!root) return '';

    const prop = Object.getOwnPropertyNames(root).find(
      (name) => name.startsWith('__reactContainer') || name.startsWith('__reactFiber'),
    );
    if (!prop) return '';

    const seen = new Set<unknown>();
    let found = '';
    let nodes = 0;

    const consider = (value: unknown): void => {
      if (
        !found &&
        value &&
        typeof value === 'object' &&
        'managementKey' in value &&
        typeof (value as { managementKey: unknown }).managementKey === 'string'
      ) {
        const trimmed = (value as { managementKey: string }).managementKey.trim();
        if (trimmed) {
          found = trimmed;
        }
      }
    };

    const walk = (node: FiberLike | null | undefined): void => {
      if (!node || found || typeof node !== 'object' || seen.has(node) || nodes > MAX_FIBER_NODES) {
        return;
      }
      seen.add(node);
      nodes++;

      consider(node.memoizedState);

      let hook = node.memoizedState as HookLike | null | undefined;
      for (let i = 0; hook && typeof hook === 'object' && i < MAX_HOOKS_PER_FIBER; i++) {
        consider(hook.memoizedState);
        consider(hook.baseState);

        if (hook.memoizedState && typeof hook.memoizedState === 'object') {
          const ms = hook.memoizedState as { value?: unknown; getSnapshot?: () => unknown };
          consider(ms.value);
          if (typeof ms.getSnapshot === 'function') {
            try {
              consider(ms.getSnapshot());
            } catch {
              // Ignore hostile/invalid snapshot getters
            }
          }
        }

        if (hook.queue && typeof hook.queue === 'object') {
          consider(hook.queue.value);
          if (typeof hook.queue.getSnapshot === 'function') {
            try {
              consider(hook.queue.getSnapshot());
            } catch {
              // Ignore hostile/invalid snapshot getters
            }
          }
        }

        hook = hook.next;
      }

      walk(node.child);
      walk(node.sibling);
    };

    const container = root[prop] as FiberLike | null | undefined;
    walk(container?.current ?? container);
    return found;
  } catch {
    return '';
  }
}

export function resolveManagementKey(win: Window = window): string {
  return readPanelKey() || readParentKey(win);
}
