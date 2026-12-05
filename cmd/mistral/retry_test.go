package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func retryTestSettings() settings {
	return settings{
		BaseURL: "https://upstream.invalid/v1", Failover: true, CooldownSeconds: 60,
		Credentials: []credential{{ID: "a", Label: "A", APIKey: "ka", Priority: 10}},
		Models:      []modelAlias{{Client: "m", Upstream: "upstream-model"}},
	}
}

func retryTestRequest(t *testing.T) []byte {
	t.Helper()
	request, err := json.Marshal(map[string]any{
		"Model":           "m",
		"SourceFormat":    "openai",
		"OriginalRequest": []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return request
}

func TestExecuteRetriesTransientFailure(t *testing.T) {
	storeSettings(defaultSettings())
	clearAllCredentialHealth()
	t.Cleanup(func() {
		storeSettings(defaultSettings())
		clearAllCredentialHealth()
	})
	storeSettings(retryTestSettings())
	original := upstreamRequest
	t.Cleanup(func() { upstreamRequest = original })
	calls := 0
	upstreamRequest = func(callbackID string, ignoreProxy bool, method, url string, headers map[string][]string, body []byte) (int, []byte, error) {
		calls++
		if calls == 1 {
			return 504, []byte(`{"message":"The upstream server is timing out"}`), nil
		}
		return 200, []byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`), nil
	}
	raw := execute(retryTestRequest(t), false)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("execute failed after retry: %s", raw)
	}
	if calls != 2 {
		t.Fatalf("upstream calls = %d, want 2", calls)
	}
	if credentialCooling("a") {
		t.Fatal("credential that recovered on retry must not be cooling")
	}
}

func TestExecuteReturnsRetryAfterOnTransientFailure(t *testing.T) {
	storeSettings(defaultSettings())
	clearAllCredentialHealth()
	t.Cleanup(func() {
		storeSettings(defaultSettings())
		clearAllCredentialHealth()
	})
	storeSettings(retryTestSettings())
	original := upstreamRequest
	t.Cleanup(func() { upstreamRequest = original })
	calls := 0
	upstreamRequest = func(callbackID string, ignoreProxy bool, method, url string, headers map[string][]string, body []byte) (int, []byte, error) {
		calls++
		return 504, []byte(`{"message":"The upstream server is timing out"}`), nil
	}
	raw := execute(retryTestRequest(t), false)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.OK || env.Error == nil {
		t.Fatalf("expected an error envelope, got %s", raw)
	}
	if calls != maxUpstreamAttempts {
		t.Fatalf("upstream calls = %d, want %d", calls, maxUpstreamAttempts)
	}
	if env.Error.HTTPStatus != 504 {
		t.Fatalf("http_status = %d, want 504", env.Error.HTTPStatus)
	}
	if env.Error.RetryAfterSeconds != upstreamRetryAfterSecs {
		t.Fatalf("retry_after_seconds = %d, want %d", env.Error.RetryAfterSeconds, upstreamRetryAfterSecs)
	}
	if !credentialCooling("a") {
		t.Fatal("failed credential should be cooling")
	}
}

func TestExecuteDoesNotRetryClientError(t *testing.T) {
	storeSettings(defaultSettings())
	clearAllCredentialHealth()
	t.Cleanup(func() {
		storeSettings(defaultSettings())
		clearAllCredentialHealth()
	})
	storeSettings(retryTestSettings())
	original := upstreamRequest
	t.Cleanup(func() { upstreamRequest = original })
	calls := 0
	upstreamRequest = func(callbackID string, ignoreProxy bool, method, url string, headers map[string][]string, body []byte) (int, []byte, error) {
		calls++
		return 422, []byte(`{"message":"invalid request"}`), nil
	}
	raw := execute(retryTestRequest(t), false)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.OK || env.Error == nil {
		t.Fatalf("expected an error envelope, got %s", raw)
	}
	if calls != 1 {
		t.Fatalf("client error must not be retried, calls = %d", calls)
	}
	if env.Error.RetryAfterSeconds != 0 {
		t.Fatalf("retry_after_seconds = %d, want 0 for a client error", env.Error.RetryAfterSeconds)
	}
}

func TestDirectStreamTransportUsesConfiguredBudget(t *testing.T) {
	transport := directStreamTransportFor(60 * time.Second)
	if transport == nil {
		t.Fatal("direct stream transport is nil")
	}
	if transport.Proxy != nil {
		t.Fatal("direct stream transport must not use a proxy")
	}
	if transport.ResponseHeaderTimeout != 60*time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v, want 60s", transport.ResponseHeaderTimeout)
	}
	// A changed setting has to take effect on the shared transport.
	changed := directStreamTransportFor(180 * time.Second)
	if changed.ResponseHeaderTimeout != 180*time.Second {
		t.Fatalf("ResponseHeaderTimeout after change = %v, want 180s", changed.ResponseHeaderTimeout)
	}
}

func TestTransientUpstreamStatus(t *testing.T) {
	for _, status := range []int{0, 408, 500, 502, 503, 504} {
		if !transientUpstreamStatus(status) {
			t.Fatalf("status %d should be retried on the same credential", status)
		}
	}
	for _, status := range []int{400, 401, 403, 404, 422, 429} {
		if transientUpstreamStatus(status) {
			t.Fatalf("status %d must not be retried on the same credential", status)
		}
	}
}

// A first-byte timeout has already spent the whole first-token budget. Retrying
// it doubles the wait on a caller that has stopped reading, and the retry's
// frames land in a downstream stream that is already closed — the "stream N is
// not open" entries in the request log. It is not a credential fault either, so
// the key must not cool down for it.
func TestExecuteDoesNotRetryFirstByteTimeout(t *testing.T) {
	storeSettings(defaultSettings())
	clearAllCredentialHealth()
	t.Cleanup(func() {
		storeSettings(defaultSettings())
		clearAllCredentialHealth()
	})
	storeSettings(retryTestSettings())
	original := streamRequest
	t.Cleanup(func() { streamRequest = original })
	calls := 0
	streamRequest = func(callbackID, streamID, upstreamURL string, headers map[string][]string, payload []byte, started time.Time, entry requestLog, direct bool) (int, error) {
		calls++
		return 0, fmt.Errorf("%w after 5m0s", errFirstByteTimeout)
	}
	raw := execute(retryTestRequest(t), true)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("execute returned non-JSON: %v", err)
	}
	if env.OK {
		t.Fatalf("a first-byte timeout must fail the request: %s", raw)
	}
	if calls != 1 {
		t.Fatalf("upstream attempts = %d, want a single attempt", calls)
	}
	if env.Error == nil {
		t.Fatalf("missing error envelope: %s", raw)
	}
	if !strings.Contains(env.Error.Message, "first byte timeout") {
		t.Fatalf("message = %q, want the first-byte timeout", env.Error.Message)
	}
	if env.Error.HTTPStatus != http.StatusGatewayTimeout {
		t.Fatalf("http_status = %d, want %d", env.Error.HTTPStatus, http.StatusGatewayTimeout)
	}
	// request_scoped tells CPA not to retry the request internally and not to
	// cool the credential. Without it CPA retries after the 20s hint, so the
	// caller's own 300s idle timeout fires before it ever sees our 504.
	if env.Error.Code != "request_scoped" {
		t.Fatalf("code = %q, want request_scoped", env.Error.Code)
	}
	if env.Error.RetryAfterSeconds != 0 {
		t.Fatalf("retry_after_seconds = %d, want 0 for a request-scoped failure", env.Error.RetryAfterSeconds)
	}
	if credentialCooling("a") {
		t.Fatal("an upstream stall must not cool the credential")
	}
}
