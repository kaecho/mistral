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
  version.go            const pluginVersion = "0.8.1" (verified by release.yml)

internal/
  abi/                  JSON ABI envelopes, schema clamping (min(host, 11)), HostCaller interface, redaction/truncation
  config/               Settings model, yaml.v3 AST parse/render/replace, atomic persist + .mistral.bak, PathResolver, validation, redacted export
  cache/                prompt_cache_key + x-affinity routing, bounded in-memory AffinityEpochStore (30m TTL, 1024 cap), content-root & prefix hashing
  protocol/             Single-pass JSON pipeline (decode -> convert -> sanitize -> forceEffort -> vibeBilling -> promptCache -> encode), LF+CRLF SSE framing, thinking block rewriting
  routing/              Credential health, exponential cooldown, priority & round-robin tier scheduling, 402/fault classification
  billing/              Vibe/API quota parser, dynamic Applicable resolution, lock-free atomic quota.json cache, cancellable background monitor, CPA quota_provider adapter
  telemetry/            Atomic requests.jsonl store (0o600), server-side filtered queries, P50/P95 & breakdown analytics
  transport/            Go 1.26 HTTP/2 PING-hardened direct pools, Linux TCP_USER_TIMEOUT dialer, httptrace collector, host-bridge client, downstream cancellation watcher, unified SSE stream pumpers
  probe/                Credential check, upstream model discovery, interactive Model Playground, parallel multi-endpoint diagnostics probe
  admin/                Management API router (POST /v0/management/mistral/api) + PublicState DTOs + console HTML handler
  plugin/               DI-wired Runtime struct coordinating lifecycle, executor, failover, first-byte retry & sticky-pod escape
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
2. **Per-request upstream queue stalls on a sticky `x-affinity` pod**: Bounded by `first-byte-seconds`. With opt-in `first-byte-retries: 1` (active when `1 <= first-byte-seconds <= 90` and downstream is still alive), the plugin performs one bounded retry on a freshly dialed connection with `x-affinity` omitted so Kong routes away from the congested pod. With opt-in `affinity-rotate-on-timeout: true` (default `false`), any `ErrFirstByteTimeout` (stream or non-stream, whether `first-byte-retries` is `0` or `1`) increments an in-memory per-session epoch in `cache.AffinityEpochStore` (30m sliding TTL, bounded to 1024 entries, cleared on `Shutdown()`). Active epochs deterministically derive a rotated `x-affinity` token (`mstrl-<hash>-e<epoch>`) and update matching `prompt_cache_key` payloads so immediate retries and subsequent turns migrate onto a healthy pod and regain warm KV cache hits after a single ~2–4s cold prefill. If exhausted, the plugin returns `request_scoped` `504` with zero credential cooldown.

## Persistence & Security Invariants

- **Atomic Config Updates**: All mutating management actions acquire `config.Store`'s persistence mutex, make a best-effort backup to `<config>.mistral.bak` (`0o600`), and atomically replace `config.yaml` via temp-file + `fsync` + `rename` preserving original permissions (or `0o600` for new files), with an `fsync`-ed in-place fallback for Docker single-file bind-mounts (`EBUSY`/`EXDEV`) or read-only parent directories (`EACCES`/`EPERM`/`EROFS`).
- **Non-blocking Quota & Log I/O**: `quota.json` and `requests.jsonl` are written via the same bind-mount-safe `config.WriteFileAtomic` helper with `0o600` permissions without holding hot routing mutexes during disk I/O.
- **Secret Redaction**: Plaintext API keys are redacted (`[REDACTED]`) across upstream, streaming, probe, and billing error messages, and masked (`****xxxx`) in `PublicState` and `export-config`.
