package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/cache"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/transport"
)

func newTestRuntime(t *testing.T, opts Options) (*Runtime, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "plugins:\n  configs:\n    mistral:\n      enabled: true\n      priority: 100\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	zero := time.Duration(0)
	opts.PathOptions.ConfigPathOverride = cfgPath
	opts.DisableQuotaMonitor = true
	if opts.UpstreamRetryBackoff == nil {
		opts.UpstreamRetryBackoff = &zero
	}
	rt := NewRuntime(opts)
	t.Cleanup(rt.Shutdown)
	return rt, cfgPath
}

func TestExecute402FailsOverOnCurrentRequest(t *testing.T) {
	t.Parallel()
	var calls []string
	rt, _ := newTestRuntime(t, Options{
		DoFunc: func(_ context.Context, opts transport.DoOptions) (transport.HTTPResult, error) {
			auth := opts.Headers["Authorization"][0]
			calls = append(calls, auth)
			if auth == "Bearer key-1" {
				return transport.HTTPResult{StatusCode: http.StatusPaymentRequired, Body: []byte(`{"error":"quota spent"}`), Transport: "direct"}, nil
			}
			return transport.HTTPResult{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"choices":[{"message":{"content":"recovered"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`),
				Transport:  "direct",
			}, nil
		},
	})

	s := config.DefaultSettings()
	s.Credentials = []config.Credential{
		{ID: "k1", Label: "Key 1", APIKey: "key-1", Priority: 20},
		{ID: "k2", Label: "Key 2", APIKey: "key-2", Priority: 10},
	}
	s.Models = []config.ModelAlias{{Client: "m", Upstream: "upstream-m"}}
	rt.Config.Set(s)

	req, _ := json.Marshal(map[string]any{
		"Model":           "m",
		"SourceFormat":    "openai",
		"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	})
	raw := rt.HandleMethod("executor.execute", req)
	var env abi.Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("expected 402 failover to succeed, got: %s", raw)
	}
	if len(calls) != 2 || calls[0] != "Bearer key-1" || calls[1] != "Bearer key-2" {
		t.Fatalf("calls = %v, want key-1 then key-2", calls)
	}
	if !rt.Billing.SuspectBlocked("k1") {
		t.Fatal("key-1 must be marked 402 suspect")
	}
	if diag := rt.Transport.Diagnostics(s); diag.Counters.Failovers != 1 {
		t.Fatalf("failovers counter = %d, want 1", diag.Counters.Failovers)
	}
}

func TestExecuteFirstByteRetryFreshConnAndAffinityEscape(t *testing.T) {
	t.Parallel()

	t.Run("retries_once_dropping_affinity_and_succeeds", func(t *testing.T) {
		t.Parallel()
		var attempts []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				attempts = append(attempts, opts)
				if len(attempts) == 1 {
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
				}
				if opts.OnLog != nil {
					opts.Entry.Status = http.StatusOK
					opts.OnLog(opts.Entry)
				}
				return http.StatusOK, transport.TraceInfo{Protocol: "HTTP/2.0"}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 1
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
			"Headers":         map[string][]string{"X-Affinity": {"sticky-pod-9ab"}},
		})
		raw := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("expected retry success, got: %s", raw)
		}
		if len(attempts) != 2 {
			t.Fatalf("attempts = %d, want 2", len(attempts))
		}
		if len(attempts[0].Headers["x-affinity"]) == 0 {
			t.Fatal("attempt 1 must carry x-affinity")
		}
		if _, hasAff := attempts[1].Headers["x-affinity"]; hasAff {
			t.Fatal("attempt 2 must drop x-affinity to escape wedged sticky pod")
		}
		if !attempts[1].ForceFreshConn {
			t.Fatal("attempt 2 must force fresh connection")
		}
		if !attempts[1].Entry.AffinityDropped {
			t.Fatal("entry must record affinity_dropped=true")
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.AffinityEscapes != 1 || diag.Counters.UpstreamRetries != 1 {
			t.Fatalf("counters = %#v", diag.Counters)
		}
	})

	t.Run("exhausted_retry_returns_request_scoped_504_no_cooldown", func(t *testing.T) {
		t.Parallel()
		var count atomic.Int32
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count.Add(1)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 1
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		})
		raw := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || env.OK {
			t.Fatalf("expected failure envelope, got: %s", raw)
		}
		if env.Error.Code != "request_scoped" || env.Error.HTTPStatus != http.StatusGatewayTimeout {
			t.Fatalf("error = %#v, want request_scoped 504", env.Error)
		}
		if count.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", count.Load())
		}
		if rt.Routing.IsCooling("s1") {
			t.Fatal("first-byte timeout must NEVER cool the credential")
		}
	})

	t.Run("disabled_when_budget_over_90s", func(t *testing.T) {
		t.Parallel()
		var count atomic.Int32
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count.Add(1)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(120 * time.Second)
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 120
		s.FirstByteRetries = 1
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		})
		_ = rt.HandleMethod("executor.execute_stream", req)
		if count.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 (must not retry when first_byte_seconds > 90)", count.Load())
		}
	})

	t.Run("failover_after_first_byte_retry_resets_affinity_dropped", func(t *testing.T) {
		t.Parallel()
		var attempts []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				attempts = append(attempts, opts)
				switch len(attempts) {
				case 1:
					// Cred 0, attempt 0: first-byte timeout -> triggers fresh retry dropping x-affinity.
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
				case 2:
					// Cred 0, attempt 1 (dropped affinity): returns 503 -> breaks inner loop and fails over to Cred 1.
					return http.StatusServiceUnavailable, transport.TraceInfo{}, errors.New("upstream unavailable")
				default:
					// Cred 1, attempt 0: must have x-affinity restored and AffinityDropped == false.
					if opts.OnLog != nil {
						opts.Entry.Status = http.StatusOK
						opts.OnLog(opts.Entry)
					}
					return http.StatusOK, transport.TraceInfo{}, nil
				}
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.Failover = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 1
		s.Credentials = []config.Credential{
			{ID: "k1", Label: "Key 1", APIKey: "mstrl_k1", Priority: 20},
			{ID: "k2", Label: "Key 2", APIKey: "mstrl_k2", Priority: 10},
		}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
			"Headers":         map[string][]string{"X-Affinity": {"sticky-pod-9ab"}},
		})
		raw := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("expected failover success, got: %s", raw)
		}
		if len(attempts) != 3 {
			t.Fatalf("attempts = %d, want 3", len(attempts))
		}
		if !attempts[1].Entry.AffinityDropped {
			t.Fatal("cred 0 retry must have AffinityDropped=true")
		}
		if attempts[2].Entry.AffinityDropped {
			t.Fatal("cred 1 failover attempt carried stale AffinityDropped=true from cred 0")
		}
		if len(attempts[2].Headers["x-affinity"]) == 0 {
			t.Fatal("cred 1 failover attempt must retain x-affinity")
		}
	})
}

func TestManagementAPIContractBEndToEnd(t *testing.T) {
	t.Parallel()

	var seenPlaygroundBody map[string]any
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-v4-1-flash-1017","owned_by":"mistral"}]}`))
		case "/v1/billing/subscription":
			_, _ = w.Write([]byte(`{"plan_name":"Pro","payg_enabled":false}`))
		case "/v1/billing/budget":
			_, _ = w.Write([]byte(`{"currency":"USD","api_budget":{"usage_percentage":10,"initial_budget":15},"vibe_budget":{"usage_percentage":20,"initial_budget":150}}`))
		case "/api/vibe/whoami":
			_, _ = w.Write([]byte(`{"plan_type":"CHAT","plan_name":"Pro"}`))
		case "/v1/chat/completions", "/openai/v1/chat/completions":
			_ = json.NewDecoder(r.Body).Decode(&seenPlaygroundBody)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Hi from playground","reasoning_content":"step 1"}}],"usage":{"prompt_tokens":12,"completion_tokens":8,"prompt_tokens_details":{"cached_tokens":4}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstreamSrv.Close()

	rt, cfgPath := newTestRuntime(t, Options{Version: "0.8.0"})

	// Register with schema 11.
	regReq, _ := json.Marshal(abi.LifecycleRequest{SchemaVersion: 11})
	regRaw := rt.HandleMethod("plugin.register", regReq)
	var regEnv abi.Envelope
	if err := json.Unmarshal(regRaw, &regEnv); err != nil || !regEnv.OK || !strings.Contains(string(regEnv.Result), `"schema_version":11`) {
		t.Fatalf("register = %s", regRaw)
	}

	callAPI := func(payload map[string]any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		status, body := rt.Admin.HandleAPI(context.Background(), raw, "")
		var out map[string]any
		_ = json.Unmarshal(body, &out)
		return status, out
	}

	// 1. put-settings with all v0.8.0 knobs.
	st, state := callAPI(map[string]any{
		"action":                    "put-settings",
		"base_url":                  upstreamSrv.URL + "/v1",
		"console_url":               upstreamSrv.URL,
		"endpoint":                  "openai",
		"routing_strategy":          "round-robin",
		"ignore_proxy":              true,
		"first_byte_seconds":        60,
		"first_byte_retries":        1,
		"h2_ping_interval_seconds":  20,
		"idle_conn_timeout_seconds": 30,
		"vibe_billing":              true,
	})
	if st != 200 || state["routing_strategy"] != "round-robin" || state["first_byte_retries"] != float64(1) || state["schema_version"] != float64(11) {
		t.Fatalf("put-settings status=%d body=%#v", st, state)
	}

	// 2. put-credential + put-model with in-place rename (original_id).
	st, _ = callAPI(map[string]any{
		"action": "put-credential", "id": "s1", "label": "Primary", "api_key": "mstrl_secret_9999", "priority": 20,
	})
	if st != 200 {
		t.Fatalf("put-credential status=%d", st)
	}
	st, _ = callAPI(map[string]any{
		"action": "put-model", "id": "old-alias", "upstream_id": "deepseek-v4-1-flash-1017", "reasoning": "high",
	})
	if st != 200 {
		t.Fatalf("put-model status=%d", st)
	}
	st, state = callAPI(map[string]any{
		"action": "put-model", "original_id": "old-alias", "id": "new-alias", "upstream_id": "deepseek-v4-1-flash-1017", "reasoning": "max",
	})
	if st != 200 {
		t.Fatalf("put-model rename status=%d", st)
	}
	foundNew := false
	for _, m := range state["models"].([]any) {
		mm := m.(map[string]any)
		if mm["id"] == "old-alias" {
			t.Fatal("old-alias survived rename")
		}
		if mm["id"] == "new-alias" && mm["reasoning"] == "max" {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("renamed model missing: %#v", state["models"])
	}

	// 3. test-model playground honors vibe-billing, custom prompt, system_prompt, smart max_tokens=256.
	st, tm := callAPI(map[string]any{
		"action":        "test-model",
		"id":            "new-alias",
		"prompt":        "Explain 1+1",
		"system_prompt": "Be concise",
		"reasoning":     "high",
	})
	if st != 200 || tm["ok"] != true || tm["reply"] != "Hi from playground" || tm["reasoning"] != "step 1" || tm["billing"] != "vibe" {
		t.Fatalf("test-model = %d %#v", st, tm)
	}
	meta, _ := seenPlaygroundBody["metadata"].(map[string]any)
	if meta["call_type"] != "main_call" {
		t.Fatalf("test-model did not honor vibe-billing: %#v", seenPlaygroundBody)
	}
	if seenPlaygroundBody["max_tokens"] != float64(256) {
		t.Fatalf("smart max_tokens default = %v, want 256", seenPlaygroundBody["max_tokens"])
	}

	// 4. diagnostics with parallel multi-endpoint probes.
	st, diag := callAPI(map[string]any{"action": "diagnostics", "probe": true})
	if st != 200 || diag["ok"] != true {
		t.Fatalf("diagnostics = %d %#v", st, diag)
	}
	probes := diag["probes"].([]any)
	if len(probes) != 3 {
		t.Fatalf("expected 3 probes (models, billing, console), got %#v", probes)
	}
	for _, p := range probes {
		pm := p.(map[string]any)
		if pm["ok"] != true {
			t.Fatalf("probe failed: %#v", pm)
		}
	}

	// 5. reset-transport.
	st, rtResp := callAPI(map[string]any{"action": "reset-transport"})
	if st != 200 || rtResp["ok"] != true {
		t.Fatalf("reset-transport = %d %#v", st, rtResp)
	}
	trDiag := rtResp["transport"].(map[string]any)
	counters := trDiag["counters"].(map[string]any)
	if counters["pool_resets"] != float64(1) {
		t.Fatalf("pool_resets = %v, want 1", counters["pool_resets"])
	}

	// 6. export-config strictly redacts api_key.
	st, exp := callAPI(map[string]any{"action": "export-config", "format": "yaml"})
	if st != 200 || exp["ok"] != true || strings.Contains(exp["content"].(string), "mstrl_secret_9999") || !strings.Contains(exp["content"].(string), "****9999") {
		t.Fatalf("export-config failed or leaked key: %d %#v", st, exp)
	}

	// 7. validate-config dry-run.
	st, val := callAPI(map[string]any{"action": "validate-config", "first_byte_retries": 5})
	if st != 200 || val["valid"] != false {
		t.Fatalf("validate-config = %d %#v", st, val)
	}

	// 8. reset-cooldown clears cooldown & 402 suspect WITHOUT writing config.yaml!
	rt.Routing.RecordFailure("s1", 429, "limited", 60)
	rt.Billing.MarkSuspect("s1")
	if err := os.Chmod(cfgPath, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgPath, 0o600) })

	st, _ = callAPI(map[string]any{"action": "reset-cooldown"})
	if st != 200 {
		t.Fatalf("reset-cooldown must not write config.yaml (failed on read-only file): %d", st)
	}
	if rt.Routing.IsCooling("s1") || rt.Billing.SuspectBlocked("s1") {
		t.Fatal("reset-cooldown did not clear cooldown + 402 suspect")
	}

	// 9. Console HTML served with cache-control: no-store.
	mgmtReq, _ := json.Marshal(map[string]any{"Method": "GET", "Path": "/console"})
	mgmtRaw := rt.HandleMethod("management.handle", mgmtReq)
	var mgmtEnv abi.Envelope
	if err := json.Unmarshal(mgmtRaw, &mgmtEnv); err != nil || !mgmtEnv.OK {
		t.Fatalf("management.handle console failed: %s", mgmtRaw)
	}
	if !strings.Contains(string(mgmtEnv.Result), `"cache-control":["no-store"]`) {
		t.Fatalf("console missing cache-control: no-store: %s", mgmtEnv.Result)
	}
}

func TestAuthResponseAnySpacingAndErrNotFound(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"type":"mistral"}`, `{"type" :  "mistral"}`, `{"path":"auths/mistral.json"}`} {
		if !strings.Contains(string(AuthResponse([]byte(body))), `"Handled":true`) {
			t.Fatalf("not handled: %s", body)
		}
	}
	if strings.Contains(string(AuthResponse([]byte(`{"type":"openai"}`))), `"Handled":true`) {
		t.Fatal("claimed foreign auth")
	}
	_ = errors.New("keep import")
}

func TestExecuteAffinityEpochRotationOnTimeout(t *testing.T) {
	t.Parallel()

	extractPromptCacheKey := func(t *testing.T, payload []byte) string {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal(payload, &doc); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		v, _ := doc[cache.PromptCacheKeyField].(string)
		return v
	}

	t.Run("default_false_never_rotates_or_mutates_affinity", func(t *testing.T) {
		t.Parallel()
		var seen []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				seen = append(seen, opts)
				if len(seen) == 1 {
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
				}
				if opts.OnLog != nil {
					opts.Entry.Status = http.StatusOK
					opts.OnLog(opts.Entry)
				}
				return http.StatusOK, transport.TraceInfo{}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 0
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		})
		_ = rt.HandleMethod("executor.execute_stream", req)
		raw2 := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw2, &env); err != nil || !env.OK {
			t.Fatalf("turn 2 failed: %s", raw2)
		}
		if len(seen) != 2 {
			t.Fatalf("calls = %d, want 2", len(seen))
		}
		if seen[0].Headers["x-affinity"][0] != seen[1].Headers["x-affinity"][0] {
			t.Fatalf("affinity rotated when feature disabled: %q -> %q", seen[0].Headers["x-affinity"][0], seen[1].Headers["x-affinity"][0])
		}
		if extractPromptCacheKey(t, seen[0].Payload) != extractPromptCacheKey(t, seen[1].Payload) {
			t.Fatal("prompt_cache_key mutated when feature disabled")
		}
		if diag := rt.Transport.Diagnostics(s); diag.Counters.AffinityRotations != 0 || diag.ActiveAffinityRotations != 0 {
			t.Fatalf("unexpected rotation diagnostics: %#v", diag)
		}
		for _, logEntry := range rt.Telemetry.Recent(10) {
			if logEntry.AffinityEpoch != 0 {
				t.Fatalf("unexpected non-zero affinity_epoch when disabled: %#v", logEntry)
			}
		}
	})

	t.Run("retries_0_rotates_on_504_so_next_client_retry_and_turns_stick_to_epoch_1", func(t *testing.T) {
		t.Parallel()
		var seen []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				seen = append(seen, opts)
				if len(seen) == 1 {
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
				}
				if opts.OnLog != nil {
					opts.Entry.Status = http.StatusOK
					opts.OnLog(opts.Entry)
				}
				return http.StatusOK, transport.TraceInfo{}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 0
		s.AffinityRotateOnTimeout = true
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"turn-1"}]}`),
		})
		raw1 := rt.HandleMethod("executor.execute_stream", req)
		var env1 abi.Envelope
		if err := json.Unmarshal(raw1, &env1); err != nil || env1.OK || env1.Error.HTTPStatus != http.StatusGatewayTimeout {
			t.Fatalf("turn 1 = %s, want 504", raw1)
		}

		// Client retries 2s later and then sends a subsequent turn.
		raw2 := rt.HandleMethod("executor.execute_stream", req)
		reqTurn3, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"turn-1"},{"role":"assistant","content":"ok"},{"role":"user","content":"turn-2"}]}`),
		})
		raw3 := rt.HandleMethod("executor.execute_stream", reqTurn3)
		for idx, raw := range [][]byte{raw2, raw3} {
			var env abi.Envelope
			if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
				t.Fatalf("request %d failed: %s", idx+2, raw)
			}
		}

		if len(seen) != 3 {
			t.Fatalf("calls = %d, want 3", len(seen))
		}
		baseAff := seen[0].Headers["x-affinity"][0]
		wantEpoch1 := cache.ApplyAffinityEpoch(baseAff, 1)

		if seen[1].Headers["x-affinity"][0] != wantEpoch1 {
			t.Fatalf("turn 2 x-affinity = %q, want %q", seen[1].Headers["x-affinity"][0], wantEpoch1)
		}
		if seen[2].Headers["x-affinity"][0] != wantEpoch1 {
			t.Fatalf("turn 3 x-affinity = %q, want %q", seen[2].Headers["x-affinity"][0], wantEpoch1)
		}
		if got := extractPromptCacheKey(t, seen[1].Payload); got != wantEpoch1 {
			t.Fatalf("turn 2 prompt_cache_key = %q, want %q", got, wantEpoch1)
		}
		if got := extractPromptCacheKey(t, seen[2].Payload); got != wantEpoch1 {
			t.Fatalf("turn 3 prompt_cache_key = %q, want %q", got, wantEpoch1)
		}
		if seen[1].Entry.AffinityEpoch != 1 || seen[2].Entry.AffinityEpoch != 1 {
			t.Fatalf("epochs = %d / %d, want 1 / 1", seen[1].Entry.AffinityEpoch, seen[2].Entry.AffinityEpoch)
		}

		diag := rt.Transport.Diagnostics(s)
		if !diag.AffinityRotateOnTimeout || diag.Counters.AffinityRotations != 1 || diag.ActiveAffinityRotations != 1 {
			t.Fatalf("diagnostics = %#v", diag)
		}
		logs := rt.Telemetry.Recent(10)
		if len(logs) != 3 || logs[0].AffinityEpoch != 1 || logs[1].AffinityEpoch != 1 || logs[2].AffinityEpoch != 1 {
			t.Fatalf("recent logs affinity_epoch mismatch: %#v", logs)
		}
	})

	t.Run("retries_1_immediate_retry_uses_rotated_epoch_1_and_warms_new_pod", func(t *testing.T) {
		t.Parallel()
		var seen []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				seen = append(seen, opts)
				if len(seen) == 1 {
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(60 * time.Second)
				}
				if opts.OnLog != nil {
					opts.Entry.Status = http.StatusOK
					opts.OnLog(opts.Entry)
				}
				return http.StatusOK, transport.TraceInfo{}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 1
		s.AffinityRotateOnTimeout = true
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"warm-me"}]}`),
		})
		raw1 := rt.HandleMethod("executor.execute_stream", req)
		var env1 abi.Envelope
		if err := json.Unmarshal(raw1, &env1); err != nil || !env1.OK {
			t.Fatalf("request 1 failed: %s", raw1)
		}
		raw2 := rt.HandleMethod("executor.execute_stream", req)
		var env2 abi.Envelope
		if err := json.Unmarshal(raw2, &env2); err != nil || !env2.OK {
			t.Fatalf("request 2 failed: %s", raw2)
		}

		if len(seen) != 3 {
			t.Fatalf("calls = %d, want 3 (2 on req1 + 1 on req2)", len(seen))
		}
		baseAff := seen[0].Headers["x-affinity"][0]
		wantEpoch1 := cache.ApplyAffinityEpoch(baseAff, 1)

		// Immediate retry (seen[1]) uses rotated epoch 1 instead of dropping x-affinity completely.
		if !seen[1].ForceFreshConn {
			t.Fatal("retry must force fresh connection")
		}
		if got := seen[1].Headers["x-affinity"]; len(got) != 1 || got[0] != wantEpoch1 {
			t.Fatalf("retry x-affinity = %v, want [%q]", got, wantEpoch1)
		}
		if got := extractPromptCacheKey(t, seen[1].Payload); got != wantEpoch1 {
			t.Fatalf("retry prompt_cache_key = %q, want %q", got, wantEpoch1)
		}
		if seen[1].Entry.AffinityEpoch != 1 || !seen[1].Entry.AffinityDropped {
			t.Fatalf("retry entry = epoch:%d dropped:%v, want 1, true", seen[1].Entry.AffinityEpoch, seen[1].Entry.AffinityDropped)
		}

		// Subsequent turn (seen[2]) sticks to that exact warm pod.
		if got := seen[2].Headers["x-affinity"]; len(got) != 1 || got[0] != wantEpoch1 {
			t.Fatalf("turn 2 x-affinity = %v, want [%q]", got, wantEpoch1)
		}
		if got := extractPromptCacheKey(t, seen[2].Payload); got != wantEpoch1 {
			t.Fatalf("turn 2 prompt_cache_key = %q, want %q", got, wantEpoch1)
		}
		if seen[2].Entry.AffinityEpoch != 1 || seen[2].Entry.AffinityDropped {
			t.Fatalf("turn 2 entry = epoch:%d dropped:%v, want 1, false", seen[2].Entry.AffinityEpoch, seen[2].Entry.AffinityDropped)
		}

		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.AffinityRotations != 1 || diag.Counters.AffinityEscapes != 1 || diag.ActiveAffinityRotations != 1 {
			t.Fatalf("diagnostics = %#v", diag)
		}
	})

	t.Run("nonstream_timeout_rotates_and_preserves_distinct_root_key", func(t *testing.T) {
		t.Parallel()
		var seen []transport.DoOptions
		rt, _ := newTestRuntime(t, Options{
			DoFunc: func(_ context.Context, opts transport.DoOptions) (transport.HTTPResult, error) {
				seen = append(seen, opts)
				if len(seen) == 1 {
					return transport.HTTPResult{Transport: "direct"}, transport.FirstByteTimeoutError(60 * time.Second)
				}
				return transport.HTTPResult{
					StatusCode: http.StatusOK,
					Body:       []byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`),
					Transport:  "direct",
				}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 60
		s.FirstByteRetries = 0
		s.AffinityRotateOnTimeout = true
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		// Separate root_session_id (for x-affinity) vs content-root prompt_cache_key.
		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"Metadata":        map[string]any{"root_session_id": "root-sess-42"},
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"non-stream test"}]}`),
		})
		raw1 := rt.HandleMethod("executor.execute", req)
		var env1 abi.Envelope
		if err := json.Unmarshal(raw1, &env1); err != nil || env1.OK || env1.Error.HTTPStatus != http.StatusGatewayTimeout {
			t.Fatalf("req 1 = %s, want 504", raw1)
		}
		raw2 := rt.HandleMethod("executor.execute", req)
		var env2 abi.Envelope
		if err := json.Unmarshal(raw2, &env2); err != nil || !env2.OK {
			t.Fatalf("req 2 = %s, want ok", raw2)
		}
		if len(seen) != 2 {
			t.Fatalf("calls = %d, want 2", len(seen))
		}
		wantAff := cache.ApplyAffinityEpoch("root-sess-42", 1)
		if seen[0].Headers["x-affinity"][0] != "root-sess-42" || seen[1].Headers["x-affinity"][0] != wantAff {
			t.Fatalf("affinities = %q -> %q, want root-sess-42 -> %q", seen[0].Headers["x-affinity"][0], seen[1].Headers["x-affinity"][0], wantAff)
		}
		// Distinct content-root prompt_cache_key must NOT be clobbered by session affinity key.
		if extractPromptCacheKey(t, seen[0].Body) != extractPromptCacheKey(t, seen[1].Body) {
			t.Fatalf("distinct prompt_cache_key was clobbered on session affinity rotation")
		}

		// Shutdown clears in-memory epoch store.
		rt.Shutdown()
		if got := rt.AffinityEpochs.ActiveCount(); got != 0 {
			t.Fatalf("ActiveCount after Shutdown = %d, want 0", got)
		}
	})
}
