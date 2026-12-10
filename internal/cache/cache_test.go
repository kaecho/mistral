package cache

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPromptCacheKeyAndAffinity(t *testing.T) {
	t.Parallel()

	t.Run("keeps_explicit_client_key", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{"prompt_cache_key":"client-key-1","messages":[{"role":"user","content":"hi"}]}`)
		out, routing := ApplyPromptCacheRouting(body, nil, nil, nil, "deepseek-v4-1-flash-1017")
		if routing.Key != "client-key-1" || routing.KeySource != "client" {
			t.Fatalf("routing = %#v", routing)
		}
		if routing.Affinity != "client-key-1" || routing.AffinitySource != "client" {
			t.Fatalf("affinity = %#v", routing)
		}
		if string(out) != string(body) {
			t.Fatalf("unexpected re-encode when key unchanged: %s", out)
		}
	})

	t.Run("recovers_key_from_original", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
		orig := []byte(`{"prompt_cache_key":"orig-key","messages":[{"role":"user","content":"hi"}]}`)
		out, routing := ApplyPromptCacheRouting(body, orig, nil, nil, "deepseek-v4-1-flash-1017")
		if routing.Key != "orig-key" || routing.KeySource != "client" {
			t.Fatalf("routing = %#v", routing)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatal(err)
		}
		if doc[PromptCacheKeyField] != "orig-key" {
			t.Fatalf("doc = %#v", doc)
		}
	})

	t.Run("client_affinity_forwarded_verbatim_independent_of_key", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"}]}`)
		headers := map[string][]string{"X-Affinity": {"session-root-abc"}}
		_, routing := ApplyPromptCacheRouting(body, nil, nil, headers, "deepseek-v4-1-flash-1017")
		if routing.Affinity != "session-root-abc" || routing.AffinitySource != "client" {
			t.Fatalf("affinity = %#v", routing)
		}
		if routing.KeySource != "root" || !strings.HasPrefix(routing.Key, "mstrl-") {
			t.Fatalf("key = %#v", routing)
		}
	})

	t.Run("root_session_keeps_fork_and_parent_on_same_pod", func(t *testing.T) {
		t.Parallel()
		metaParent := map[string]any{"root_session_id": "root-42", "canonical_session_id": "sess-1"}
		metaFork := map[string]any{"root_session_id": "root-42", "canonical_session_id": "sess-2"}
		b1 := []byte(`{"messages":[{"role":"user","content":"prompt A"}]}`)
		b2 := []byte(`{"messages":[{"role":"user","content":"prompt B"}]}`)
		_, r1 := ApplyPromptCacheRouting(b1, nil, metaParent, nil, "m")
		_, r2 := ApplyPromptCacheRouting(b2, nil, metaFork, nil, "m")
		if r1.Affinity != "root-42" || r2.Affinity != "root-42" || r1.AffinitySource != "session" {
			t.Fatalf("affinities = %#v / %#v", r1, r2)
		}
		if r1.Key == r2.Key {
			t.Fatal("different conversations must derive distinct content-root keys")
		}
	})

	t.Run("compaction_replay_keeps_content_root", func(t *testing.T) {
		t.Parallel()
		turn1 := []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"second"}]}`)
		compacted := []byte(`{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"first"},{"role":"assistant","content":"summary"}]}`)
		_, r1 := ApplyPromptCacheRouting(turn1, nil, nil, nil, "m")
		_, r2 := ApplyPromptCacheRouting(compacted, nil, nil, nil, "m")
		if r1.Key != r2.Key || r1.Key == "" {
			t.Fatalf("compaction changed root key: %q vs %q", r1.Key, r2.Key)
		}
	})
}
