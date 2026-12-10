package billing

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kaecho/mistral/internal/config"
)

func TestDynamicApplicableResolutionOnVibeBillingToggle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := now.Add(48 * time.Hour)

	mgr := NewManager(nil, nil)
	mgr.SetClock(func() time.Time { return now })

	// Snapshot fetched when API is 100% spent and Vibe is 15% used.
	snap := QuotaSnapshot{
		PlanName:   "Pro",
		PlanType:   "CHAT",
		Applicable: "vibe", // cached while vibe-billing was true
		API:        &QuotaBudget{UsagePercentage: 100, InitialBudget: 15, Currency: "USD", ResetAt: reset},
		Vibe:       &QuotaBudget{UsagePercentage: 15, InitialBudget: 150, Currency: "USD", ResetAt: reset},
		FetchedAt:  now,
	}
	mgr.SetSnapshot("s1", snap)

	s := config.DefaultSettings()
	s.QuotaMonitoring = true
	s.VibeBilling = true
	if mgr.ExhaustedFor(s, "s1") {
		t.Fatal("vibe-billing=true must use Vibe budget (15%), not spent API budget")
	}
	if v := mgr.View("s1", true, true); v.Applicable != "vibe" || v.AutoDisabled {
		t.Fatalf("vibe view = %#v", v)
	}

	// Toggle vibe-billing=false WITHOUT a network refresh: must immediately resolve to API (100% -> exhausted)!
	s.VibeBilling = false
	if !mgr.ExhaustedFor(s, "s1") {
		t.Fatal("toggling vibe-billing=false must dynamically resolve against API budget (100%) immediately")
	}
	if v := mgr.View("s1", true, false); v.Applicable != "api" || !v.AutoDisabled {
		t.Fatalf("api view after toggle = %#v", v)
	}
	// CPA quota_provider response must also dynamically mark "billed" on API!
	resp := FetchResponse(s, config.Credential{ID: "s1", Label: "S1"}, snap)
	groups := resp["groups"].([]map[string]any)
	apiDesc := groups[0]["buckets"].([]map[string]any)[0]["description"].(string)
	vibeDesc := groups[1]["buckets"].([]map[string]any)[0]["description"].(string)
	if !strings.Contains(apiDesc, "billed") || strings.Contains(vibeDesc, "billed") {
		t.Fatalf("CPA quota descriptions stale: api=%q vibe=%q", apiDesc, vibeDesc)
	}
}

func TestQuotaCacheAtomicPersistenceAndPermissions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cacheFile := filepath.Join(dir, "quota.json")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	mgr1 := NewManager(func() string { return cacheFile }, nil)
	mgr1.SetClock(func() time.Time { return now })
	mgr1.SetSnapshot("k1", QuotaSnapshot{
		PlanName:  "EDU",
		Vibe:      &QuotaBudget{UsagePercentage: 22.5, InitialBudget: 150, Currency: "USD"},
		FetchedAt: now,
	})

	info, err := os.Stat(cacheFile)
	if err != nil {
		t.Fatalf("quota.json missing: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("quota.json mode = %o, want 0600", perm)
		}
	}

	// Fresh Manager simulating restart reloads quota.json.
	mgr2 := NewManager(func() string { return cacheFile }, nil)
	snap, ok := mgr2.SnapshotFor("k1")
	if !ok || snap.PlanName != "EDU" || snap.Vibe == nil || snap.Vibe.UsagePercentage != 22.5 {
		t.Fatalf("reloaded snapshot = %#v ok=%v", snap, ok)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("stray temp file in quota dir: %s", entry.Name())
		}
	}
}

func TestQuotaCacheReadOnlyDirInPlaceFallback(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("real 0555 directory permission enforcement requires non-root POSIX")
	}
	dir := t.TempDir()
	cacheFile := filepath.Join(dir, "quota.json")
	if err := os.WriteFile(cacheFile, []byte(`{"snapshots":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
	})

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	mgr1 := NewManager(func() string { return cacheFile }, nil)
	mgr1.SetClock(func() time.Time { return now })
	mgr1.SetSnapshot("k1", QuotaSnapshot{
		PlanName:  "Pro",
		API:       &QuotaBudget{UsagePercentage: 42, InitialBudget: 15, Currency: "USD"},
		FetchedAt: now,
	})

	mgr2 := NewManager(func() string { return cacheFile }, nil)
	snap, ok := mgr2.SnapshotFor("k1")
	if !ok || snap.PlanName != "Pro" || snap.API == nil || snap.API.UsagePercentage != 42 {
		t.Fatalf("in-place persisted snapshot = %#v ok=%v", snap, ok)
	}
}

func TestBillingRedactsSecretsAndClearSuspectAndMonitorShutdown(t *testing.T) {
	t.Parallel()
	secret := "mstrl_billing_secret_xyz"
	mgr := NewManager(nil, func(_ context.Context, _ config.Settings, _ config.Credential, _, _ string) (int, []byte, error) {
		return http.StatusInternalServerError, []byte("invalid key " + secret), nil
	})
	s := config.DefaultSettings()
	cred := config.Credential{ID: "k1", Label: "K1", APIKey: secret}

	snap := mgr.RefreshCredential(context.Background(), s, cred, "")
	if snap.Error == "" || strings.Contains(snap.Error, secret) || !strings.Contains(snap.Error, "[REDACTED]") {
		t.Fatalf("billing error leaked secret: %q", snap.Error)
	}

	mgr.MarkSuspect("k1")
	if !mgr.SuspectBlocked("k1") {
		t.Fatal("expected suspect blocked")
	}
	mgr.ClearSuspect("k1")
	if mgr.SuspectBlocked("k1") {
		t.Fatal("ClearSuspect did not clear 402 mark")
	}

	// Monitor start + Shutdown must exit promptly without leaking goroutines.
	mgr.StartMonitor(func() config.Settings { return s })
	done := make(chan struct{})
	go func() {
		mgr.Shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown hung waiting for billing monitor goroutine")
	}
}
