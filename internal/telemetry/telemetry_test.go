package telemetry

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStoreFilteringAnalyticsPercentilesAndClear(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "requests.jsonl")
	store := NewStore(func() string { return logPath }, func() int { return 200 })

	reusedTrue := true
	reusedFalse := false
	entries := []RequestLog{
		{Model: "m1", Upstream: "u1", Credential: "s1", Status: 200, TTFBMs: 100, DurationMs: 500, Stream: true, Billing: "vibe", PromptTokens: 1000, CachedTokens: 800, CompletionTokens: 100, Protocol: "HTTP/2.0", ReusedConn: &reusedTrue},
		{Model: "m1", Upstream: "u1", Credential: "s1", Status: 200, TTFBMs: 200, DurationMs: 700, Stream: true, Billing: "vibe", PromptTokens: 1000, CachedTokens: 900, CompletionTokens: 100, Protocol: "HTTP/2.0", ReusedConn: &reusedTrue},
		{Model: "m2", Upstream: "u2", Credential: "s2", Status: 504, TTFBMs: 0, DurationMs: 180000, Attempts: 4, Stream: true, Billing: "", Error: "upstream first byte timeout", ReusedConn: &reusedFalse, RetryReasons: []string{"att1:first_byte_timeout@45012ms", "att2:http_502@1200ms", "att3:first_byte_timeout@45005ms"}},
		{Model: "m1", Upstream: "u1", Credential: "s1", Status: 499, TTFBMs: 400, DurationMs: 1000, Stream: true, Billing: "vibe", Error: "downstream stream closed"},
		{Model: "m1", Upstream: "u1", Credential: "s1", Status: 400, TTFBMs: 50, DurationMs: 50, Stream: false, Billing: "", Error: "bad input"},
		{Model: "m1", Upstream: "u1", Credential: "s1", Status: 200, TTFBMs: 90, DurationMs: 120, Stream: false, Billing: "vibe", Probe: true},
	}
	for _, e := range entries {
		store.Append(e)
	}

	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("requests.jsonl mode = %o, want 0600", perm)
		}
	}

	// Unfiltered query (includes probe in logs, excludes probe from summary).
	res := store.Query(LogFilter{Limit: 100})
	if res.TotalStored != 6 || res.TotalMatched != 6 || len(res.Logs) != 6 {
		t.Fatalf("unfiltered counts: stored=%d matched=%d len=%d", res.TotalStored, res.TotalMatched, len(res.Logs))
	}
	if res.Summary.Requests != 5 || res.Summary.Success != 2 || res.Summary.Errors != 3 {
		t.Fatalf("summary counts = %#v", res.Summary)
	}
	sc := res.Summary.StatusCounts
	if sc.TwoXX != 2 || sc.FourXX != 1 || sc.Four99 != 1 || sc.Five04 != 1 || sc.FiveXX != 0 {
		t.Fatalf("status_counts = %#v", sc)
	}
	if res.Summary.P50TTFBMs == nil || res.Summary.P95TTFBMs == nil || res.Summary.P95DurationMs == nil {
		t.Fatalf("percentiles missing: %#v", res.Summary)
	}
	if len(res.Summary.ByModel) != 2 || len(res.Summary.ByCredential) != 2 {
		t.Fatalf("breakdowns = models:%v creds:%v", res.Summary.ByModel, res.Summary.ByCredential)
	}
	if len(res.FiltersAvailable.Models) != 2 || len(res.FiltersAvailable.Credentials) != 2 {
		t.Fatalf("filters_available = %#v", res.FiltersAvailable)
	}

	// Filtered: status_class=504, billing=api, include_probes=false, plus query matching retry_reasons.
	noProbes := false
	res504 := store.Query(LogFilter{StatusClass: "504", Billing: "api", IncludeProbes: &noProbes, Query: "http_502"})
	if res504.TotalMatched != 1 || len(res504.Logs) != 1 || res504.Logs[0].Status != 504 || len(res504.Logs[0].RetryReasons) != 3 || res504.Logs[0].RetryReasons[0] != "att1:first_byte_timeout@45012ms" {
		t.Fatalf("504 filter = %#v", res504)
	}

	// Clear logs atomically.
	cleared, err := store.Clear()
	if err != nil || cleared != 6 {
		t.Fatalf("Clear() = %d, %v", cleared, err)
	}
	after := store.Query(LogFilter{})
	if after.TotalStored != 0 || len(after.Logs) != 0 {
		t.Fatalf("after clear = %#v", after)
	}
	entriesDir, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entriesDir {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("stray temp file in telemetry dir: %s", entry.Name())
		}
	}
}

func TestStoreTrimAndClearReadOnlyDirInPlaceFallback(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("real 0555 directory permission enforcement requires non-root POSIX")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "requests.jsonl")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
	})

	store := NewStore(func() string { return logPath }, func() int { return 2 })
	for i := 0; i < 4; i++ {
		store.Append(RequestLog{Model: "m1", Credential: "s1", Status: 200})
	}
	store.Trim(2)
	res := store.Query(LogFilter{Limit: 10})
	if res.TotalStored != 2 {
		t.Fatalf("after Trim(2) in read-only dir: TotalStored = %d, want 2", res.TotalStored)
	}

	cleared, err := store.Clear()
	if err != nil || cleared != 2 {
		t.Fatalf("Clear() in read-only dir = %d, %v", cleared, err)
	}
	if after := store.Query(LogFilter{}); after.TotalStored != 0 {
		t.Fatalf("after Clear() TotalStored = %d, want 0", after.TotalStored)
	}
}
