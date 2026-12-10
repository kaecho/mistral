package admin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/billing"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/probe"
	"github.com/kaecho/mistral/internal/routing"
	"github.com/kaecho/mistral/internal/telemetry"
	"github.com/kaecho/mistral/internal/transport"
)

func TestAdminBatchModelsLogsClearAndDelete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("plugins:\n  configs:\n    mistral:\n      enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := config.NewPathResolver(config.PathOptions{ConfigPathOverride: cfgPath})
	cfgStore := config.NewStore(paths)
	rt := routing.NewTracker()
	tr := transport.NewManager(transport.Options{Version: "0.8.0"})
	t.Cleanup(tr.Shutdown)
	tel := telemetry.NewStore(paths.RequestLogPath, func() int { return 200 })
	bill := billing.NewManager(paths.QuotaCachePath, nil)
	t.Cleanup(bill.Shutdown)

	h := NewHandler(Dependencies{
		Version:   "0.8.0",
		Schema:    &abi.SchemaTracker{},
		Config:    cfgStore,
		Routing:   rt,
		Billing:   bill,
		Telemetry: tel,
		Transport: tr,
		Probe:     probe.NewRunner(tr, rt, tel),
	})

	call := func(req map[string]any) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(req)
		st, body := h.HandleAPI(context.Background(), raw, "")
		var out map[string]any
		_ = json.Unmarshal(body, &out)
		return st, out
	}

	// put-models batch add skips duplicates cleanly.
	st, out := call(map[string]any{
		"action": "put-models",
		"items": []map[string]any{
			{"id": "batch-a", "upstream_id": "up-a", "reasoning": "high"},
			{"id": "batch-a", "upstream_id": "ignored-dup"},
			{"id": "batch-b", "upstream_id": "up-b"},
		},
	})
	if st != 200 {
		t.Fatalf("put-models status=%d out=%#v", st, out)
	}

	// delete-model removes target.
	st, _ = call(map[string]any{"action": "delete-model", "id": "batch-b"})
	if st != 200 {
		t.Fatalf("delete-model status=%d", st)
	}
	if _, ok := cfgStore.Get().FindModelAlias("batch-b"); ok {
		t.Fatal("batch-b should have been deleted")
	}

	// logs + clear-logs.
	tel.Append(telemetry.RequestLog{Model: "batch-a", Status: 200, TTFBMs: 100, DurationMs: 200})
	st, logResp := call(map[string]any{"action": "logs", "model": "batch-a"})
	if st != 200 || logResp["total_matched"] != float64(1) {
		t.Fatalf("logs = %d %#v", st, logResp)
	}
	st, clr := call(map[string]any{"action": "clear-logs"})
	if st != 200 || clr["ok"] != true || clr["cleared"] != float64(1) {
		t.Fatalf("clear-logs = %d %#v", st, clr)
	}

	// Reject unknown action & invalid settings.
	if st, _ := call(map[string]any{"action": "nope"}); st != 400 {
		t.Fatalf("unknown action status = %d, want 400", st)
	}
	if st, _ := call(map[string]any{"action": "put-settings", "routing_strategy": "random"}); st != 400 {
		t.Fatalf("invalid routing_strategy status = %d, want 400", st)
	}

	// Explicit empty base_url and <= 0 log_retention must fail validate-config & put-settings,
	// while omitting them in a partial patch must preserve existing valid values.
	st, valEmptyBase := call(map[string]any{"action": "validate-config", "base_url": ""})
	if st != 200 || valEmptyBase["valid"] != false {
		t.Fatalf("validate-config empty base_url = %d %#v, want valid=false", st, valEmptyBase)
	}
	if st, _ := call(map[string]any{"action": "put-settings", "base_url": ""}); st != 400 {
		t.Fatalf("put-settings empty base_url status = %d, want 400", st)
	}
	st, valZeroRet := call(map[string]any{"action": "validate-config", "log_retention": 0})
	if st != 200 || valZeroRet["valid"] != false {
		t.Fatalf("validate-config log_retention=0 = %d %#v, want valid=false", st, valZeroRet)
	}
	if st, _ := call(map[string]any{"action": "put-settings", "log_retention": 0}); st != 400 {
		t.Fatalf("put-settings log_retention=0 status = %d, want 400", st)
	}
	if st, out := call(map[string]any{"action": "put-settings", "failover": false}); st != 200 || out["base_url"] != config.DefaultBaseURL || out["log_retention"] != float64(config.DefaultLogRetention) {
		t.Fatalf("partial put-settings clobbered omitted fields: %d %#v", st, out)
	}

	// Verify v0.8.2 defaults, 0..3 first_byte_retries validation, and removal of legacy affinity_rotate_on_timeout.
	st, stateOut := call(map[string]any{"action": "state"})
	if st != 200 || stateOut["first_byte_seconds"] != float64(45) || stateOut["first_byte_retries"] != float64(3) || stateOut["stream_idle_seconds"] != float64(180) {
		t.Fatalf("initial state defaults mismatch: %d %#v", st, stateOut)
	}
	if _, exists := stateOut["affinity_rotate_on_timeout"]; exists {
		t.Fatalf("removed affinity_rotate_on_timeout present in state: %#v", stateOut)
	}
	trMap := stateOut["transport"].(map[string]any)
	if _, exists := trMap["affinity_rotate_on_timeout"]; exists {
		t.Fatalf("removed affinity_rotate_on_timeout present in transport diagnostics: %#v", trMap)
	}
	if _, exists := trMap["active_affinity_rotations"]; exists {
		t.Fatalf("removed active_affinity_rotations present in transport diagnostics: %#v", trMap)
	}
	countersMap := trMap["counters"].(map[string]any)
	if countersMap["first_byte_retries"] != float64(0) {
		t.Fatalf("counters missing first_byte_retries=0: %#v", countersMap)
	}
	if _, exists := countersMap["affinity_escapes"]; exists {
		t.Fatalf("removed affinity_escapes present in counters: %#v", countersMap)
	}
	if _, exists := countersMap["affinity_rotations"]; exists {
		t.Fatalf("removed affinity_rotations present in counters: %#v", countersMap)
	}
	// Legacy affinity_rotate_on_timeout in JSON payload is silently ignored; first_byte_retries supports 0..3.
	st, updatedOut := call(map[string]any{
		"action":                     "put-settings",
		"ignore_proxy":               true,
		"first_byte_retries":         2,
		"affinity_rotate_on_timeout": true,
	})
	if st != 200 || updatedOut["first_byte_retries"] != float64(2) {
		t.Fatalf("put-settings first_byte_retries=2 = %d %#v", st, updatedOut)
	}
	if st, _ := call(map[string]any{"action": "put-settings", "first_byte_retries": 4}); st != 400 {
		t.Fatalf("put-settings first_byte_retries=4 status = %d, want 400", st)
	}
	// Partial patch omitting first_byte_retries must preserve 2.
	st, preservedOut := call(map[string]any{"action": "put-settings", "failover": true})
	if st != 200 || preservedOut["first_byte_retries"] != float64(2) {
		t.Fatalf("partial patch clobbered first_byte_retries: %d %#v", st, preservedOut)
	}
	// Explicitly set to 0.
	st, zeroOut := call(map[string]any{"action": "put-settings", "first_byte_retries": 0})
	if st != 200 || zeroOut["first_byte_retries"] != float64(0) {
		t.Fatalf("put-settings first_byte_retries=0 = %d %#v", st, zeroOut)
	}
}
