package routing

import (
	"testing"
	"time"

	"github.com/kaecho/mistral/internal/config"
)

func TestPriorityAndRoundRobinStrategies(t *testing.T) {
	t.Parallel()
	s := config.DefaultSettings()
	s.Credentials = []config.Credential{
		{ID: "top-a", Label: "Top A", APIKey: "ka", Priority: 20},
		{ID: "top-b", Label: "Top B", APIKey: "kb", Priority: 20},
		{ID: "top-c", Label: "Top C", APIKey: "kc", Priority: 20},
		{ID: "backup", Label: "Backup", APIKey: "kd", Priority: 5},
		{ID: "disabled", Label: "Disabled", APIKey: "ke", Priority: 100, Disabled: true},
	}

	// Priority mode keeps stable priority order.
	tr := NewTracker()
	s.RoutingStrategy = config.RoutingPriority
	got1 := tr.Candidates(s, true)
	got2 := tr.Candidates(s, true)
	if len(got1) != 4 || got1[0].ID != "top-a" || got2[0].ID != "top-a" || got1[3].ID != "backup" {
		t.Fatalf("priority mode = %v / %v", got1, got2)
	}

	// Round-robin rotates within equal-priority tier while preserving tier order.
	s.RoutingStrategy = config.RoutingRoundRobin
	r1 := tr.Candidates(s, true)
	r2 := tr.Candidates(s, true)
	r3 := tr.Candidates(s, true)
	r4 := tr.Candidates(s, true)
	if r1[0].ID != "top-a" || r2[0].ID != "top-b" || r3[0].ID != "top-c" || r4[0].ID != "top-a" {
		t.Fatalf("round-robin first picks = %s, %s, %s, %s", r1[0].ID, r2[0].ID, r3[0].ID, r4[0].ID)
	}
	if r1[3].ID != "backup" || r2[3].ID != "backup" {
		t.Fatalf("lower priority tier must stay after higher tier: %v", r2)
	}
}

func TestStatusClassificationIncludes402Failover(t *testing.T) {
	t.Parallel()
	if !CredentialFaultStatus(402) || !RetryableStatus(402) {
		t.Fatal("402 Payment Required must trigger failover on the current request")
	}
	if TransientUpstreamStatus(402) {
		t.Fatal("402 must NOT retry on the same credential")
	}
	if !TransientUpstreamStatus(503) || !TransientUpstreamStatus(0) || !TransientUpstreamStatus(408) {
		t.Fatal("503/0/408 must be transient")
	}
	if RetryableStatus(400) || RetryableStatus(422) {
		t.Fatal("400/422 client errors must not trigger failover")
	}
}

func TestHealthMetricsCooldownAndReset(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })

	cred := config.Credential{ID: "k1", Label: "Key 1", APIKey: "mstrl_1"}
	tr.RecordSuccess("k1")
	tr.RecordLatency("k1", 120*time.Millisecond)
	v := tr.View(cred, false)
	if v.State != StateHealthy || v.Successes != 1 || v.LastLatencyMs != 120 || v.LastSuccess == "" {
		t.Fatalf("healthy view = %#v", v)
	}

	// Failure 1 -> 60s cooldown, Failure 2 -> 120s cooldown.
	tr.RecordFailure("k1", 429, "rate limited", 60)
	v1 := tr.View(cred, false)
	if v1.State != StateCooling || v1.Failures != 1 || v1.TotalFailures != 1 || v1.CooldownLeftSeconds != 60 {
		t.Fatalf("cooling view 1 = %#v", v1)
	}
	tr.RecordFailure("k1", 500, "err", 60)
	v2 := tr.View(cred, false)
	if v2.Failures != 2 || v2.TotalFailures != 2 || v2.CooldownLeftSeconds != 120 {
		t.Fatalf("cooling view 2 = %#v", v2)
	}

	// Quota paused state takes precedence over cooling.
	vp := tr.View(cred, true)
	if vp.State != StateQuotaPaused {
		t.Fatalf("quota paused view = %#v", vp)
	}

	// Empty Reset clears all.
	tr.Reset("")
	vr := tr.View(cred, false)
	if vr.State != StateHealthy || vr.Failures != 0 || vr.TotalFailures != 0 {
		t.Fatalf("reset view = %#v", vr)
	}
}
