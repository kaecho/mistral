package cache

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAffinityEpochStoreTTLAndEviction(t *testing.T) {
	t.Parallel()

	t.Run("ttl_expiry_and_sliding_refresh", func(t *testing.T) {
		t.Parallel()
		current := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		store := NewAffinityEpochStoreWith(DefaultAffinityEpochTTL, DefaultAffinityEpochMaxEntries, func() time.Time {
			return current
		})

		if got := store.Epoch("sess-1"); got != 0 {
			t.Fatalf("absent epoch = %d, want 0", got)
		}
		if got := store.Rotate(""); got != 0 {
			t.Fatalf("empty key rotate = %d, want 0", got)
		}
		if got := store.ActiveCount(); got != 0 {
			t.Fatalf("ActiveCount = %d, want 0", got)
		}

		if got := store.Rotate("sess-1"); got != 1 {
			t.Fatalf("first rotate = %d, want 1", got)
		}
		if got := store.Epoch("sess-1"); got != 1 || store.ActiveCount() != 1 {
			t.Fatalf("epoch=%d active=%d, want 1, 1", got, store.ActiveCount())
		}

		// Still active at 29m59s.
		current = current.Add(29*time.Minute + 59*time.Second)
		if got := store.Epoch("sess-1"); got != 1 {
			t.Fatalf("epoch at 29m59s = %d, want 1", got)
		}

		// Rotating again refreshes sliding TTL and increments to 2.
		if got := store.Rotate("sess-1"); got != 2 {
			t.Fatalf("second rotate = %d, want 2", got)
		}
		current = current.Add(29 * time.Minute)
		if got := store.Epoch("sess-1"); got != 2 {
			t.Fatalf("epoch after sliding refresh = %d, want 2", got)
		}

		// Expires at exactly 30m after last rotate.
		current = current.Add(1 * time.Minute)
		if got := store.Epoch("sess-1"); got != 0 {
			t.Fatalf("expired epoch = %d, want 0", got)
		}
		if got := store.ActiveCount(); got != 0 {
			t.Fatalf("expired ActiveCount = %d, want 0", got)
		}

		// Rotating after expiry starts cleanly at epoch 1.
		if got := store.Rotate("sess-1"); got != 1 {
			t.Fatalf("post-expiry rotate = %d, want 1", got)
		}

		store.Reset()
		if got := store.ActiveCount(); got != 0 || store.Epoch("sess-1") != 0 {
			t.Fatalf("after Reset: active=%d epoch=%d", got, store.Epoch("sess-1"))
		}
	})

	t.Run("bounded_1024_evicts_oldest", func(t *testing.T) {
		t.Parallel()
		current := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		store := NewAffinityEpochStoreWith(DefaultAffinityEpochTTL, DefaultAffinityEpochMaxEntries, func() time.Time {
			return current
		})

		for i := 0; i < DefaultAffinityEpochMaxEntries; i++ {
			store.Rotate(fmt.Sprintf("sess-%04d", i))
			current = current.Add(time.Millisecond)
		}
		if got := store.ActiveCount(); got != DefaultAffinityEpochMaxEntries {
			t.Fatalf("ActiveCount = %d, want %d", got, DefaultAffinityEpochMaxEntries)
		}

		// Refresh sess-0000 so sess-0001 becomes the oldest entry.
		if got := store.Rotate("sess-0000"); got != 2 {
			t.Fatalf("re-rotate sess-0000 = %d, want 2", got)
		}
		current = current.Add(time.Millisecond)

		// Adding one more entry exceeds 1024 and must evict sess-0001 (oldest).
		store.Rotate("sess-overflow")
		if got := store.ActiveCount(); got != DefaultAffinityEpochMaxEntries {
			t.Fatalf("ActiveCount after overflow = %d, want %d", got, DefaultAffinityEpochMaxEntries)
		}
		if got := store.Epoch("sess-0001"); got != 0 {
			t.Fatalf("oldest entry sess-0001 survived eviction with epoch %d", got)
		}
		if got := store.Epoch("sess-0000"); got != 2 {
			t.Fatalf("refreshed entry sess-0000 lost: epoch %d", got)
		}
		if got := store.Epoch("sess-overflow"); got != 1 {
			t.Fatalf("newest entry sess-overflow lost: epoch %d", got)
		}
	})

	t.Run("prunes_expired_before_evicting_active", func(t *testing.T) {
		t.Parallel()
		current := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		store := NewAffinityEpochStoreWith(10*time.Minute, 2, func() time.Time {
			return current
		})
		store.Rotate("old-expired")
		current = current.Add(11 * time.Minute)
		store.Rotate("fresh-1")
		current = current.Add(time.Second)
		store.Rotate("fresh-2")
		if got := store.ActiveCount(); got != 2 {
			t.Fatalf("ActiveCount = %d, want 2", got)
		}
		if store.Epoch("fresh-1") != 1 || store.Epoch("fresh-2") != 1 {
			t.Fatalf("fresh entries evicted instead of expired entry")
		}
	})

	t.Run("concurrent_access_race_safe", func(t *testing.T) {
		t.Parallel()
		store := NewAffinityEpochStore()
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 0; i < 100; i++ {
					key := fmt.Sprintf("session-%d-%d", id, i%25)
					_ = store.Epoch(key)
					_ = store.Rotate(key)
					_ = store.ActiveCount()
				}
			}(g)
		}
		wg.Wait()
		if store.ActiveCount() == 0 {
			t.Fatal("expected active entries after concurrent rotations")
		}
		store.Reset()
		if store.ActiveCount() != 0 {
			t.Fatalf("ActiveCount after Reset = %d, want 0", store.ActiveCount())
		}
	})
}

func TestApplyAffinityEpochAndReplacePromptCacheKey(t *testing.T) {
	t.Parallel()

	if got := ApplyAffinityEpoch("base-key", 0); got != "base-key" {
		t.Fatalf("epoch 0 changed key: %q", got)
	}
	if got := ApplyAffinityEpoch("base-key", -2); got != "base-key" {
		t.Fatalf("negative epoch changed key: %q", got)
	}
	if got := ApplyAffinityEpoch("", 1); got != "" {
		t.Fatalf("empty baseKey changed: %q", got)
	}

	e1a := ApplyAffinityEpoch("sticky-pod-9ab", 1)
	e1b := ApplyAffinityEpoch("sticky-pod-9ab", 1)
	e2 := ApplyAffinityEpoch("sticky-pod-9ab", 2)
	other := ApplyAffinityEpoch("sticky-pod-xyz", 1)

	if e1a != e1b {
		t.Fatalf("not deterministic: %q vs %q", e1a, e1b)
	}
	if e1a == "sticky-pod-9ab" || e1a == e2 || e1a == other {
		t.Fatalf("collisions: e1=%q e2=%q other=%q", e1a, e2, other)
	}
	if len(e1a) > 48 || !strings.HasSuffix(e1a, "-e1") || !isHeaderToken(e1a) {
		t.Fatalf("invalid rotated key format: %q (len=%d)", e1a, len(e1a))
	}

	payload := []byte(`{"model":"m","prompt_cache_key":"base-key","messages":[{"role":"user","content":"hi"}]}`)
	updated := ReplacePromptCacheKey(payload, e1a)
	var doc map[string]any
	if err := json.Unmarshal(updated, &doc); err != nil {
		t.Fatal(err)
	}
	if doc[PromptCacheKeyField] != e1a || doc["model"] != "m" {
		t.Fatalf("updated payload = %#v", doc)
	}
}
