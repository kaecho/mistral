<div align="center">

# Mistral

Connect Mistral to CLIProxyAPI (CPA). Clients keep using CPA's address and key.

[![Release](https://img.shields.io/github/v/release/kaecho/mistral?style=flat&color=2563eb)](https://github.com/kaecho/mistral/releases/latest)
[![Platforms](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20%7C%20Windows-64748b)](https://github.com/kaecho/mistral/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/github/license/kaecho/mistral?color=16a34a)](LICENSE)

[中文](README.zh.md) · [Architecture](ARCHITECTURE.md) · [Changelog](CHANGELOG.md) · [Releases](https://github.com/kaecho/mistral/releases) · [Issues](https://github.com/kaecho/mistral/issues)

</div>

## What it does

- Accepts OpenAI Chat Completions, Responses, Claude, and Gemini requests in a single-pass JSON pipeline and converts them to Mistral chat completions (using the `/openai/v1` compatibility facade by default, including tools, `tool_choice`, multimodal images, and top-level `thinking` sanitization).
- Rewrites Mistral thinking blocks into `reasoning_content` so CPA translates thinking cleanly for OpenAI, Claude, Responses, and Gemini clients.
- Manages multiple Mistral API keys with `priority` or `round-robin` tier scheduling, automatic failover (including `402 Payment Required`), exponential cooldown, and zero-config-write cooldown resets.
- Hardens direct HTTP/2 connections with Go 1.26 `HTTP2Config` PING health checks, tightened TCP keepalive, Linux `TCP_USER_TIMEOUT`, `httptrace` observability, opt-in bounded first-byte retry with sticky-pod `x-affinity` escape, and opt-in session-level `x-affinity` epoch rotation on first-byte timeout.
- Maintains a stable `prompt_cache_key` and `x-affinity` routing header from the client or conversation root so multi-turn agent loops and compaction replays keep hitting warm KV caches.
- Monitors included monthly allowances (`/billing/subscription`, `/billing/budget`, `/api/vibe/whoami`), displays both API and Vibe Code budgets, dynamically follows `vibe-billing` to pause exhausted keys, and resumes them automatically at `reset_at`.
- Ships a single-file embedded React + TypeScript web console (light/dark, bilingual EN/中文) with Overview KPIs, Credential & Quota management, Upstream Model Discovery & Interactive Playground, Server-side Log Search/Filtering/Inspector Drawer, Transport Diagnostics & multi-endpoint connectivity probes, and redacted Config Export/Validation.

## Install

The plugin ID is `mistral`. It requires a CPA build with dynamic library plugins and JSON ABI v1.

1. Install **Mistral** from the CPA plugin marketplace, or download the archive for your platform from [Releases](https://github.com/kaecho/mistral/releases).
2. Place the library in CPA's `plugins/<os>/<arch>/` directory keeping the archive's filename:
   - Linux amd64 / arm64: `mistral.so`
   - macOS arm64 / amd64: `mistral.dylib`
   - Windows amd64: `mistral.dll`
3. Restart CPA. Replacing the file without a restart leaves the old library loaded.
4. Add `auths/mistral.json`:

```json
{"type":"mistral"}
```

Without this auth file, routing returns `auth_not_found`. The file does not need an API key; the plugin manages credentials itself.

## Getting started

Open the **Mistral** menu in the CPA management page, or navigate to:

```text
http://<cpa>/v0/resource/plugins/mistral/console
```

The console automatically reuses the CPA management session via `cli-proxy-auth` or the same-origin parent CPA frame without prompting for credentials.

First-run order:

1. Under **Credentials**, add a Mistral API key and click **Check** (`GET /models`).
2. Under **Models**, fetch the upstream catalog, select desired models, and add mappings (or test them directly in the **Playground**).
3. Point your client at CPA's address and CPA client key using the mapped client model ID.

## Configuration

Saving in the console updates `plugins.configs.mistral` via a `yaml.v3` AST transform (preserving comments, sibling keys, other plugins, `enabled`, `priority`, and file permissions, with an atomic write and `.mistral.bak` backup). Legacy single `api-key` and `client=upstream` model lists continue to load cleanly.

```yaml
plugins:
  configs:
    mistral:
      enabled: true
      priority: 100
      base-url: "https://api.mistral.ai/v1"
      console-url: "https://console.mistral.ai"
      endpoint: "auto"
      routing-strategy: "priority"
      log-retention: 200
      stream-idle-seconds: 300
      first-byte-seconds: 300
      first-byte-retries: 0
      affinity-rotate-on-timeout: false
      h2-ping-interval-seconds: 15
      idle-conn-timeout-seconds: 45
      failover: true
      ignore-proxy: false
      cooldown-seconds: 60
      quota-monitoring: true
      quota-refresh-seconds: 60
      vibe-billing: true
      credentials:
        - id: "primary"
          label: "Primary"
          api-key: "mstrl_..."
          disabled: false
          priority: 10
      models:
        - id: "deepseek-v4.1-flash"
          upstream-id: "deepseek-v4-1-flash-1017"
          reasoning: ""
        - id: "glm-5.3"
          upstream-id: "zai-glm-5-3"
          reasoning: "max"
```

| Field | Default | Meaning |
| --- | --- | --- |
| `base-url` | `https://api.mistral.ai/v1` | Mistral API base URL, including `/v1`. Model listing and billing always use this address. |
| `console-url` | `https://console.mistral.ai` | Console origin used for `/api/vibe/whoami` scope/plan display. Empty disables scope lookup; quota auto-pause is unaffected. |
| `endpoint` | `auto` | `auto`, `openai`, or `native`. `auto` uses `/openai/v1/chat/completions` on the official host and `/chat/completions` on custom hosts. |
| `routing-strategy` | `priority` | `priority` (strict descending priority) or `round-robin` (rotates evenly across equal-priority healthy keys). |
| `log-retention` | `200` | Number of entries kept in `requests.jsonl` (`10` to `5000`). |
| `stream-idle-seconds` | `300` | Stream silence cutoff after model output stops (`0` to `3600`, `0` disables). Keep-alive comments do not reset this timer. |
| `first-byte-seconds` | `300` | Direct-mode response-header budget (`0` to `900`, `0` disables). Applies to both streaming and non-streaming direct requests when `ignore-proxy` is enabled. |
| `first-byte-retries` | `0` | Opt-in retry (`0` or `1`) on first-byte timeout when `1 <= first-byte-seconds <= 90` and downstream is alive. Retries on a fresh connection escaping the wedged sticky pod (omits `x-affinity` by default, or uses the rotated epoch key when `affinity-rotate-on-timeout` is enabled). |
| `affinity-rotate-on-timeout` | `false` | Opt-in session-level `x-affinity` epoch rotation on `504` first-byte timeout (in-memory 30m TTL, max 1024 sessions, zero disk I/O). Increments the session epoch so retries and subsequent turns migrate onto a healthy inference pod and align matching `prompt_cache_key` values. Trade-off: one cold KV-cache prefill (~2–4s) on the migration turn before regaining high cache hit rates on the new pod. |
| `h2-ping-interval-seconds` | `15` | Direct HTTP/2 PING health-check interval (`0` to `300`, `0` disables). Detects dead sockets within `interval + 10s`. |
| `idle-conn-timeout-seconds` | `45` | Direct HTTP idle connection pool timeout (`0` to `600`, `0` disables). |
| `failover` | `true` | Move to the next credential on `401`, `402`, `403`, `408`, `425`, `429`, `5xx`, or transport errors. |
| `ignore-proxy` | `false` | Dial Mistral directly using the hardened HTTP/2 transport instead of CPA's global proxy. |
| `cooldown-seconds` | `60` | Base exponential cooldown after a credential fault (`0` to `3600`, capped at 15 minutes). |
| `quota-monitoring` | `true` | Poll monthly billing allowances and route around credentials whose active allowance is exhausted. |
| `quota-refresh-seconds` | `60` | Background quota poll interval (`10` to `3600`). |
| `vibe-billing` | `true` | Stamps `metadata.call_type: main_call` so requests bill against `vibe_budget`, and quota auto-pause tracks `vibe_budget`. Set `false` to follow Mistral's documented third-party rule and bill `api_budget` instead (experimental; account risk is the operator's). |
| `credentials[].priority` | `10` | Higher numbers are tried first (`0` to `1000`). |
| `credentials[].disabled` | `false` | Excludes the credential from scheduling when `true`. |
| `models[].id` | — | Client-facing model name. |
| `models[].upstream-id` | — | Upstream Mistral model ID. |
| `models[].reasoning` | `""` | Empty preserves the client's `reasoning_effort`; setting `none`/`low`/`medium`/`high`/`xhigh`/`max` overrides it (mapped onto each model's accepted ladder). |

## Credential Scheduling, Failover & Quota Monitoring

- **Scheduling**: Healthy credentials come before cooling ones, sorted by descending `priority`. Under `routing-strategy: round-robin`, credentials sharing the same priority rotate per request.
- **Failover**: `401`, `402` (Payment Required), `403`, `408`, `425`, `429`, `5xx`, and transport errors trigger failover up to 3 credentials. `400`, `404`, and `422` are not retried.
- **Quota Monitoring**: Both `api_budget` and `vibe_budget` are cached in `<config dir>/plugin-data/mistral/quota.json` (`0o600`). The active bucket is resolved dynamically against the current `vibe-billing` setting (`vibe_budget` when `vibe-billing: true`, `api_budget` when `vibe-billing: false`). Toggling `vibe-billing` takes effect immediately without waiting for a billing refresh. Exhausted keys without pay-as-you-go are paused in memory until `reset_at` (never modifying `config.yaml`) and surfaced via CPA's `quota_provider` page.
- **Cooldown Reset**: Resetting cooldowns (per-key or all) clears both failure backoff and `402` suspect marks in memory without writing `config.yaml`.

## Transport Hardening, Timeouts & Diagnostics

Direct mode (`ignore-proxy: true`) runs on a hardened Go 1.26 HTTP/2 pool:
- **Dead-socket detection**: `HTTP2Config.SendPingTimeout` (`15s` default) + `PingTimeout` (`10s`) + `WriteByteTimeout` (`30s`) + TCP keepalive (`15s/5s×3`) + Linux `TCP_USER_TIMEOUT` (`25s`).
- **Two independent timeout budgets**:
  - `first-byte-seconds` bounds waiting for response headers. When a sticky pod wedges and `first-byte-retries: 1` is enabled (with `first-byte-seconds <= 90`), the plugin retries once on a fresh connection with `x-affinity` omitted (or rotated to a new epoch if `affinity-rotate-on-timeout: true`). Enabling `affinity-rotate-on-timeout: true` (default `false`) tracks a 30-minute in-memory epoch per session (bounded to 1024 entries): any first-byte timeout increments the epoch even when `first-byte-retries: 0`, migrating the retry and subsequent turns onto a healthy pod at the cost of one ~2–4s cold KV-cache prefill before cache hits stabilize on the new pod. Exhausted first-byte timeouts return `request_scoped` `504` with zero credential cooldown.
  - `stream-idle-seconds` bounds silence between actual model output frames (both OpenAI string deltas and native Mistral `[]any` thinking/text blocks; keep-alive comments never reset the timer). Idle cutoffs return `504` and emit a terminating SSE error event + `[DONE]`.
- **Downstream cancellation**: On CPA schema v11+, `host.context.done` polling cancels abandoned direct requests immediately and logs `499`.
- **Diagnostics & Inspector**: Every direct request records `httptrace` timings (`reused_conn`, `conn_idle_ms`, `dial_ms`, `wrote_request_ms`, `remote_addr`, `protocol`, `upstream_request_id`, `affinity_dropped`, `affinity_epoch`) in `requests.jsonl` and exposes live counters (`affinity_rotations`, `active_affinity_rotations`, etc.), **Reset Idle Connections**, and parallel endpoint probes (`/models`, `/billing/budget`, `/api/vibe/whoami`) in the console **Diagnostics** tab.

## Build from Source

Requires Go 1.26+, a C compiler (`gcc`/`clang`), and Node 22 + `pnpm` (for building the embedded web console):

```bash
make ui       # Build web/ single-file console into internal/webui/assets/index.html
make verify   # go vet, golangci-lint, go test -race -count=1 ./..., and c-shared build
```

Or build the Linux amd64 `.so` reproducibly via Docker:

```bash
make docker-build
```

The built artifact is written to `dist/mistral.so`.

## Release

`marketplace/registry.json` (`plugins[0].version`) and `cmd/mistral/version.go` (`const pluginVersion = "..."`) must match the pushed `v<version>` tag. GitHub Actions builds the web console once, injects it into all 5 platform builds (`linux_amd64`, `linux_arm64`, `darwin_arm64`, `darwin_amd64`, `windows_amd64`), verifies tests with `-race`, generates `checksums.txt`, and publishes the GitHub Release.

## License

[MIT License](LICENSE).
