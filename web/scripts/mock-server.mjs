import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = dirname(fileURLToPath(import.meta.url));
const DIST_HTML = resolve(__dirname, '../dist/index.html');
const PORT = Number(process.env.PORT || 4179);
const EXPECTED_KEY = process.env.CPA_KEY || 'cpa-demo-management-key-2026';

const now = Date.now();
const minsAgo = (m) => new Date(now - m * 60_000).toISOString();
const daysFromNow = (d) => new Date(now + d * 86_400_000).toISOString();

let state = {
  base_url: 'https://api.mistral.ai/v1',
  console_url: 'https://console.mistral.ai',
  endpoint: 'auto',
  chat_endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
  routing_strategy: 'priority',
  config_path: '/opt/CLIProxyAPI/config.yaml',
  schema_version: 11,
  log_retention: 500,
  stream_idle_seconds: 300,
  first_byte_seconds: 90,
  first_byte_retries: 1,
  affinity_rotate_on_timeout: false,
  h2_ping_interval_seconds: 15,
  idle_conn_timeout_seconds: 45,
  failover: true,
  ignore_proxy: true,
  cooldown_seconds: 60,
  quota_monitoring: true,
  quota_refresh_seconds: 600,
  vibe_billing: true,
  version: '0.8.0',
  credentials: [
    {
      id: 's1',
      label: 'Primary EDU Vibe',
      mask: '****9f4a',
      has_key: true,
      disabled: false,
      priority: 20,
      health: {
        state: 'healthy',
        failures: 0,
        cooldown_until: '',
        cooldown_left_seconds: 0,
        last_error: '',
        last_status: 200,
        last_checked: minsAgo(4),
        last_latency_ms: 214,
        successes: 260,
        total_failures: 3,
        last_success: minsAgo(1),
      },
      quota: {
        plan: 'EDU',
        scope: 'CHAT',
        applicable: 'vibe',
        enterprise: false,
        currency: 'USD',
        monitoring: true,
        fetched_at: minsAgo(3),
        age_seconds: 185,
        auto_disabled: false,
        reset_at: daysFromNow(18),
        api: {
          usage_percentage: 28.8,
          initial_budget: 15.0,
          currency: 'USD',
          used: 4.32,
          remaining: 10.68,
          payg_enabled: false,
          reset_at: daysFromNow(18),
          exhausted: false,
        },
        vibe: {
          usage_percentage: 15.6,
          initial_budget: 150.0,
          currency: 'USD',
          used: 23.4,
          remaining: 126.6,
          payg_enabled: false,
          reset_at: daysFromNow(18),
          exhausted: false,
        },
      },
    },
    {
      id: 'vibe-eu-2',
      label: 'Failover Pro EU',
      mask: '****7c12',
      has_key: true,
      disabled: false,
      priority: 10,
      health: {
        state: 'cooling',
        failures: 1,
        cooldown_until: new Date(now + 42_000).toISOString(),
        cooldown_left_seconds: 42,
        last_error: 'HTTP 429: Requests rate limit exceeded for workspace tier',
        last_status: 429,
        last_checked: minsAgo(9),
        last_latency_ms: 318,
        successes: 84,
        total_failures: 4,
        last_success: minsAgo(14),
      },
      quota: {
        plan: 'PRO',
        scope: 'MISTRAL_CODE',
        applicable: 'vibe',
        enterprise: false,
        currency: 'EUR',
        monitoring: true,
        fetched_at: minsAgo(5),
        age_seconds: 302,
        auto_disabled: false,
        reset_at: daysFromNow(12),
        api: {
          usage_percentage: 12.0,
          initial_budget: 15.0,
          currency: 'EUR',
          used: 1.8,
          remaining: 13.2,
          payg_enabled: true,
          reset_at: daysFromNow(12),
          exhausted: false,
        },
        vibe: {
          usage_percentage: 64.2,
          initial_budget: 150.0,
          currency: 'EUR',
          used: 96.3,
          remaining: 53.7,
          payg_enabled: false,
          reset_at: daysFromNow(12),
          exhausted: false,
        },
      },
    },
    {
      id: 'studio-spent',
      label: 'Legacy Studio Key',
      mask: '****31be',
      has_key: true,
      disabled: false,
      priority: 5,
      health: {
        state: 'quota_paused',
        failures: 0,
        cooldown_until: '',
        cooldown_left_seconds: 0,
        last_error: '',
        last_status: 200,
        last_checked: minsAgo(25),
        last_latency_ms: 289,
        successes: 41,
        total_failures: 1,
        last_success: minsAgo(120),
      },
      quota: {
        plan: 'PRO',
        scope: 'API',
        applicable: 'vibe',
        enterprise: false,
        currency: 'USD',
        monitoring: true,
        fetched_at: minsAgo(2),
        age_seconds: 120,
        auto_disabled: true,
        reset_at: daysFromNow(6),
        api: {
          usage_percentage: 41.0,
          initial_budget: 15.0,
          currency: 'USD',
          used: 6.15,
          remaining: 8.85,
          payg_enabled: false,
          reset_at: daysFromNow(6),
          exhausted: false,
        },
        vibe: {
          usage_percentage: 100.0,
          initial_budget: 150.0,
          currency: 'USD',
          used: 150.0,
          remaining: 0.0,
          payg_enabled: false,
          reset_at: daysFromNow(6),
          exhausted: true,
        },
      },
    },
  ],
  models: [
    { id: 'deepseek-v4.1-flash', upstream_id: 'deepseek-v4-1-flash-1017', reasoning: '' },
    { id: 'glm-5.3', upstream_id: 'zai-glm-5-3', reasoning: 'high' },
    { id: 'glm-5.3-flash', upstream_id: 'zai-glm-5-3-flash', reasoning: '' },
    { id: 'mistral-vibe-cli-latest', upstream_id: 'mistral-vibe-cli-latest', reasoning: '' },
    { id: 'mistral-vibe-cli-with-tools', upstream_id: 'mistral-vibe-cli-with-tools', reasoning: 'medium' },
    { id: 'mistral-vibe-cli-fast', upstream_id: 'mistral-vibe-cli-fast', reasoning: 'none' },
  ],
  transport: {
    mode: 'direct',
    ignore_proxy: true,
    chat_endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    endpoint_mode: 'auto',
    first_byte_seconds: 90,
    first_byte_retries: 1,
    affinity_rotate_on_timeout: false,
    active_affinity_rotations: 1,
    stream_idle_seconds: 300,
    h2_ping_interval_seconds: 15,
    h2_ping_timeout_seconds: 10,
    idle_conn_timeout_seconds: 45,
    http2_enabled: true,
    host_context_done_supported: true,
    schema_version: 11,
    counters: {
      requests_total: 274,
      direct_streams_opened: 266,
      first_byte_timeouts: 3,
      idle_cutoffs: 0,
      downstream_cancels: 2,
      upstream_retries: 4,
      failovers: 2,
      h2_errors: 1,
      h2_ping_failures: 1,
      reused_conn_timeouts: 2,
      fresh_conn_timeouts: 1,
      affinity_escapes: 2,
      affinity_rotations: 2,
      pool_resets: 1,
    },
    last_pool_reset_at: minsAgo(48),
    last_error: 'upstream first byte timeout after 90s without response headers',
    last_error_at: minsAgo(16),
  },
};

let logs = [
  {
    time: minsAgo(1),
    model: 'deepseek-v4.1-flash',
    upstream: 'deepseek-v4-1-flash-1017',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 1180,
    duration_ms: 3420,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: 121736,
    completion_tokens: 412,
    cached_tokens: 121472,
    reasoning_tokens: 128,
    tokens_per_second: 183.9,
    cache_hit_rate: 0.9978,
    cache_key_source: 'root',
    cache_key: '9ab17f28c294',
    cache_affinity_source: 'session',
    cache_affinity: '9ab17f28c294',
    prefix_hash: 'e4d218a90c11',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 2140,
    dial_ms: 0,
    wrote_request_ms: 14,
    remote_addr: '172.66.2.203:443',
    upstream_request_id: '9a8f12c301e4-ICN',
    affinity_dropped: false,
  },
  {
    time: minsAgo(3),
    model: 'deepseek-v4.1-flash',
    upstream: 'deepseek-v4-1-flash-1017',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 1798,
    duration_ms: 2603,
    stream: true,
    billing: 'vibe',
    attempts: 2,
    prompt_tokens: 121379,
    completion_tokens: 248,
    cached_tokens: 120832,
    tokens_per_second: 308.1,
    cache_hit_rate: 0.9955,
    cache_key_source: 'root',
    cache_key: '9ab17f28c294',
    cache_affinity_source: 'session',
    cache_affinity: '9ab17f28c294',
    prefix_hash: 'e4d218a90c11',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: false,
    conn_idle_ms: 0,
    dial_ms: 168,
    wrote_request_ms: 19,
    remote_addr: '162.159.142.207:443',
    upstream_request_id: '9a8f11b7402a-ICN',
    affinity_dropped: true,
    affinity_epoch: 1,
  },
  {
    time: minsAgo(6),
    model: 'deepseek-v4.1-flash',
    upstream: 'deepseek-v4-1-flash-1017',
    credential: 'Primary EDU Vibe',
    status: 504,
    ttfb_ms: 0,
    duration_ms: 90015,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: 0,
    completion_tokens: 0,
    cached_tokens: 0,
    cache_key_source: 'root',
    cache_key: '9ab17f28c294',
    cache_affinity_source: 'session',
    cache_affinity: '9ab17f28c294',
    prefix_hash: 'e4d218a90c11',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 2040,
    dial_ms: 0,
    wrote_request_ms: 12,
    remote_addr: '172.66.2.203:443',
    upstream_request_id: '9a8f0c8811dd-ICN',
    affinity_dropped: false,
    error: 'upstream first byte timeout after 90s without response headers',
  },
  {
    time: minsAgo(9),
    model: 'glm-5.3',
    upstream: 'zai-glm-5-3',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 3410,
    duration_ms: 12450,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: 48200,
    completion_tokens: 912,
    cached_tokens: 44100,
    reasoning_tokens: 340,
    tokens_per_second: 100.9,
    cache_hit_rate: 0.9149,
    cache_key_source: 'client',
    cache_key: 'c1a904f29e01',
    cache_affinity_source: 'client',
    cache_affinity: 'c1a904f29e01',
    prefix_hash: 'a2c771fe1908',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 8200,
    dial_ms: 0,
    wrote_request_ms: 11,
    remote_addr: '172.66.2.203:443',
    upstream_request_id: '9a8f08ab71fe-ICN',
    affinity_dropped: false,
  },
  {
    time: minsAgo(14),
    model: 'mistral-vibe-cli-with-tools',
    upstream: 'mistral-vibe-cli-with-tools',
    credential: 'Failover Pro EU',
    status: 499,
    ttfb_ms: 45158,
    duration_ms: 45440,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    cache_key_source: 'root',
    cache_key: 'fdd0f956a89c',
    cache_affinity_source: 'root',
    cache_affinity: 'fdd0f956a89c',
    prefix_hash: '991fa004b211',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 12400,
    remote_addr: '172.66.2.203:443',
    error: 'downstream stream closed before the response was delivered',
  },
  {
    time: minsAgo(19),
    model: 'deepseek-v4.1-flash',
    upstream: 'deepseek-v4-1-flash-1017',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 981,
    duration_ms: 2110,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: 68842,
    completion_tokens: 289,
    cached_tokens: 67840,
    tokens_per_second: 256.0,
    cache_hit_rate: 0.9854,
    cache_key_source: 'root',
    cache_key: '9ab17f28c294',
    cache_affinity_source: 'session',
    cache_affinity: '9ab17f28c294',
    prefix_hash: 'e4d218a90c11',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 1920,
    remote_addr: '172.66.2.203:443',
    upstream_request_id: '9a8ef90122ac-ICN',
  },
  {
    time: minsAgo(24),
    model: 'glm-5.3-flash',
    upstream: 'zai-glm-5-3-flash',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 641,
    duration_ms: 1480,
    stream: false,
    billing: '',
    attempts: 1,
    prompt_tokens: 8420,
    completion_tokens: 142,
    cached_tokens: 6912,
    tokens_per_second: 169.2,
    cache_hit_rate: 0.8209,
    cache_key_source: 'instructions',
    cache_key: 'bd8a204c1122',
    cache_affinity_source: 'instructions',
    cache_affinity: 'bd8a204c1122',
    prefix_hash: '117bc82290a0',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 4100,
    remote_addr: '172.66.2.203:443',
  },
  {
    time: minsAgo(29),
    model: 'mistral-vibe-cli-latest',
    upstream: 'mistral-vibe-cli-latest',
    credential: 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: 420,
    duration_ms: 680,
    stream: false,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: 34,
    completion_tokens: 12,
    cached_tokens: 0,
    probe: true,
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    remote_addr: '172.66.2.203:443',
  },
];

// Generate 16 more realistic historical 200s so Request Pulse looks rich & real
for (let i = 0; i < 16; i++) {
  const ttfb = i % 5 === 0 ? 4800 + i * 210 : 850 + (i * 197) % 1400;
  const gen = 900 + (i * 313) % 2400;
  const ptok = 42000 + i * 2800;
  const ctok = Math.round(ptok * (0.94 + (i % 5) * 0.012));
  const cpl = 180 + (i * 47) % 420;
  logs.push({
    time: minsAgo(34 + i * 4),
    model: i % 3 === 0 ? 'glm-5.3' : 'deepseek-v4.1-flash',
    upstream: i % 3 === 0 ? 'zai-glm-5-3' : 'deepseek-v4-1-flash-1017',
    credential: i % 4 === 0 ? 'Failover Pro EU' : 'Primary EDU Vibe',
    status: 200,
    ttfb_ms: ttfb,
    duration_ms: ttfb + gen,
    stream: true,
    billing: 'vibe',
    attempts: 1,
    prompt_tokens: ptok,
    completion_tokens: cpl,
    cached_tokens: ctok,
    tokens_per_second: Number(((cpl * 1000) / gen).toFixed(1)),
    cache_hit_rate: Number((ctok / ptok).toFixed(4)),
    cache_key_source: 'root',
    cache_key: '9ab17f28c294',
    cache_affinity_source: 'session',
    cache_affinity: '9ab17f28c294',
    prefix_hash: 'e4d218a90c11',
    endpoint: 'https://api.mistral.ai/openai/v1/chat/completions',
    transport: 'direct',
    protocol: 'HTTP/2.0',
    reused_conn: true,
    conn_idle_ms: 1800 + i * 200,
    remote_addr: '172.66.2.203:443',
  });
}

function summarize(list) {
  const real = list.filter((e) => !e.probe);
  let success = 0;
  let errors = 0;
  let streams = 0;
  let promptTokens = 0;
  let completionTokens = 0;
  let cachedTokens = 0;
  let ttfbTotal = 0;
  let durTotal = 0;
  let genTotal = 0;
  const ttfbs = [];
  const durs = [];
  const statusCounts = { '2xx': 0, '4xx': 0, '499': 0, '504': 0, '5xx': 0 };
  const byModel = new Map();
  const byCred = new Map();

  for (const r of real) {
    if (r.stream) streams++;
    if (r.status >= 200 && r.status < 400) {
      success++;
      statusCounts['2xx']++;
    } else {
      errors++;
      if (r.status === 499) statusCounts['499']++;
      else if (r.status === 504) statusCounts['504']++;
      else if (r.status >= 400 && r.status < 500) statusCounts['4xx']++;
      else statusCounts['5xx']++;
    }
    if (r.ttfb_ms > 0) {
      ttfbTotal += r.ttfb_ms;
      ttfbs.push(r.ttfb_ms);
    }
    if (r.duration_ms > 0) {
      durTotal += r.duration_ms;
      durs.push(r.duration_ms);
    }
    promptTokens += r.prompt_tokens || 0;
    completionTokens += r.completion_tokens || 0;
    cachedTokens += r.cached_tokens || 0;
    if ((r.completion_tokens || 0) > 0 && r.duration_ms > 0) {
      const g = r.duration_ms - (r.ttfb_ms || 0);
      genTotal += g > 0 ? g : r.duration_ms;
    }

    const m = byModel.get(r.model) || {
      model: r.model,
      requests: 0,
      errors: 0,
      ttfbSum: 0,
      durSum: 0,
      prompt_tokens: 0,
      cached_tokens: 0,
      completion_tokens: 0,
    };
    m.requests++;
    if (r.status < 200 || r.status >= 400) m.errors++;
    m.ttfbSum += r.ttfb_ms || 0;
    m.durSum += r.duration_ms || 0;
    m.prompt_tokens += r.prompt_tokens || 0;
    m.cached_tokens += r.cached_tokens || 0;
    m.completion_tokens += r.completion_tokens || 0;
    byModel.set(r.model, m);

    const cKey = r.credential || 'unknown';
    const c = byCred.get(cKey) || { credential: cKey, requests: 0, errors: 0, ttfbSum: 0 };
    c.requests++;
    if (r.status < 200 || r.status >= 400) c.errors++;
    c.ttfbSum += r.ttfb_ms || 0;
    byCred.set(cKey, c);
  }

  ttfbs.sort((a, b) => a - b);
  durs.sort((a, b) => a - b);
  const pctAt = (arr, p) => (arr.length ? arr[Math.min(arr.length - 1, Math.floor(arr.length * p))] : 0);

  return {
    requests: real.length,
    success,
    errors,
    streams,
    prompt_tokens: promptTokens,
    completion_tokens: completionTokens,
    cached_tokens: cachedTokens,
    success_rate: real.length ? success / real.length : undefined,
    avg_ttfb_ms: real.length ? Math.round(ttfbTotal / real.length) : undefined,
    avg_duration_ms: real.length ? Math.round(durTotal / real.length) : undefined,
    p50_ttfb_ms: pctAt(ttfbs, 0.5),
    p95_ttfb_ms: pctAt(ttfbs, 0.95),
    p95_duration_ms: pctAt(durs, 0.95),
    tokens_per_second: genTotal > 0 ? Number(((completionTokens * 1000) / genTotal).toFixed(1)) : undefined,
    cache_hit_rate: promptTokens > 0 ? Number((cachedTokens / promptTokens).toFixed(4)) : undefined,
    status_counts: statusCounts,
    by_model: Array.from(byModel.values()).map((m) => ({
      model: m.model,
      requests: m.requests,
      errors: m.errors,
      avg_ttfb_ms: Math.round(m.ttfbSum / m.requests),
      avg_duration_ms: Math.round(m.durSum / m.requests),
      prompt_tokens: m.prompt_tokens,
      cached_tokens: m.cached_tokens,
      completion_tokens: m.completion_tokens,
    })),
    by_credential: Array.from(byCred.values()).map((c) => ({
      credential: c.credential,
      requests: c.requests,
      errors: c.errors,
      avg_ttfb_ms: Math.round(c.ttfbSum / c.requests),
    })),
  };
}

function buildPublicState() {
  const active = state.credentials.find(
    (c) => !c.disabled && c.has_key && !c.quota?.auto_disabled && (c.health?.cooldown_left_seconds || 0) === 0,
  );
  return {
    ...state,
    active: active?.id || '',
    active_label: active?.label || '',
    configured: Boolean(active) && state.models.length > 0,
    stats: summarize(logs),
    recent: logs.slice(0, 30),
  };
}

const server = createServer((req, res) => {
  const url = new URL(req.url || '/', `http://127.0.0.1:${PORT}`);

  if (req.method === 'GET' && (url.pathname === '/' || url.pathname === '/v0/resource/plugins/mistral/console')) {
    const html = readFileSync(DIST_HTML, 'utf8');
    res.writeHead(200, {
      'content-type': 'text/html; charset=utf-8',
      'cache-control': 'no-store',
    });
    res.end(html);
    return;
  }

  if (req.method === 'POST' && url.pathname === '/v0/management/mistral/api') {
    const auth = req.headers.authorization || '';
    if (auth !== `Bearer ${EXPECTED_KEY}`) {
      res.writeHead(401, { 'content-type': 'application/json' });
      res.end(JSON.stringify({ error: 'unauthorized management key' }));
      return;
    }

    let raw = '';
    req.on('data', (chunk) => {
      raw += chunk;
    });
    req.on('end', () => {
      let body = {};
      try {
        body = JSON.parse(raw || '{}');
      } catch {
        res.writeHead(400, { 'content-type': 'application/json' });
        res.end(JSON.stringify({ error: 'invalid json' }));
        return;
      }

      const send = (status, payload) => {
        res.writeHead(status, { 'content-type': 'application/json' });
        res.end(JSON.stringify(payload));
      };

      switch (body.action || 'state') {
        case 'state':
          return send(200, buildPublicState());

        case 'logs': {
          let filtered = [...logs];
          if (body.include_probes === false) filtered = filtered.filter((r) => !r.probe);
          if (body.model) filtered = filtered.filter((r) => r.model === body.model);
          if (body.credential) filtered = filtered.filter((r) => r.credential === body.credential);
          if (body.billing === 'vibe') filtered = filtered.filter((r) => r.billing === 'vibe');
          if (body.billing === 'api') filtered = filtered.filter((r) => !r.billing || r.billing === 'api');
          if (body.status_class && body.status_class !== 'all') {
            filtered = filtered.filter((r) => {
              if (body.status_class === '2xx' || body.status_class === 'success') return r.status >= 200 && r.status < 400;
              if (body.status_class === 'error') return r.status < 200 || r.status >= 400;
              if (body.status_class === '4xx') return r.status >= 400 && r.status < 500;
              if (body.status_class === '5xx') return r.status >= 500;
              if (body.status_class === '499') return r.status === 499;
              if (body.status_class === '504') return r.status === 504;
              return true;
            });
          }
          if (body.query) {
            const q = String(body.query).toLowerCase();
            filtered = filtered.filter((r) => JSON.stringify(r).toLowerCase().includes(q));
          }
          const limit = Math.max(1, Math.min(1000, Number(body.limit || 100)));
          const sliced = filtered.slice(0, limit);
          return send(200, {
            logs: sliced,
            summary: summarize(filtered),
            total_stored: logs.length,
            total_matched: filtered.length,
            filters_available: {
              models: [...new Set(logs.map((r) => r.model).filter(Boolean))],
              credentials: [...new Set(logs.map((r) => r.credential).filter(Boolean))],
            },
          });
        }

        case 'clear-logs': {
          const cleared = logs.length;
          logs = [];
          return send(200, { ok: true, cleared });
        }

        case 'quota': {
          for (const c of state.credentials) {
            if (!body.id || c.id === body.id) {
              if (c.quota) {
                c.quota.fetched_at = new Date().toISOString();
                c.quota.age_seconds = 0;
              }
            }
          }
          return send(200, buildPublicState());
        }

        case 'put-credential': {
          const existing = state.credentials.find((c) => c.id === body.id);
          if (existing) {
            if (body.label) existing.label = body.label;
            if (typeof body.disabled === 'boolean') {
              existing.disabled = body.disabled;
              existing.health.state = body.disabled ? 'disabled' : 'healthy';
            }
            if (typeof body.priority === 'number') existing.priority = body.priority;
            if (body.api_key) existing.mask = '****' + String(body.api_key).slice(-4);
          } else {
            const id = body.id || `key-${Date.now()}`;
            state.credentials.push({
              id,
              label: body.label || id,
              mask: '****' + String(body.api_key || '0000').slice(-4),
              has_key: true,
              disabled: Boolean(body.disabled),
              priority: Number(body.priority ?? 10),
              health: { state: 'healthy', failures: 0, cooldown_left_seconds: 0, successes: 0, total_failures: 0 },
              quota: null,
            });
          }
          return send(200, buildPublicState());
        }

        case 'delete-credential': {
          state.credentials = state.credentials.filter((c) => c.id !== body.id);
          return send(200, buildPublicState());
        }

        case 'reset-cooldown': {
          for (const c of state.credentials) {
            if (!body.id || c.id === body.id) {
              c.health.cooldown_left_seconds = 0;
              c.health.cooldown_until = '';
              c.health.failures = 0;
              c.health.last_error = '';
              if (!c.disabled && !c.quota?.auto_disabled) c.health.state = 'healthy';
            }
          }
          return send(200, buildPublicState());
        }

        case 'test-credential': {
          const cred = state.credentials.find((c) => c.id === body.id) || state.credentials[0];
          return send(200, {
            ok: true,
            status: 200,
            duration_ms: 218,
            model_count: 14,
            models: ['deepseek-v4-1-flash-1017', 'zai-glm-5-3', 'mistral-vibe-cli-latest'],
            credential_id: cred?.id,
            credential_label: cred?.label,
          });
        }

        case 'fetch-models': {
          const cred = state.credentials.find((c) => c.id === body.credential_id) || state.credentials[0];
          return send(200, {
            ok: true,
            status: 200,
            duration_ms: 194,
            credential_id: cred?.id,
            credential_label: cred?.label,
            models: [
              { id: 'deepseek-v4-1-flash-1017', owned_by: 'mistral' },
              { id: 'zai-glm-5-3', owned_by: 'mistral' },
              { id: 'zai-glm-5-4', owned_by: 'mistral' },
              { id: 'mistral-large-latest', owned_by: 'mistral' },
              { id: 'devstral-medium-latest', owned_by: 'mistral' },
              { id: 'codestral-latest', owned_by: 'mistral' },
              { id: 'mistral-vibe-cli-latest', owned_by: 'mistral' },
            ],
          });
        }

        case 'put-model': {
          const targetId = body.original_id || body.id;
          const idx = state.models.findIndex((m) => m.id === targetId);
          const nextItem = {
            id: body.id,
            upstream_id: body.upstream_id,
            reasoning: body.reasoning || '',
          };
          if (idx >= 0) state.models[idx] = nextItem;
          else state.models.push(nextItem);
          return send(200, buildPublicState());
        }

        case 'put-models': {
          const existing = new Set(state.models.map((m) => m.id));
          for (const item of body.items || []) {
            if (!existing.has(item.id)) {
              state.models.push({ id: item.id, upstream_id: item.upstream_id, reasoning: item.reasoning || '' });
              existing.add(item.id);
            }
          }
          return send(200, buildPublicState());
        }

        case 'delete-model': {
          state.models = state.models.filter((m) => m.id !== body.id);
          return send(200, buildPublicState());
        }

        case 'test-model': {
          const alias = state.models.find((m) => m.id === body.id) || state.models[0];
          return send(200, {
            ok: true,
            status: 200,
            duration_ms: 842,
            ttfb_ms: 412,
            model: alias?.id || body.id,
            upstream_id: alias?.upstream_id || body.id,
            credential_id: 's1',
            credential_label: 'Primary EDU Vibe',
            endpoint: state.chat_endpoint,
            billing: state.vibe_billing ? 'vibe' : 'api',
            reasoning_effort: body.reasoning || alias?.reasoning || 'passthrough',
            reasoning:
              'Confirmed request reached /openai/v1/chat/completions over HTTP/2 with Vibe call_type attribution intact.',
            reply: `OK — responding from ${alias?.upstream_id || body.id} via Mistral CPA plugin v0.8.0.`,
            prompt_tokens: 46,
            completion_tokens: 24,
            cached_tokens: 0,
          });
        }

        case 'diagnostics': {
          const probes = body.probe
            ? [
                {
                  target: 'models',
                  url: `${state.base_url}/models`,
                  ok: true,
                  status: 200,
                  duration_ms: 196,
                  protocol: 'HTTP/2.0',
                },
                {
                  target: 'billing',
                  url: `${state.base_url}/billing/budget`,
                  ok: true,
                  status: 200,
                  duration_ms: 248,
                  protocol: 'HTTP/2.0',
                },
                {
                  target: 'console',
                  url: `${state.console_url}/api/vibe/whoami`,
                  ok: true,
                  status: 200,
                  duration_ms: 312,
                  protocol: 'HTTP/2.0',
                },
              ]
            : undefined;
          return send(200, { ok: true, transport: state.transport, probes });
        }

        case 'reset-transport': {
          state.transport.counters.pool_resets += 1;
          state.transport.last_pool_reset_at = new Date().toISOString();
          return send(200, { ok: true, transport: state.transport });
        }

        case 'put-settings': {
          Object.assign(state, {
            base_url: body.base_url ?? state.base_url,
            console_url: body.console_url ?? state.console_url,
            endpoint: body.endpoint ?? state.endpoint,
            routing_strategy: body.routing_strategy ?? state.routing_strategy,
            log_retention: body.log_retention ?? state.log_retention,
            stream_idle_seconds: body.stream_idle_seconds ?? state.stream_idle_seconds,
            first_byte_seconds: body.first_byte_seconds ?? state.first_byte_seconds,
            first_byte_retries: body.first_byte_retries ?? state.first_byte_retries,
            affinity_rotate_on_timeout:
              body.affinity_rotate_on_timeout ?? state.affinity_rotate_on_timeout,
            h2_ping_interval_seconds: body.h2_ping_interval_seconds ?? state.h2_ping_interval_seconds,
            idle_conn_timeout_seconds: body.idle_conn_timeout_seconds ?? state.idle_conn_timeout_seconds,
            failover: body.failover ?? state.failover,
            ignore_proxy: body.ignore_proxy ?? state.ignore_proxy,
            cooldown_seconds: body.cooldown_seconds ?? state.cooldown_seconds,
            quota_monitoring: body.quota_monitoring ?? state.quota_monitoring,
            quota_refresh_seconds: body.quota_refresh_seconds ?? state.quota_refresh_seconds,
            vibe_billing: body.vibe_billing ?? state.vibe_billing,
          });
          state.transport.first_byte_seconds = state.first_byte_seconds;
          state.transport.first_byte_retries = state.first_byte_retries;
          state.transport.affinity_rotate_on_timeout = state.affinity_rotate_on_timeout;
          state.transport.stream_idle_seconds = state.stream_idle_seconds;
          state.transport.h2_ping_interval_seconds = state.h2_ping_interval_seconds;
          state.transport.idle_conn_timeout_seconds = state.idle_conn_timeout_seconds;
          state.transport.ignore_proxy = state.ignore_proxy;
          state.transport.mode = state.ignore_proxy ? 'direct' : 'host_bridge';
          return send(200, buildPublicState());
        }

        case 'validate-config': {
          const warnings = [];
          if ((body.first_byte_retries ?? state.first_byte_retries) === 1 && (body.first_byte_seconds ?? state.first_byte_seconds) > 90) {
            warnings.push('first_byte_retries only triggers when first_byte_seconds <= 90');
          }
          if (
            (body.affinity_rotate_on_timeout ?? state.affinity_rotate_on_timeout) &&
            (!(body.ignore_proxy ?? state.ignore_proxy) || (body.first_byte_seconds ?? state.first_byte_seconds) === 0)
          ) {
            warnings.push('affinity-rotate-on-timeout only triggers when ignore-proxy is enabled and first-byte-seconds > 0');
          }
          return send(200, { ok: true, valid: true, errors: [], warnings });
        }

        case 'export-config': {
          const format = body.format === 'json' ? 'json' : 'yaml';
          const redacted = {
            ...state,
            credentials: state.credentials.map((c) => ({
              id: c.id,
              label: c.label,
              api_key: c.mask,
              disabled: c.disabled,
              priority: c.priority,
            })),
          };
          const content =
            format === 'json'
              ? JSON.stringify(redacted, null, 2)
              : [
                  'plugins:',
                  '  configs:',
                  '    mistral:',
                  '      enabled: true',
                  `      base-url: "${state.base_url}"`,
                  `      endpoint: "${state.endpoint}"`,
                  `      routing-strategy: "${state.routing_strategy}"`,
                  `      first-byte-seconds: ${state.first_byte_seconds}`,
                  `      first-byte-retries: ${state.first_byte_retries}`,
                  `      affinity-rotate-on-timeout: ${state.affinity_rotate_on_timeout}`,
                  `      h2-ping-interval-seconds: ${state.h2_ping_interval_seconds}`,
                  `      idle-conn-timeout-seconds: ${state.idle_conn_timeout_seconds}`,
                  `      vibe-billing: ${state.vibe_billing}`,
                  '      credentials:',
                  ...state.credentials.map(
                    (c) => `        - id: "${c.id}"\n          label: "${c.label}"\n          api-key: "${c.mask}"\n          priority: ${c.priority}`,
                  ),
                ].join('\n');
          return send(200, {
            ok: true,
            format,
            content,
            config_path: state.config_path,
            valid: true,
            warnings: [],
          });
        }

        default:
          return send(400, { error: `unknown action: ${body.action}` });
      }
    });
    return;
  }

  res.writeHead(404);
  res.end('Not found');
});

server.listen(PORT, '127.0.0.1', () => {
  console.log(`Mistral console mock server listening at http://127.0.0.1:${PORT}/v0/resource/plugins/mistral/console`);
});
