# Architecture

`kaecho/mistral` is a CLIProxyAPI (CPA) JSON ABI v1 dynamic library plugin (`mistral.so` / `mistral.dylib` / `mistral.dll`) that bridges OpenAI Chat Completions, Responses, Anthropic Claude, and Gemini clients to Mistral's API.

## Design Goals

1. **Strict CPA ABI v1 Compatibility**: Keep `cmd/mistral` as a minimal CGo export shell (`cliproxy_plugin_init`, `cliproxyPluginCall`, `cliproxyPluginFree`, `cliproxyPluginShutdown`) while isolating all business logic in pure-Go packages under `internal/`.
2. **Zero Mutable Package Globals**: Every runtime component is wired through an explicit `plugin.Runtime` dependency-injection graph, enabling clean `Shutdown()` teardown and `t.Parallel()` unit tests.
3. **Minimal Dependency Footprint**: Only one external Go module (`gopkg.in/yaml.v3` for AST-based YAML config manipulation). HTTP/2 health pings, write timeouts, and error telemetry use Go 1.26 stdlib `net/http.HTTP2Config`.
4. **Single-File Embedded Console**: Because CPA mounts one management resource endpoint (`/v0/resource/plugins/mistral/console`), the frontend (`web/`) compiles via Vite + `vite-plugin-singlefile` into a single self-contained `internal/webui/assets/index.html` embedded via `//go:embed`.

## Package Layout

```text
cmd/mistral/
  main.go               Thin C-shared ABI v1 shell + cgoHostCaller adapter
  version.go            const pluginVersion = "0.8.2" (verified by release.yml)

internal/
  abi/                  JSON ABI envelopes, schema clamping (min(host, 11)), HostCaller interface, redaction/truncation
  config/               Settings model, yaml.v3 AST parse/render/replace, atomic persist + .mistral.bak, PathResolver, validation, redacted export
  cache/                prompt_cache_key + x-affinity routing, content-root & prefix hashing
  protocol/             Single-pass JSON pipeline (decode -> convert -> sanitize -> forceEffort -> vibeBilling -> promptCache -> encode), LF+CRLF SSE framing, thinking block rewriting
  routing/              Credential health, exponential cooldown, priority & round-robin tier scheduling, 402/fault classification
  billing/              Vibe/API quota parser, dynamic Applicable resolution, lock-free atomic quota.json cache, cancellable background monitor, CPA quota_provider adapter
  telemetry/            Atomic requests.jsonl store (0o600), server-side filtered queries, P50/P95 & breakdown analytics
  transport/            Go 1.26 HTTP/2 PING-hardened direct pools, Linux TCP_USER_TIMEOUT dialer, httptrace collector, host-bridge client, downstream cancellation watcher, unified SSE stream pumpers
  probe/                Credential check, upstream model discovery, interactive Model Playground, parallel multi-endpoint diagnostics probe
  admin/                Management API router (POST /v0/management/mistral/api) + PublicState DTOs + console HTML handler
  plugin/               DI-wired Runtime struct coordinating lifecycle, executor, failover, and bounded fresh-connection first-byte retries
  webui/                //go:embed assets/index.html -> ConsoleHTML()

web/                    React 19 + TypeScript + Vite 6 + Tailwind CSS v4 + Base UI single-file console
```

## Request Lifecycle (`executor.execute` / `executor.execute_stream`)

```mermaid
flowchart LR
    Client["CPA Host RPC"] --> Runtime["plugin.Runtime.Execute"]
    Runtime --> Routing["routing.Tracker + billing.Manager"]
    Runtime --> Pipeline["protocol.PrepareRequest (Single-Pass JSON)"]
    Pipeline --> Transport["transport.Manager"]
    Transport --> Direct["Direct HTTP/2 Pool (PING + TCP_USER_TIMEOUT + httptrace)"]
    Transport --> Bridge["CPA Host HTTP Bridge"]
    Direct --> Pump["Unified SSE Pump (LF+CRLF, output-only idle reset)"]
    Bridge --> Pump
    Pump --> Telemetry["telemetry.Store (requests.jsonl)"]
```

### Transport & 504 Resilience Strategy

Mistral's edge (Cloudflare → Kong → inference pods) exhibits two distinct timeout modes:
1. **Silently dropped TCP/HTTP/2 sockets**: Caught within ≤25s by Go 1.26 `HTTP2Config.SendPingTimeout` (default `15s`) + `PingTimeout` (`10s`) + `WriteByteTimeout` (`30s`) + Linux `TCP_USER_TIMEOUT` (`25000ms`), turning blackholed wires into immediate transport errors that retry cleanly on a fresh connection.
2. **Per-request upstream inference blackholes**: Bounded by `first-byte-seconds` (default `45s`) with up to `first-byte-retries` (`0..3`, default `3`) immediate cancel-then-retry attempts across both streaming and non-streaming direct requests. Retries proceed whenever `firstByteRetriesUsed < first-byte-retries`, `elapsed + first-byte-seconds <= 300s` (total pre-first-byte budget), and downstream is still alive (`!IsDownstreamDone`). Every retry (`attempt > 0`, including transient 5xx/RST retries) dials a fresh connection (`ForceFreshConn`) without calling `ResetPools()` so concurrent multiplexed HTTP/2 streams stay undisturbed, while preserving `x-affinity` and `prompt_cache_key` verbatim to maintain ~99.9% KV cache hit rates. Transient 5xx/transport retries keep backoff and increment `upstream_retries`, whereas first-byte retries fire immediately and increment `first_byte_retries`; every failed attempt prior to retry or failover is recorded in `retry_reasons`. Exhausted first-byte timeouts return `request_scoped` `504` with zero credential cooldown.

## Persistence & Security Invariants

- **Atomic Config Updates**: All mutating management actions acquire `config.Store`'s persistence mutex, make a best-effort backup to `<config>.mistral.bak` (`0o600`), and atomically replace `config.yaml` via temp-file + `fsync` + `rename` preserving original permissions (or `0o600` for new files), with an `fsync`-ed in-place fallback for Docker single-file bind-mounts (`EBUSY`/`EXDEV`) or read-only parent directories (`EACCES`/`EPERM`/`EROFS`).
- **Non-blocking Quota & Log I/O**: `quota.json` and `requests.jsonl` are written via the same bind-mount-safe `config.WriteFileAtomic` helper with `0o600` permissions without holding hot routing mutexes during disk I/O.
- **Secret Redaction**: Plaintext API keys are redacted (`[REDACTED]`) across upstream, streaming, probe, and billing error messages, and masked (`****xxxx`) in `PublicState` and `export-config`.
