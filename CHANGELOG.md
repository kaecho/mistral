# Changelog

All notable changes to the Mistral CLIProxyAPI plugin are documented in this file.

## [0.8.1] - 2026-12-10

### Bug Fixes
- Fixed `500 write CPA config /CLIProxyAPI/config.yaml: rename ...: device or resource busy` (`EBUSY`) when saving settings in Docker deployments where `config.yaml` is bind-mounted as a single file.
- Added bind-mount and read-only parent-directory safe persistence (`config.WriteFileAtomic`): keeps atomic `CreateTemp + Sync + Rename` as the primary path and cleanly falls back to an `fsync`-ed in-place overwrite (`O_WRONLY|O_TRUNC`) when `rename` fails with `EBUSY`/`EXDEV` or `CreateTemp` fails on a read-only directory (`EACCES`/`EPERM`/`EROFS`) while the target file already exists and is writable.
- Made `.mistral.bak` backup creation non-fatal on read-only parent directories and guaranteed temporary files are always cleaned up on failure.
- Unified `quota.json` (`internal/billing`) and `requests.jsonl` (`internal/telemetry`) persistence onto the same bind-mount-safe `config.WriteFileAtomic` helper.

## [0.8.0] - 2026-12-10

### Architecture & Concurrency
- Refactored the flat single-package `cmd/mistral` codebase into a modular, dependency-injected Go architecture (`cmd/mistral` thin C-shared ABI v1 shell + pure-Go `internal/{abi,config,cache,protocol,routing,billing,telemetry,transport,probe,admin,plugin,webui}`).
- Eliminated mutable package-level singletons in favor of an isolated `plugin.Runtime` supporting `t.Parallel()` tests and clean teardown.
- Implemented `cliproxyPluginShutdown` to cancel the background quota monitor goroutine and close all idle HTTP/2 transport pools cleanly on plugin unload.
- Replaced the hand-rolled YAML line parser/writer with `gopkg.in/yaml.v3` `yaml.Node` AST parsing and rendering, preserving sibling keys, comments, original `enabled`/`priority`, arbitrary indentation, inline comments, and flow syntax.
- Serialized config persistence behind a dedicated mutex with atomic temp-file+rename writes, `.mistral.bak` backups, and original file permission preservation (`0o600` for new files and data files).
- Removed disk I/O from hot mutex critical sections in `quota.json` caching and atomic `requests.jsonl` retention trimming.

### Transport, HTTP/2 & Streaming Reliability
- Hardened direct `*http.Transport` pools with Go 1.26 stdlib `http.HTTP2Config` (`SendPingTimeout` via `h2-ping-interval-seconds` default `15s`, `PingTimeout: 10s`, `WriteByteTimeout: 30s`, and `CountError` telemetry), tightened TCP keepalive (`Idle: 15s, Interval: 5s, Count: 3`), and Linux `TCP_USER_TIMEOUT` (`25000ms`) via build-tagged `dialer_linux.go`.
- Added configurable `idle-conn-timeout-seconds` (default `45`, `0..600`), `h2-ping-interval-seconds` (default `15`, `0..300`), opt-in bounded `first-byte-retries` (default `0`, `0..1`), and opt-in `affinity-rotate-on-timeout` (default `false`).
- Added fresh-connection + sticky-pod `x-affinity` escape on opt-in first-byte retry when `first-byte-seconds <= 90` and downstream is alive; when `affinity-rotate-on-timeout: true`, first-byte timeouts (stream or non-stream) increment a bounded in-memory per-session epoch (`cache.AffinityEpochStore`, 30m TTL, max 1024 sessions) to deterministically rotate `x-affinity` (and matching `prompt_cache_key`) onto a healthy pod across immediate retries and subsequent turns at the cost of a single ~2–4s cold KV-cache prefill. Exhausted attempts still return `request_scoped` `504` with zero credential cooldown.
- Applied hardened transport, `first-byte-seconds` header budget, and `watchDownstream` cancellation to non-stream direct requests as well as streaming requests.
- Fixed native-endpoint `delta.content` (`[]any` thinking/text blocks) output detection and ensured SSE keep-alive comments never reset the stream idle timer.
- Unified direct and host-bridge streaming semantics: removed the fixed 50ms sleep, supported both LF (`\n\n`) and CRLF (`\r\n\r\n`) SSE framing, normalized downstream disconnects to `499` and idle cutoffs to `504`, and applied API-key secret redaction across all error paths.
- Attached `httptrace.ClientTrace` to direct requests to record `reused_conn`, `conn_idle_ms`, `dial_ms`, `wrote_request_ms`, `remote_addr`, `protocol`, `upstream_request_id`, `affinity_dropped`, and `affinity_epoch`.

### Protocol, Routing & Billing Fixes
- Fixed production `400 thinking: Extra inputs are not permitted` errors by translating and stripping top-level `"thinking"` on both OpenAI-compatible and native Mistral endpoints.
- Consolidated request processing into a single-pass JSON pipeline (`decode -> convert -> sanitize -> forceEffort -> vibeBilling -> promptCache -> encode`).
- Completed protocol conversions for Claude (`tools`, `tool_choice`, images, budget-to-effort mapping, omitting empty user shells after `tool_result`-only turns), Responses (top-level `instructions`, `tool_choice`, images), and Gemini (`tools`, `functionCall`/`functionResponse`, multimodal `inlineData`/`fileData`).
- Added `routing-strategy` (`priority` | `round-robin` across equal-priority healthy keys) and fixed `402 Payment Required` failover so spent keys fail over on the current request.
- Fixed stale `Applicable` quota bucket resolution after toggling `vibe-billing` by computing active billing buckets dynamically on every read.
- Fixed `reset-cooldown` so it clears cooldown and 402 suspect state in memory without touching `config.yaml`.

### Management API & Web Console
- Upgraded the Management API (`POST /v0/management/mistral/api`) with backward-compatible additions: server-side filtered `logs` + P50/P95 percentiles + `status_counts` + `by_model`/`by_credential` breakdowns, `clear-logs`, interactive Playground parameters on `test-model` (honoring `vibe-billing`, smart `max_tokens: 256` with reasoning), `put-model` in-place rename (`original_id`), `diagnostics` (live transport counters + parallel `/models`, `/billing/budget`, `/api/vibe/whoami` probes), `reset-transport`, redacted `export-config`, and dry-run `validate-config`.
- Replaced string-concatenated HTML with an embedded single-file React 19 + TypeScript + Vite + Tailwind v4 + Base UI console (`internal/webui/assets/index.html`, served with `Cache-Control: no-store`).
- Added enterprise tooling: `Makefile`, `.golangci.yml`, `.github/workflows/ci.yml`, multi-stage `Dockerfile.build`, UI-integrated 5-platform `release.yml`, and `ARCHITECTURE.md`.

## [0.7.4] - 2026-12-08
- Previous flat single-package release with OpenAI compatibility facade default, `first-byte-seconds`, `host.context.done` cancellation watcher, `vibe-billing`, and CPA `quota_provider` support.
