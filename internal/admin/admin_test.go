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
}
