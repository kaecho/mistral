package abi

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSchemaTrackerClampsToHost(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name            string
		host            uint32
		wantDeclared    uint32
		wantContextDone bool
	}{
		{"legacy_unreported", 0, LegacySchemaVersion, false},
		{"older_host_9", 9, 9, false},
		{"v10_host", 10, 10, false},
		{"v11_host", 11, 11, true},
		{"newer_host_14", 14, PluginSchemaVersion, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var tracker SchemaTracker
			tracker.SetHostVersion(tc.host)
			if got := tracker.DeclaredVersion(); got != tc.wantDeclared {
				t.Fatalf("DeclaredVersion() = %d, want %d", got, tc.wantDeclared)
			}
			if got := tracker.SupportsContextDone(); got != tc.wantContextDone {
				t.Fatalf("SupportsContextDone() = %v, want %v", got, tc.wantContextDone)
			}
		})
	}
}

func TestTruncateTextRespectsByteLimitAndUTF8(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("错误信息", 200)
	for _, limit := range []int{10, 40, 41, 400, 800} {
		got := TruncateText(text, limit)
		if len(got) > limit {
			t.Fatalf("limit %d: len=%d > limit", limit, len(got))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("limit %d: invalid UTF-8 %q", limit, got)
		}
	}
	if got := TruncateText("short", 100); got != "short" {
		t.Fatalf("short changed: %q", got)
	}
}

func TestRedactSecret(t *testing.T) {
	t.Parallel()
	got := RedactSecret("Bearer mstrl_secret_123 failed for mstrl_secret_123", "mstrl_secret_123")
	if strings.Contains(got, "mstrl_secret_123") || !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("got %q", got)
	}
	if got := RedactSecret("no secret here", ""); got != "no secret here" {
		t.Fatalf("empty secret altered text: %q", got)
	}
}

func TestEnvelopes(t *testing.T) {
	t.Parallel()
	raw := UpstreamErrorEnvelope("boom", 503, 20)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.OK || env.Error == nil || env.Error.Code != "upstream_error" || env.Error.HTTPStatus != 503 || env.Error.RetryAfterSeconds != 20 {
		t.Fatalf("unexpected envelope: %#v", env)
	}

	rawScoped := RequestScopedEnvelope("timeout", 504)
	var scoped Envelope
	if err := json.Unmarshal(rawScoped, &scoped); err != nil {
		t.Fatal(err)
	}
	if scoped.OK || scoped.Error == nil || scoped.Error.Code != "request_scoped" || scoped.Error.HTTPStatus != 504 || scoped.Error.RetryAfterSeconds != 0 {
		t.Fatalf("unexpected request_scoped envelope: %#v", scoped)
	}
}
