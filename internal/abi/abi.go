package abi

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// ABIVersion is the CLIProxyAPI C-shared plugin ABI version.
	ABIVersion uint32 = 1

	// PluginConfigKey identifies this plugin in CPA config, auths, and routing.
	PluginConfigKey = "mistral"

	// PluginSchemaVersion is the newest host RPC schema understood by this plugin.
	// Version 11 adds host.context.done, used by the downstream cancellation watcher.
	PluginSchemaVersion uint32 = 11

	// LegacySchemaVersion is the baseline schema version declared when a host
	// does not advertise its own schema version.
	LegacySchemaVersion uint32 = 10
)

// HostCaller abstracts RPC calls back into the CPA host process.
type HostCaller interface {
	Call(method string, payload any) (json.RawMessage, error)
}

// HostCallerFunc adapts a plain function to HostCaller.
type HostCallerFunc func(method string, payload any) (json.RawMessage, error)

// Call invokes f.
func (f HostCallerFunc) Call(method string, payload any) (json.RawMessage, error) {
	return f(method, payload)
}

// LifecycleRequest is the payload sent to plugin.register and plugin.reconfigure.
type LifecycleRequest struct {
	ConfigYAML    []byte `json:"config_yaml"`
	SchemaVersion uint32 `json:"schema_version"`
}

// Envelope is the top-level JSON wrapper returned by cliproxyPluginCall and
// received from host callbacks.
type Envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *EnvelopeError  `json:"error,omitempty"`
}

// EnvelopeError describes an error inside an ABI Envelope.
type EnvelopeError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	HTTPStatus        int    `json:"http_status,omitempty"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

// SchemaTracker tracks the host's advertised RPC schema version for a single
// plugin runtime instance.
type SchemaTracker struct {
	host atomic.Uint32
}

// SetHostVersion records the host's advertised schema version.
func (s *SchemaTracker) SetHostVersion(version uint32) {
	s.host.Store(version)
}

// HostVersion returns the last schema version advertised by the host.
func (s *SchemaTracker) HostVersion() uint32 {
	return s.host.Load()
}

// DeclaredVersion returns the schema version echoed back at registration:
// clamped to min(host, PluginSchemaVersion), falling back to LegacySchemaVersion
// when the host did not advertise a version.
func (s *SchemaTracker) DeclaredVersion() uint32 {
	host := s.host.Load()
	switch {
	case host == 0:
		return LegacySchemaVersion
	case host > PluginSchemaVersion:
		return PluginSchemaVersion
	default:
		return host
	}
}

// SupportsContextDone reports whether the host supports host.context.done.
func (s *SchemaTracker) SupportsContextDone() bool {
	return s.host.Load() >= PluginSchemaVersion
}

// MustOK marshals value into a successful ABI envelope, falling back to an
// error envelope if encoding fails.
func MustOK(value any) []byte {
	raw, err := OKEnvelope(value)
	if err != nil {
		return ErrorEnvelope("plugin_error", err.Error(), 0)
	}
	return raw
}

// OKEnvelope marshals value into an ok=true Envelope.
func OKEnvelope(value any) ([]byte, error) {
	result, err := EncodeJSON(value)
	if err != nil {
		return nil, err
	}
	return EncodeJSON(Envelope{OK: true, Result: result})
}

// ErrorEnvelope builds an ok=false Envelope with the given code, message, and status.
func ErrorEnvelope(code, message string, httpStatus int) []byte {
	raw, _ := EncodeJSON(Envelope{
		OK: false,
		Error: &EnvelopeError{
			Code:       code,
			Message:    message,
			HTTPStatus: httpStatus,
		},
	})
	return raw
}

// UpstreamErrorEnvelope builds an upstream_error Envelope with an optional
// retry_after_seconds cooldown hint for CPA.
func UpstreamErrorEnvelope(message string, status int, retryAfterSecs int) []byte {
	raw, _ := EncodeJSON(Envelope{
		OK: false,
		Error: &EnvelopeError{
			Code:              "upstream_error",
			Message:           message,
			HTTPStatus:        status,
			RetryAfterSeconds: retryAfterSecs,
		},
	})
	return raw
}

// RequestScopedEnvelope builds a request_scoped Envelope that tells CPA not to
// retry on the plugin's behalf and not to cool the credential down.
func RequestScopedEnvelope(message string, status int) []byte {
	raw, _ := EncodeJSON(Envelope{
		OK: false,
		Error: &EnvelopeError{
			Code:       "request_scoped",
			Message:    message,
			HTTPStatus: status,
		},
	})
	return raw
}

// DecodeJSON decodes raw JSON into dest preserving exact number representation.
func DecodeJSON(raw []byte, dest any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(dest)
}

// EncodeJSON encodes value as compact JSON without HTML escaping.
func EncodeJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// TruncateText shortens text to at most limit bytes on a valid UTF-8 rune
// boundary, appending "..." when truncated.
func TruncateText(text string, limit int) string {
	text = strings.TrimSpace(text)
	if limit <= 0 || len(text) <= limit {
		return text
	}
	const ellipsis = "..."
	budget := limit - len(ellipsis)
	if budget < 0 {
		budget = 0
	}
	cut := 0
	for index := range text {
		if index > budget {
			break
		}
		cut = index
	}
	return text[:cut] + ellipsis
}

// RedactSecret replaces any occurrence of secret in text with [REDACTED].
func RedactSecret(text, secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

// FormatTime formats non-zero timestamps as RFC3339, or empty string if zero.
func FormatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

// ClampInt clamps value into [low, high].
func ClampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
