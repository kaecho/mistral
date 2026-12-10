import { resolveManagementKey } from './auth';
import type {
  ClearLogsResponse,
  DiagnosticsResponse,
  ExportConfigResponse,
  FetchModelsResponse,
  LogsQuery,
  LogsResponse,
  PublicState,
  SettingsUpdatePayload,
  TestCredentialResponse,
  TestModelResponse,
  ValidateConfigResponse,
} from './types';

export const MANAGEMENT_API_PATH = '/v0/management/mistral/api';

export class ManagementApiError extends Error {
  readonly status: number;
  readonly isAuthMissing: boolean;

  constructor(message: string, status = 0, isAuthMissing = false) {
    super(message);
    this.name = 'ManagementApiError';
    this.status = status;
    this.isAuthMissing = isAuthMissing;
  }
}

export interface ApiClientOptions {
  endpoint?: string;
  getKey?: () => string;
  fetchImpl?: typeof fetch;
}

export interface ManagementClient {
  getKey(): string;
  refreshKey(): string;
  getState(): Promise<PublicState>;
  getLogs(query?: LogsQuery): Promise<LogsResponse>;
  clearLogs(): Promise<ClearLogsResponse>;
  refreshQuota(id?: string): Promise<PublicState>;
  putCredential(payload: {
    id?: string;
    label?: string;
    api_key?: string;
    disabled?: boolean;
    priority?: number;
  }): Promise<PublicState>;
  deleteCredential(id: string): Promise<PublicState>;
  resetCooldown(id?: string): Promise<PublicState>;
  testCredential(id?: string): Promise<TestCredentialResponse>;
  putModel(payload: {
    id: string;
    original_id?: string;
    upstream_id: string;
    reasoning?: string;
  }): Promise<PublicState>;
  putModels(
    items: Array<{ id: string; upstream_id: string; reasoning?: string }>,
  ): Promise<PublicState>;
  deleteModel(id: string): Promise<PublicState>;
  fetchModels(credentialId?: string): Promise<FetchModelsResponse>;
  testModel(payload: {
    id: string;
    credential_id?: string;
    prompt?: string;
    system_prompt?: string;
    reasoning?: string;
    max_tokens?: number;
  }): Promise<TestModelResponse>;
  putSettings(payload: SettingsUpdatePayload): Promise<PublicState>;
  validateConfig(payload?: SettingsUpdatePayload): Promise<ValidateConfigResponse>;
  exportConfig(format?: 'yaml' | 'json'): Promise<ExportConfigResponse>;
  getDiagnostics(options?: {
    probe?: boolean;
    credential_id?: string;
  }): Promise<DiagnosticsResponse>;
  resetTransport(): Promise<DiagnosticsResponse>;
}

export function createManagementClient(options: ApiClientOptions = {}): ManagementClient {
  const endpoint = options.endpoint ?? MANAGEMENT_API_PATH;
  const fetchFn = options.fetchImpl ?? ((...args: Parameters<typeof fetch>) => fetch(...args));
  const resolveKey = options.getKey ?? (() => resolveManagementKey());

  let cachedKey = resolveKey();

  const getKey = (): string => {
    if (!cachedKey) {
      cachedKey = resolveKey();
    }
    return cachedKey;
  };

  const refreshKey = (): string => {
    cachedKey = resolveKey();
    return cachedKey;
  };

  async function request<T>(body: Record<string, unknown>): Promise<T> {
    const key = getKey();
    if (!key) {
      throw new ManagementApiError('missing management session', 401, true);
    }

    const response = await fetchFn(endpoint, {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        authorization: `Bearer ${key}`,
      },
      body: JSON.stringify(body),
    });

    const text = await response.text();
    let parsed: Record<string, unknown> | null = null;
    try {
      parsed = text ? (JSON.parse(text) as Record<string, unknown>) : null;
    } catch {
      parsed = null;
    }

    if (!response.ok) {
      const serverMsg =
        parsed && typeof parsed.error === 'string'
          ? parsed.error
          : parsed && typeof parsed.message === 'string'
            ? parsed.message
            : text || response.statusText;
      throw new ManagementApiError(
        `${response.status} ${serverMsg}`.trim(),
        response.status,
        response.status === 401 || response.status === 403,
      );
    }

    if (parsed && typeof parsed.error === 'string' && parsed.ok !== false) {
      throw new ManagementApiError(parsed.error, response.status, false);
    }

    return parsed as T;
  }

  return {
    getKey,
    refreshKey,
    getState: () => request<PublicState>({ action: 'state' }),
    getLogs: (query = {}) => request<LogsResponse>({ action: 'logs', ...query }),
    clearLogs: () => request<ClearLogsResponse>({ action: 'clear-logs' }),
    refreshQuota: (id) =>
      request<PublicState>(id ? { action: 'quota', id } : { action: 'quota' }),
    putCredential: (payload) => request<PublicState>({ action: 'put-credential', ...payload }),
    deleteCredential: (id) => request<PublicState>({ action: 'delete-credential', id }),
    resetCooldown: (id) =>
      request<PublicState>(id ? { action: 'reset-cooldown', id } : { action: 'reset-cooldown' }),
    testCredential: (id) =>
      request<TestCredentialResponse>(
        id ? { action: 'test-credential', id } : { action: 'test-credential' },
      ),
    putModel: (payload) => request<PublicState>({ action: 'put-model', ...payload }),
    putModels: (items) => request<PublicState>({ action: 'put-models', items }),
    deleteModel: (id) => request<PublicState>({ action: 'delete-model', id }),
    fetchModels: (credentialId) =>
      request<FetchModelsResponse>(
        credentialId
          ? { action: 'fetch-models', credential_id: credentialId }
          : { action: 'fetch-models' },
      ),
    testModel: (payload) => request<TestModelResponse>({ action: 'test-model', ...payload }),
    putSettings: (payload) => request<PublicState>({ action: 'put-settings', ...payload }),
    validateConfig: (payload = {}) =>
      request<ValidateConfigResponse>({ action: 'validate-config', ...payload }),
    exportConfig: (format = 'yaml') =>
      request<ExportConfigResponse>({ action: 'export-config', format }),
    getDiagnostics: (opts = {}) => request<DiagnosticsResponse>({ action: 'diagnostics', ...opts }),
    resetTransport: () => request<DiagnosticsResponse>({ action: 'reset-transport' }),
  };
}
