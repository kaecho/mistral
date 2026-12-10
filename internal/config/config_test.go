package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestParseSettingsLegacyAndNormalizedAndComments(t *testing.T) {
	t.Parallel()

	t.Run("legacy_api_key_and_model_list", func(t *testing.T) {
		t.Parallel()
		raw := `
enabled: true
base-url: "https://api.mistral.ai/v1"
api-key: "mstrl_legacy"
models: ["deepseek-v4.1-flash=deepseek-v4-1-flash-1017", "mistral-vibe-cli-latest"]
`
		got := ParseSettings([]byte(raw))
		if len(got.Credentials) != 1 || got.Credentials[0].APIKey != "mstrl_legacy" {
			t.Fatalf("credentials = %#v", got.Credentials)
		}
		if up, _ := got.Upstream("deepseek-v4.1-flash"); up != "deepseek-v4-1-flash-1017" {
			t.Fatalf("upstream = %q", up)
		}
		if up, _ := got.Upstream("mistral-vibe-cli-latest"); up != "mistral-vibe-cli-latest" {
			t.Fatalf("plain model upstream = %q", up)
		}
	})

	t.Run("inline_comments_and_v08_knobs", func(t *testing.T) {
		t.Parallel()
		raw := `
enabled: true
failover: true # inline comment must not break bool parsing
ignore-proxy: true # direct mode
routing-strategy: "round-robin" # distribute across equal priority
stream-idle-seconds: 0 # disabled explicitly
first-byte-seconds: 60 # fast cutoff
first-byte-retries: 1 # opt-in retry
h2-ping-interval-seconds: 20 # ping every 20s
idle-conn-timeout-seconds: 35 # idle cliff
vibe-billing: false # api budget
console-url: "" # disabled scope check
`
		got := ParseSettings([]byte(raw))
		if !got.Failover || !got.IgnoreProxy {
			t.Fatalf("bools with inline comments failed: failover=%v ignoreProxy=%v", got.Failover, got.IgnoreProxy)
		}
		if got.RoutingStrategy != RoutingRoundRobin {
			t.Fatalf("routing-strategy = %q", got.RoutingStrategy)
		}
		if got.StreamIdleSeconds != 0 || got.FirstByteSeconds != 60 || got.FirstByteRetries != 1 {
			t.Fatalf("timeouts = idle:%d fb:%d retries:%d", got.StreamIdleSeconds, got.FirstByteSeconds, got.FirstByteRetries)
		}
		if got.H2PingIntervalSeconds != 20 || got.IdleConnTimeoutSeconds != 35 {
			t.Fatalf("h2=%d idleConn=%d", got.H2PingIntervalSeconds, got.IdleConnTimeoutSeconds)
		}
		if got.VibeBilling {
			t.Fatal("vibe-billing should be false")
		}
		if got.ConsoleURL != "" {
			t.Fatalf("console-url = %q, want empty", got.ConsoleURL)
		}
	})

	t.Run("cpa_4space_normalized_yaml", func(t *testing.T) {
		t.Parallel()
		raw := `enabled: true
priority: 100
base-url: "https://x.example/v1"
ignore-proxy: true
credentials:
    - id: "key-1"
      label: "primary"
      api-key: "mstrl_abc"
      disabled: false
      priority: 10
    - id: "key-2"
      label: "backup"
      api-key: "mstrl_def"
      disabled: true
      priority: 5
models:
    - id: "m"
      upstream-id: "upstream-m"
      reasoning: "max"
`
		got := ParseSettings([]byte(raw))
		if len(got.Credentials) != 2 || got.Credentials[0].APIKey != "mstrl_abc" || got.Credentials[1].APIKey != "mstrl_def" {
			t.Fatalf("credentials = %#v", got.Credentials)
		}
		if !got.Credentials[1].Disabled || got.Credentials[1].Priority != 5 {
			t.Fatalf("cred[1] = %#v", got.Credentials[1])
		}
		if got.Models[0].Reasoning != "max" {
			t.Fatalf("models = %#v", got.Models)
		}
	})

	t.Run("indented_mistral_wrapper_preserves_defaults", func(t *testing.T) {
		t.Parallel()
		raw := "    mistral:\n      enabled: true\n      endpoint: native\n      base-url: \"https://api.mistral.ai/v1\"\n"
		got := ParseSettings([]byte(raw))
		if got.Endpoint != EndpointNative {
			t.Fatalf("endpoint = %q", got.Endpoint)
		}
		if got.StreamIdleSeconds != DefaultStreamIdleSeconds || got.FirstByteSeconds != DefaultFirstByteSeconds || got.FirstByteRetries != DefaultFirstByteRetries {
			t.Fatalf("defaults lost: idle=%d fb=%d retries=%d", got.StreamIdleSeconds, got.FirstByteSeconds, got.FirstByteRetries)
		}
		if got.StreamIdleSeconds != 180 || got.FirstByteSeconds != 45 || got.FirstByteRetries != 3 {
			t.Fatalf("v0.8.2 defaults mismatch: idle=%d fb=%d retries=%d, want 180/45/3", got.StreamIdleSeconds, got.FirstByteSeconds, got.FirstByteRetries)
		}
		if got.H2PingIntervalSeconds != DefaultH2PingIntervalSeconds || got.IdleConnTimeoutSeconds != DefaultIdleConnTimeoutSeconds {
			t.Fatalf("transport defaults lost: h2=%d idleConn=%d", got.H2PingIntervalSeconds, got.IdleConnTimeoutSeconds)
		}
	})

	t.Run("first_byte_retries_clamps_0_to_3", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			yaml string
			want int
		}{
			{yaml: "enabled: true\n", want: DefaultFirstByteRetries},
			{yaml: "enabled: true\nfirst-byte-retries: 0\n", want: 0},
			{yaml: "enabled: true\nfirst-byte-retries: 2\n", want: 2},
			{yaml: "enabled: true\nfirst-byte-retries: 3\n", want: 3},
			{yaml: "enabled: true\nfirst-byte-retries: 9\n", want: 3},
			{yaml: "enabled: true\nfirst-byte-retries: -2\n", want: 0},
		} {
			got := ParseSettings([]byte(tc.yaml))
			if got.FirstByteRetries != tc.want {
				t.Fatalf("ParseSettings(%q).FirstByteRetries = %d, want %d", tc.yaml, got.FirstByteRetries, tc.want)
			}
		}
	})

	t.Run("legacy_affinity_rotate_on_timeout_silently_ignored_and_stripped", func(t *testing.T) {
		t.Parallel()
		legacyDoc := `plugins:
  configs:
    mistral:
      enabled: true
      priority: 100
      base-url: "https://api.mistral.ai/v1"
      first-byte-seconds: 45
      first-byte-retries: 3
      affinity-rotate-on-timeout: true
      affinity_rotate_on_timeout: false
      custom-user-field: "keep-me"
`
		got := ParseSettings([]byte(legacyDoc))
		if got.FirstByteSeconds != 45 || got.FirstByteRetries != 3 || got.StreamIdleSeconds != 180 {
			t.Fatalf("parsed legacy settings = %#v", got)
		}
		updated, err := ReplacePluginBlock([]byte(legacyDoc), got)
		if err != nil {
			t.Fatalf("ReplacePluginBlock: %v", err)
		}
		text := string(updated)
		if strings.Contains(text, "affinity-rotate-on-timeout") || strings.Contains(text, "affinity_rotate_on_timeout") {
			t.Fatalf("legacy affinity-rotate-on-timeout survived save:\n%s", text)
		}
		if !strings.Contains(text, "custom-user-field") || !strings.Contains(text, "keep-me") {
			t.Fatalf("custom user field lost:\n%s", text)
		}
	})
}

func TestReplacePluginBlockPreservesSiblingsEnabledPriorityAndIndent(t *testing.T) {
	t.Parallel()

	// 2-space and 4-space configs, non-default enabled/priority, sibling plugins, comments.
	configs := []struct {
		name string
		raw  string
	}{
		{
			name: "standard_2space",
			raw: `# Top comment
plugins:
  configs:
    other:
      enabled: false
      custom-opt: "keep-me"
    mistral:
      enabled: false
      priority: 42
      custom-user-field: "preserve-me"
      api-key: "old-secret"
credential-concurrency:
  cleanup-interval: 5s
`,
		},
		{
			name: "indented_4space",
			raw: `plugins:
    configs:
        other:
            enabled: true
        mistral:
            enabled: false
            priority: 42
            custom-user-field: "preserve-me"
            api-key: "old-secret"
credential-concurrency:
    cleanup-interval: 5s
`,
		},
	}

	next := DefaultSettings()
	next.RoutingStrategy = RoutingRoundRobin
	next.FirstByteRetries = 3
	next.H2PingIntervalSeconds = 20
	next.IdleConnTimeoutSeconds = 30
	next.Credentials = []Credential{{
		ID:       "k1",
		Label:    `C:\keys\ "prod"`,
		APIKey:   "mstrl_new_key",
		Priority: 20,
	}}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			updated, err := ReplacePluginBlock([]byte(tc.raw), next)
			if err != nil {
				t.Fatalf("ReplacePluginBlock: %v", err)
			}
			text := string(updated)
			if strings.Contains(text, "old-secret") {
				t.Fatalf("legacy secret survived:\n%s", text)
			}
			for _, want := range []string{
				"enabled: false",
				"priority: 42",
				"custom-user-field",
				"preserve-me",
				"credential-concurrency:",
				"cleanup-interval: 5s",
				"other:",
				"routing-strategy:",
				"first-byte-retries: 3",
				"h2-ping-interval-seconds: 20",
				"idle-conn-timeout-seconds: 30",
			} {
				if !strings.Contains(text, want) {
					t.Fatalf("updated YAML missing %q:\n%s", want, text)
				}
			}

			// Round-trip parse must recover exact label (including backslashes & quotes) and keys.
			reparsed := ParseSettings(updated)
			if len(reparsed.Credentials) != 1 || reparsed.Credentials[0].Label != `C:\keys\ "prod"` || reparsed.Credentials[0].APIKey != "mstrl_new_key" {
				t.Fatalf("reparsed credentials = %#v", reparsed.Credentials)
			}
			if reparsed.RoutingStrategy != RoutingRoundRobin || reparsed.FirstByteRetries != 3 {
				t.Fatalf("reparsed settings = %#v", reparsed)
			}
		})
	}
}

func TestStoreAtomicPersistConcurrencyBackupAndMode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "plugins:\n  configs:\n    mistral:\n      enabled: true\n      priority: 100\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	resolver := NewPathResolver(PathOptions{ConfigPathOverride: cfgPath})
	store := NewStore(resolver)

	const workers = 10
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			_, err := store.Mutate(func(s *Settings) error {
				s.Credentials = append(s.Credentials, Credential{
					ID:     fmt.Sprintf("k-%d", idx),
					Label:  fmt.Sprintf("Key %d", idx),
					APIKey: fmt.Sprintf("mstrl_%d", idx),
				})
				return nil
			})
			if err != nil {
				t.Errorf("worker %d mutate failed: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	// All 10 concurrent additions must be preserved both in memory and on disk.
	if got := len(store.Get().Credentials); got != workers {
		t.Fatalf("in-memory credentials = %d, want %d (lost update!)", got, workers)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	disk := ParseSettings(raw)
	if len(disk.Credentials) != workers {
		t.Fatalf("on-disk credentials = %d, want %d", len(disk.Credentials), workers)
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("config.yaml mode = %o, want 0600", perm)
		}
	}
	if _, err := os.Stat(cfgPath + ".mistral.bak"); err != nil {
		t.Fatalf("expected .mistral.bak backup: %v", err)
	}
}

func TestChatEndpointSelection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		base   string
		mode   string
		want   string
		compat bool
	}{
		{"official auto", DefaultBaseURL, EndpointAuto, OpenAICompatURL, true},
		{"official openai", DefaultBaseURL, EndpointOpenAI, OpenAICompatURL, true},
		{"official native", DefaultBaseURL, EndpointNative, DefaultBaseURL + "/chat/completions", false},
		{"custom auto", "https://proxy.example/v1", EndpointAuto, "https://proxy.example/v1/chat/completions", false},
		{"custom openai", "https://proxy.example/v1", EndpointOpenAI, "https://proxy.example/openai/v1/chat/completions", true},
		{"custom native", "https://proxy.example/v1", EndpointNative, "https://proxy.example/v1/chat/completions", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, compat := (Settings{BaseURL: tc.base, Endpoint: tc.mode}).ChatEndpoint()
			if got != tc.want || compat != tc.compat {
				t.Fatalf("got (%q, %v), want (%q, %v)", got, compat, tc.want, tc.compat)
			}
		})
	}
}

func TestValidateAndRedactedExport(t *testing.T) {
	t.Parallel()
	s := DefaultSettings()
	s.FirstByteRetries = 4
	if res := Validate(s); res.Valid {
		t.Fatal("expected first_byte_retries=4 to fail validation")
	}
	s.FirstByteRetries = -1
	if res := Validate(s); res.Valid {
		t.Fatal("expected first_byte_retries=-1 to fail validation")
	}

	s.FirstByteRetries = 3
	s.FirstByteSeconds = 120
	s.IgnoreProxy = true
	s.Credentials = []Credential{{ID: "s1", Label: "Prod", APIKey: "mstrl_super_secret_9876"}}
	res := Validate(s)
	if !res.Valid {
		t.Fatalf("unexpected validation errors: %v", res.Errors)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "1 and 150") {
			t.Fatalf("unexpected >150s warning when first_byte_seconds=120: %v", res.Warnings)
		}
	}

	s.FirstByteSeconds = 160
	resHigh := Validate(s)
	if !resHigh.Valid {
		t.Fatalf("unexpected validation errors for 160s: %v", resHigh.Errors)
	}
	foundBudgetWarn := false
	for _, w := range resHigh.Warnings {
		if strings.Contains(w, "1 and 150") {
			foundBudgetWarn = true
		}
	}
	if !foundBudgetWarn {
		t.Fatalf("expected warning when first_byte_retries=3 with first_byte_seconds=160, got: %v", resHigh.Warnings)
	}

	s.FirstByteSeconds = 45
	for _, format := range []string{"yaml", "json"} {
		exp, err := Export(s, format, "/etc/cpa/config.yaml")
		if err != nil {
			t.Fatalf("Export(%s): %v", format, err)
		}
		if strings.Contains(exp.Content, "mstrl_super_secret_9876") {
			t.Fatalf("Export(%s) leaked plaintext API key!", format)
		}
		if !strings.Contains(exp.Content, "****9876") {
			t.Fatalf("Export(%s) missing masked key:\n%s", format, exp.Content)
		}
		if strings.Contains(exp.Content, "affinity-rotate-on-timeout") || strings.Contains(exp.Content, "affinity_rotate_on_timeout") {
			t.Fatalf("Export(%s) must not include removed affinity-rotate-on-timeout:\n%s", format, exp.Content)
		}
		if format == "yaml" && !strings.Contains(exp.Content, "first-byte-retries: 3") {
			t.Fatalf("Export(yaml) missing first-byte-retries:\n%s", exp.Content)
		}
		if format == "json" {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(exp.Content), &parsed); err != nil {
				t.Fatalf("Export(json) invalid JSON: %v", err)
			}
			if parsed["first_byte_retries"] != float64(3) || parsed["first_byte_seconds"] != float64(45) || parsed["stream_idle_seconds"] != float64(180) {
				t.Fatalf("Export(json) defaults mismatch: %#v", parsed)
			}
			if _, exists := parsed["affinity_rotate_on_timeout"]; exists {
				t.Fatalf("Export(json) unexpectedly included affinity_rotate_on_timeout")
			}
		}
	}
}

func TestPathResolverArgsAndEnv(t *testing.T) {
	t.Parallel()
	if got := ConfigPathFromArgs([]string{"-config", "/opt/cpa/config.yaml"}); got != "/opt/cpa/config.yaml" {
		t.Fatalf("ConfigPathFromArgs = %q", got)
	}
	if got := ConfigPathFromArgs([]string{"--config=/var/lib/cpa/config.yaml"}); got != "/var/lib/cpa/config.yaml" {
		t.Fatalf("ConfigPathFromArgs(=) = %q", got)
	}
	r := NewPathResolver(PathOptions{
		Getenv: func(k string) string {
			if k == ConfigPathEnv {
				return "/custom/dir/config.yaml"
			}
			return ""
		},
	})
	if got := filepath.ToSlash(r.PluginDataDir()); got != "/custom/dir/plugin-data/mistral" {
		t.Fatalf("PluginDataDir = %q", got)
	}
	if got := filepath.ToSlash(r.RequestLogPath()); got != "/custom/dir/plugin-data/mistral/requests.jsonl" {
		t.Fatalf("RequestLogPath = %q", got)
	}
	if got := filepath.ToSlash(r.QuotaCachePath()); got != "/custom/dir/plugin-data/mistral/quota.json" {
		t.Fatalf("QuotaCachePath = %q", got)
	}
}
