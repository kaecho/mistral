package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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
	logs := rt.Telemetry.Recent(5)
	if len(logs) != 1 || logs[0].Attempts != 2 || len(logs[0].RetryReasons) != 1 || !strings.HasPrefix(logs[0].RetryReasons[0], "att1:http_402@") {
		t.Fatalf("402 failover retry_reasons = %#v", logs)
	}
}

func extractPromptCacheKey(t *testing.T, payload []byte) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(payload, &doc); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	v, _ := doc[cache.PromptCacheKeyField].(string)
	return v
}

func newFakeClock(start time.Time) (now func() time.Time, advance func(time.Duration)) {
	var mu sync.Mutex
	cur := start
	return func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return cur
		}, func(d time.Duration) {
			mu.Lock()
			cur = cur.Add(d)
			mu.Unlock()
		}
}

func TestExecuteFirstByteRetryPreservesAffinityAndBudget(t *testing.T) {
	t.Parallel()

	t.Run("multi_retry_3_stream_preserves_affinity_and_cache_key_without_pool_reset", func(t *testing.T) {
		t.Parallel()
		now, advance := newFakeClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
		var attempts []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			Now: now,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				attempts = append(attempts, opts)
				if len(attempts) <= 3 {
					advance(45 * time.Second)
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(45 * time.Second)
				}
				advance(3 * time.Second)
				if opts.OnLog != nil {
					opts.Entry.Status = http.StatusOK
					opts.OnLog(opts.Entry)
				}
				return http.StatusOK, transport.TraceInfo{Protocol: "HTTP/2.0"}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"}]}`),
			"Headers":         map[string][]string{"X-Affinity": {"sticky-pod-9ab"}},
		})
		raw := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("expected retry success, got: %s", raw)
		}
		if len(attempts) != 4 {
			t.Fatalf("attempts = %d, want 4", len(attempts))
		}
		wantCacheKey := extractPromptCacheKey(t, attempts[0].Payload)
		if wantCacheKey == "" {
			t.Fatal("attempt 1 missing prompt_cache_key")
		}
		for i, att := range attempts {
			if gotAff := att.Headers["x-affinity"]; len(gotAff) != 1 || gotAff[0] != "sticky-pod-9ab" {
				t.Fatalf("attempt %d x-affinity = %v, want [sticky-pod-9ab]", i+1, gotAff)
			}
			if gotKey := extractPromptCacheKey(t, att.Payload); gotKey != wantCacheKey {
				t.Fatalf("attempt %d prompt_cache_key = %q, want %q", i+1, gotKey, wantCacheKey)
			}
			wantFresh := i > 0
			if att.ForceFreshConn != wantFresh {
				t.Fatalf("attempt %d ForceFreshConn = %v, want %v", i+1, att.ForceFreshConn, wantFresh)
			}
		}
		wantReasons := []string{
			"att1:first_byte_timeout@45000ms",
			"att2:first_byte_timeout@45000ms",
			"att3:first_byte_timeout@45000ms",
		}
		if !reflect.DeepEqual(attempts[3].Entry.RetryReasons, wantReasons) {
			t.Fatalf("retry_reasons = %#v, want %#v", attempts[3].Entry.RetryReasons, wantReasons)
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.FirstByteRetries != 3 || diag.Counters.UpstreamRetries != 0 || diag.Counters.PoolResets != 0 {
			t.Fatalf("counters = %#v, want first_byte_retries=3 upstream_retries=0 pool_resets=0", diag.Counters)
		}
	})

	t.Run("multi_retry_nonstream_preserves_affinity_and_records_retry_reasons", func(t *testing.T) {
		t.Parallel()
		now, advance := newFakeClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
		var seen []transport.DoOptions
		rt, _ := newTestRuntime(t, Options{
			Now: now,
			DoFunc: func(_ context.Context, opts transport.DoOptions) (transport.HTTPResult, error) {
				seen = append(seen, opts)
				if len(seen) <= 2 {
					advance(45 * time.Second)
					return transport.HTTPResult{Transport: "direct"}, transport.FirstByteTimeoutError(45 * time.Second)
				}
				advance(2500 * time.Millisecond)
				return transport.HTTPResult{
					StatusCode: http.StatusOK,
					Body:       []byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":99}}}`),
					Transport:  "direct",
				}, nil
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"Metadata":        map[string]any{"root_session_id": "root-sess-42"},
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"non-stream test"}]}`),
		})
		raw := rt.HandleMethod("executor.execute", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("non-stream retry failed: %s", raw)
		}
		if len(seen) != 3 {
			t.Fatalf("calls = %d, want 3", len(seen))
		}
		wantKey := extractPromptCacheKey(t, seen[0].Body)
		for i, call := range seen {
			if got := call.Headers["x-affinity"]; len(got) != 1 || got[0] != "root-sess-42" {
				t.Fatalf("call %d x-affinity = %v, want [root-sess-42]", i+1, got)
			}
			if got := extractPromptCacheKey(t, call.Body); got != wantKey {
				t.Fatalf("call %d prompt_cache_key mutated: %q != %q", i+1, got, wantKey)
			}
			if call.ForceFreshConn != (i > 0) {
				t.Fatalf("call %d ForceFreshConn = %v, want %v", i+1, call.ForceFreshConn, i > 0)
			}
		}
		logs := rt.Telemetry.Recent(5)
		wantReasons := []string{
			"att1:first_byte_timeout@45000ms",
			"att2:first_byte_timeout@45000ms",
		}
		if len(logs) != 1 || logs[0].Attempts != 3 || !reflect.DeepEqual(logs[0].RetryReasons, wantReasons) {
			t.Fatalf("logged entry = %#v, want attempts=3 retry_reasons=%#v", logs, wantReasons)
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.FirstByteRetries != 2 || diag.Counters.PoolResets != 0 {
			t.Fatalf("counters = %#v", diag.Counters)
		}
	})

	t.Run("exhausted_3_retries_returns_request_scoped_504_no_cooldown", func(t *testing.T) {
		t.Parallel()
		now, advance := newFakeClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
		var count atomic.Int32
		rt, _ := newTestRuntime(t, Options{
			Now: now,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count.Add(1)
				advance(45 * time.Second)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(45 * time.Second)
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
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
		if count.Load() != 4 {
			t.Fatalf("attempts = %d, want 4 (1 initial + 3 retries)", count.Load())
		}
		if rt.Routing.IsCooling("s1") {
			t.Fatal("first-byte timeout must NEVER cool the credential")
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.FirstByteRetries != 3 || diag.Counters.PoolResets != 0 {
			t.Fatalf("counters = %#v", diag.Counters)
		}
		logs := rt.Telemetry.Recent(5)
		if len(logs) != 1 || logs[0].Status != 504 || logs[0].Attempts != 4 || len(logs[0].RetryReasons) != 3 {
			t.Fatalf("exhausted 504 log = %#v", logs)
		}
	})

	t.Run("total_300s_budget_guard_replaces_90s_cliff", func(t *testing.T) {
		t.Parallel()
		// 120s budget (>90s!): Attempt 1 (120s) + Attempt 2 budget (120s) = 240s <= 300s -> allows 1 retry;
		// Attempt 2 (240s elapsed) + Attempt 3 budget (120s) = 360s > 300s -> stops after 2 attempts.
		now, advance := newFakeClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
		var count atomic.Int32
		rt, _ := newTestRuntime(t, Options{
			Now: now,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count.Add(1)
				advance(120 * time.Second)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(120 * time.Second)
			},
		})
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 120
		s.FirstByteRetries = 3
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		})
		_ = rt.HandleMethod("executor.execute_stream", req)
		if count.Load() != 2 {
			t.Fatalf("120s budget attempts = %d, want 2 (120+120<=300 allows 1 retry, 240+120>300 stops)", count.Load())
		}

		// 160s budget: Attempt 1 (160s) + next (160s) = 320s > 300s -> 0 retries.
		now2, advance2 := newFakeClock(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
		var count2 atomic.Int32
		rt2, _ := newTestRuntime(t, Options{
			Now: now2,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count2.Add(1)
				advance2(160 * time.Second)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(160 * time.Second)
			},
		})
		s2 := s
		s2.FirstByteSeconds = 160
		rt2.Config.Set(s2)
		_ = rt2.HandleMethod("executor.execute_stream", req)
		if count2.Load() != 1 {
			t.Fatalf("160s budget attempts = %d, want 1 (160+160>300 allows 0 retries)", count2.Load())
		}
		if logs := rt2.Telemetry.Recent(5); len(logs) != 1 || len(logs[0].RetryReasons) != 0 {
			t.Fatalf("single-attempt log should omit retry_reasons: %#v", logs)
		}
	})

	t.Run("stops_immediately_when_downstream_is_done", func(t *testing.T) {
		t.Parallel()
		var count atomic.Int32
		rt, _ := newTestRuntime(t, Options{
			ContextPoller: func(string) (bool, error) {
				return true, nil
			},
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				count.Add(1)
				return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(45 * time.Second)
			},
		})
		rt.Schema.SetHostVersion(11)
		s := config.DefaultSettings()
		s.IgnoreProxy = true
		s.FirstByteSeconds = 45
		s.FirstByteRetries = 3
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_k1", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":            "m",
			"SourceFormat":     "openai",
			"host_callback_id": "cb-done",
			"OriginalRequest":  []byte(`{"messages":[{"role":"user","content":"hello"}]}`),
		})
		raw := rt.HandleMethod("executor.execute_stream", req)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || env.OK || env.Error.HTTPStatus != http.StatusGatewayTimeout {
			t.Fatalf("got %s, want 504", raw)
		}
		if count.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 when downstream is already done", count.Load())
		}
		if diag := rt.Transport.Diagnostics(s); diag.Counters.FirstByteRetries != 0 {
			t.Fatalf("FirstByteRetries = %d, want 0", diag.Counters.FirstByteRetries)
		}
	})

	t.Run("transient_5xx_and_transport_retries_force_fresh_conn_keep_backoff_and_record_reasons", func(t *testing.T) {
		t.Parallel()
		backoff := 20 * time.Millisecond
		var attempts502 []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			UpstreamRetryBackoff: &backoff,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				attempts502 = append(attempts502, opts)
				if len(attempts502) == 1 {
					return http.StatusBadGateway, transport.TraceInfo{}, errors.New("bad gateway")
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
		s.Credentials = []config.Credential{{ID: "s1", Label: "S1", APIKey: "mstrl_secret_xyz", Priority: 10}}
		s.Models = []config.ModelAlias{{Client: "m", Upstream: "deepseek-v4-1-flash-1017"}}
		rt.Config.Set(s)

		req, _ := json.Marshal(map[string]any{
			"Model":           "m",
			"SourceFormat":    "openai",
			"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
		})
		t0 := time.Now()
		raw := rt.HandleMethod("executor.execute_stream", req)
		elapsed := time.Since(t0)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("expected 502 retry success, got: %s", raw)
		}
		if elapsed < backoff {
			t.Fatalf("502 retry skipped backoff: elapsed=%v < %v", elapsed, backoff)
		}
		if len(attempts502) != 2 || attempts502[0].ForceFreshConn || !attempts502[1].ForceFreshConn {
			t.Fatalf("ForceFreshConn = [%v, %v], want [false, true]", attempts502[0].ForceFreshConn, attempts502[1].ForceFreshConn)
		}
		if len(attempts502[1].Entry.RetryReasons) != 1 || !strings.HasPrefix(attempts502[1].Entry.RetryReasons[0], "att1:http_502@") {
			t.Fatalf("502 retry_reasons = %#v", attempts502[1].Entry.RetryReasons)
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.UpstreamRetries != 1 || diag.Counters.FirstByteRetries != 0 {
			t.Fatalf("502 counters = %#v, want upstream_retries=1 first_byte_retries=0", diag.Counters)
		}

		// Transport error (HTTP/2 RST_STREAM containing secret) on non-stream retry.
		var doCalls []transport.DoOptions
		rtTr, _ := newTestRuntime(t, Options{
			DoFunc: func(_ context.Context, opts transport.DoOptions) (transport.HTTPResult, error) {
				doCalls = append(doCalls, opts)
				if len(doCalls) == 1 {
					return transport.HTTPResult{Transport: "direct"}, errors.New("http2: stream error RST_STREAM key=mstrl_secret_xyz")
				}
				return transport.HTTPResult{
					StatusCode: http.StatusOK,
					Body:       []byte(`{"choices":[{"message":{"content":"recovered"}}]}`),
					Transport:  "direct",
				}, nil
			},
		})
		rtTr.Config.Set(s)
		rawTr := rtTr.HandleMethod("executor.execute", req)
		var envTr abi.Envelope
		if err := json.Unmarshal(rawTr, &envTr); err != nil || !envTr.OK {
			t.Fatalf("transport retry failed: %s", rawTr)
		}
		if len(doCalls) != 2 || doCalls[0].ForceFreshConn || !doCalls[1].ForceFreshConn {
			t.Fatalf("transport ForceFreshConn = [%v, %v], want [false, true]", doCalls[0].ForceFreshConn, doCalls[1].ForceFreshConn)
		}
		trLogs := rtTr.Telemetry.Recent(5)
		if len(trLogs) != 1 || len(trLogs[0].RetryReasons) != 1 || !strings.HasPrefix(trLogs[0].RetryReasons[0], "att1:transport_err:h2@") {
			t.Fatalf("transport retry_reasons = %#v", trLogs)
		}
		if strings.Contains(trLogs[0].RetryReasons[0], "mstrl_secret_xyz") {
			t.Fatalf("secret leaked into retry_reasons: %q", trLogs[0].RetryReasons[0])
		}
		if d := rtTr.Transport.Diagnostics(s); d.Counters.UpstreamRetries != 1 || d.Counters.FirstByteRetries != 0 {
			t.Fatalf("transport counters = %#v", d.Counters)
		}
	})

	t.Run("first_byte_retry_skips_backoff_and_failover_preserves_affinity_and_reasons", func(t *testing.T) {
		t.Parallel()
		slowBackoff := 300 * time.Millisecond
		var attempts []transport.StreamOptions
		rt, _ := newTestRuntime(t, Options{
			UpstreamRetryBackoff: &slowBackoff,
			StreamFunc: func(opts transport.StreamOptions) (int, transport.TraceInfo, error) {
				attempts = append(attempts, opts)
				switch len(attempts) {
				case 1:
					return 0, transport.TraceInfo{}, transport.FirstByteTimeoutError(45 * time.Second)
				case 2:
					return http.StatusServiceUnavailable, transport.TraceInfo{}, errors.New("upstream unavailable")
				default:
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
		s.FirstByteSeconds = 45
		s.FirstByteRetries = 3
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
		t0 := time.Now()
		raw := rt.HandleMethod("executor.execute_stream", req)
		elapsed := time.Since(t0)
		var env abi.Envelope
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("expected failover success, got: %s", raw)
		}
		if elapsed >= slowBackoff {
			t.Fatalf("first-byte retry unexpectedly slept backoff: elapsed=%v >= %v", elapsed, slowBackoff)
		}
		if len(attempts) != 3 {
			t.Fatalf("attempts = %d, want 3", len(attempts))
		}
		for i, att := range attempts {
			if got := att.Headers["x-affinity"]; len(got) != 1 || got[0] != "sticky-pod-9ab" {
				t.Fatalf("attempt %d x-affinity = %v, want [sticky-pod-9ab]", i+1, got)
			}
		}
		reasons := attempts[2].Entry.RetryReasons
		if len(reasons) != 2 || !strings.HasPrefix(reasons[0], "att1:first_byte_timeout@") || !strings.HasPrefix(reasons[1], "att2:http_503@") {
			t.Fatalf("failover retry_reasons = %#v", reasons)
		}
		diag := rt.Transport.Diagnostics(s)
		if diag.Counters.FirstByteRetries != 1 || diag.Counters.UpstreamRetries != 0 || diag.Counters.Failovers != 1 || diag.Counters.PoolResets != 0 {
			t.Fatalf("counters = %#v", diag.Counters)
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

	rt, cfgPath := newTestRuntime(t, Options{Version: "0.8.2"})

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

	// 1. put-settings with all v0.8.2 knobs.
	st, state := callAPI(map[string]any{
		"action":                    "put-settings",
		"base_url":                  upstreamSrv.URL + "/v1",
		"console_url":               upstreamSrv.URL,
		"endpoint":                  "openai",
		"routing_strategy":          "round-robin",
		"ignore_proxy":              true,
		"first_byte_seconds":        45,
		"first_byte_retries":        3,
		"stream_idle_seconds":       180,
		"h2_ping_interval_seconds":  20,
		"idle_conn_timeout_seconds": 30,
		"vibe_billing":              true,
	})
	if st != 200 || state["routing_strategy"] != "round-robin" || state["first_byte_retries"] != float64(3) || state["schema_version"] != float64(11) {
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
}
