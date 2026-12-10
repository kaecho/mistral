export type ConsoleTab =
  | 'overview'
  | 'credentials'
  | 'models'
  | 'logs'
  | 'diagnostics'
  | 'settings';

export type EndpointMode = 'auto' | 'openai' | 'native';
export type RoutingStrategy = 'priority' | 'round-robin';
export type CredentialHealthState =
  | 'healthy'
  | 'cooling'
  | 'quota_paused'
  | 'disabled'
  | 'no_key';

export interface QuotaBudget {
  usage_percentage: number;
  initial_budget: number;
  currency?: string;
  used: number;
  remaining: number;
  payg_enabled?: boolean;
  reset_at?: string;
  exhausted?: boolean;
}

export interface QuotaView {
  plan?: string;
  scope?: string;
  applicable?: 'api' | 'vibe' | '';
  enterprise?: boolean;
  currency?: string;
  monitoring?: boolean;
  fetched_at?: string;
  age_seconds?: number;
  api?: QuotaBudget | null;
  vibe?: QuotaBudget | null;
  auto_disabled?: boolean;
  reset_at?: string;
  suspect_until?: string;
  error?: string;
}

export interface CredentialHealth {
  state?: CredentialHealthState;
  failures: number;
  cooldown_until?: string;
  cooldown_left_seconds: number;
  last_error?: string;
  last_status?: number;
  last_checked?: string;
  last_latency_ms?: number;
  successes?: number;
  total_failures?: number;
  last_success?: string;
}

export interface CredentialView {
  id: string;
  label: string;
  mask: string;
  has_key: boolean;
  disabled: boolean;
  priority: number;
  quota?: QuotaView | null;
  health?: CredentialHealth;
}

export interface ModelMapping {
  id: string;
  upstream_id: string;
  reasoning: string;
}

export interface UpstreamModel {
  id: string;
  owned_by?: string;
  created?: number;
  capabilities?: Record<string, unknown>;
}

export interface RequestLog {
  time: string;
  model: string;
  upstream?: string;
  credential?: string;
  status: number;
  ttfb_ms: number;
  duration_ms: number;
  stream?: boolean;
  billing?: string;
  attempts?: number;
  prompt_tokens?: number;
  completion_tokens?: number;
  cached_tokens?: number;
  reasoning_tokens?: number;
  tokens_per_second?: number;
  cache_hit_rate?: number;
  cache_key_source?: string;
  cache_key?: string;
  cache_affinity_source?: string;
  cache_affinity?: string;
  prefix_hash?: string;
  probe?: boolean;
  error?: string;
  endpoint?: string;
  transport?: 'direct' | 'host_bridge' | string;
  protocol?: string;
  reused_conn?: boolean;
  conn_idle_ms?: number;
  dial_ms?: number;
  wrote_request_ms?: number;
  remote_addr?: string;
  upstream_request_id?: string;
  affinity_dropped?: boolean;
  affinity_epoch?: number;
}

export interface StatusCounts {
  '2xx'?: number;
  '4xx'?: number;
  '499'?: number;
  '504'?: number;
  '5xx'?: number;
  [key: string]: number | undefined;
}

export interface ModelBreakdown {
  model: string;
  requests: number;
  errors: number;
  avg_ttfb_ms: number;
  avg_duration_ms: number;
  prompt_tokens: number;
  cached_tokens: number;
  completion_tokens: number;
}

export interface CredentialBreakdown {
  credential: string;
  requests: number;
  errors: number;
  avg_ttfb_ms: number;
}

export interface LogSummary {
  requests: number;
  success: number;
  errors: number;
  streams: number;
  prompt_tokens: number;
  completion_tokens: number;
  cached_tokens: number;
  success_rate?: number;
  avg_ttfb_ms?: number;
  avg_duration_ms?: number;
  p50_ttfb_ms?: number;
  p95_ttfb_ms?: number;
  p95_duration_ms?: number;
  tokens_per_second?: number;
  cache_hit_rate?: number;
  status_counts?: StatusCounts;
  by_model?: ModelBreakdown[];
  by_credential?: CredentialBreakdown[];
}

export interface TransportCounters {
  requests_total: number;
  direct_streams_opened: number;
  first_byte_timeouts: number;
  idle_cutoffs: number;
  downstream_cancels: number;
  upstream_retries: number;
  failovers: number;
  h2_errors: number;
  h2_ping_failures: number;
  reused_conn_timeouts: number;
  fresh_conn_timeouts: number;
  affinity_escapes: number;
  affinity_rotations?: number;
  pool_resets: number;
}

export interface TransportDiagnostics {
  mode: 'direct' | 'host_bridge' | string;
  ignore_proxy: boolean;
  chat_endpoint: string;
  endpoint_mode: EndpointMode | string;
  first_byte_seconds: number;
  first_byte_retries: number;
  affinity_rotate_on_timeout?: boolean;
  active_affinity_rotations?: number;
  stream_idle_seconds: number;
  h2_ping_interval_seconds: number;
  h2_ping_timeout_seconds: number;
  idle_conn_timeout_seconds: number;
  http2_enabled: boolean;
  host_context_done_supported: boolean;
  schema_version: number;
  counters: TransportCounters;
  last_pool_reset_at?: string;
  last_error?: string;
  last_error_at?: string;
}

export interface PublicState {
  base_url: string;
  console_url: string;
  endpoint: EndpointMode;
  chat_endpoint: string;
  routing_strategy?: RoutingStrategy;
  config_path?: string;
  schema_version?: number;
  log_retention: number;
  stream_idle_seconds: number;
  first_byte_seconds: number;
  first_byte_retries?: number;
  affinity_rotate_on_timeout?: boolean;
  h2_ping_interval_seconds?: number;
  idle_conn_timeout_seconds?: number;
  failover: boolean;
  ignore_proxy: boolean;
  cooldown_seconds: number;
  quota_monitoring: boolean;
  quota_refresh_seconds: number;
  vibe_billing: boolean;
  credentials: CredentialView[];
  models: ModelMapping[];
  active: string;
  active_label: string;
  configured: boolean;
  stats: LogSummary;
  recent: RequestLog[];
  version: string;
  transport?: TransportDiagnostics;
}

export type LogStatusFilter =
  | 'all'
  | 'success'
  | 'error'
  | '2xx'
  | '4xx'
  | '5xx'
  | '499'
  | '504';

export interface LogsQuery {
  limit?: number;
  status_class?: LogStatusFilter;
  credential?: string;
  model?: string;
  billing?: '' | 'vibe' | 'api';
  include_probes?: boolean;
  query?: string;
}

export interface LogsResponse {
  logs: RequestLog[];
  summary: LogSummary;
  total_stored?: number;
  total_matched?: number;
  filters_available?: {
    models: string[];
    credentials: string[];
  };
}

export interface ClearLogsResponse {
  ok: boolean;
  cleared: number;
}

export interface TestCredentialResponse {
  ok: boolean;
  status?: number;
  duration_ms?: number;
  model_count?: number;
  models?: string[];
  credential_id?: string;
  credential_label?: string;
  warning?: string;
  error?: string;
}

export interface FetchModelsResponse {
  ok: boolean;
  status?: number;
  duration_ms?: number;
  models?: UpstreamModel[];
  credential_id?: string;
  credential_label?: string;
  error?: string;
}

export interface TestModelResponse {
  ok: boolean;
  status?: number;
  duration_ms?: number;
  ttfb_ms?: number;
  model?: string;
  upstream_id?: string;
  credential_id?: string;
  credential_label?: string;
  endpoint?: string;
  billing?: string;
  reasoning_effort?: string;
  reply?: string;
  reasoning?: string;
  prompt_tokens?: number;
  completion_tokens?: number;
  cached_tokens?: number;
  error?: string;
}

export interface EndpointProbe {
  target: 'models' | 'billing' | 'console' | string;
  url: string;
  ok: boolean;
  status: number;
  duration_ms: number;
  protocol?: string;
  error?: string;
  skipped?: boolean;
}

export interface DiagnosticsResponse {
  ok: boolean;
  transport: TransportDiagnostics;
  probes?: EndpointProbe[];
}

export interface ExportConfigResponse {
  ok: boolean;
  format: 'yaml' | 'json' | string;
  content: string;
  config_path?: string;
  valid?: boolean;
  warnings?: string[];
}

export interface ValidateConfigResponse {
  ok: boolean;
  valid: boolean;
  errors: string[];
  warnings: string[];
}

export interface SettingsUpdatePayload {
  base_url?: string;
  console_url?: string;
  endpoint?: EndpointMode;
  routing_strategy?: RoutingStrategy;
  log_retention?: number;
  stream_idle_seconds?: number;
  first_byte_seconds?: number;
  first_byte_retries?: number;
  affinity_rotate_on_timeout?: boolean;
  h2_ping_interval_seconds?: number;
  idle_conn_timeout_seconds?: number;
  failover?: boolean;
  ignore_proxy?: boolean;
  cooldown_seconds?: number;
  quota_monitoring?: boolean;
  quota_refresh_seconds?: number;
  vibe_billing?: boolean;
}
