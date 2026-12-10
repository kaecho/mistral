package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
	"gopkg.in/yaml.v3"
)

const (
	// DefaultBaseURL is the official Mistral API base URL including /v1.
	DefaultBaseURL = "https://api.mistral.ai/v1"
	// DefaultConsoleURL serves /api/vibe/whoami for key scope inspection.
	DefaultConsoleURL = "https://console.mistral.ai"
	// OpenAICompatURL is the official OpenAI-compatible chat completions facade.
	OpenAICompatURL  = "https://api.mistral.ai/openai/v1/chat/completions"
	openAICompatPath = "/openai/v1/chat/completions"

	EndpointAuto   = "auto"
	EndpointOpenAI = "openai"
	EndpointNative = "native"

	RoutingPriority   = "priority"
	RoutingRoundRobin = "round-robin"

	DefaultLogRetention           = 200
	DefaultStreamIdleSeconds      = 300
	DefaultFirstByteSeconds       = 300
	DefaultFirstByteRetries       = 0
	DefaultH2PingIntervalSeconds  = 15
	DefaultIdleConnTimeoutSeconds = 45
	DefaultCooldownSeconds        = 60
	DefaultQuotaRefreshSeconds    = 60
)

// Settings holds the normalized runtime configuration for the Mistral plugin.
type Settings struct {
	BaseURL                 string
	ConsoleURL              string
	Endpoint                string
	RoutingStrategy         string
	LogRetention            int
	StreamIdleSeconds       int
	FirstByteSeconds        int
	FirstByteRetries        int
	AffinityRotateOnTimeout bool
	H2PingIntervalSeconds   int
	IdleConnTimeoutSeconds  int
	Failover                bool
	IgnoreProxy             bool
	CooldownSeconds         int
	QuotaMonitoring         bool
	QuotaRefreshSeconds     int
	VibeBilling             bool
	Credentials             []Credential
	Models                  []ModelAlias
}

// Credential represents a single configured Mistral API key.
type Credential struct {
	ID       string
	Label    string
	APIKey   string
	Disabled bool
	Priority int
}

// ModelAlias maps a client-facing model name onto an upstream Mistral model ID
// and optional forced reasoning effort.
type ModelAlias struct {
	Client    string
	Upstream  string
	Reasoning string
}

// DefaultSettings returns the out-of-the-box configuration defaults.
func DefaultSettings() Settings {
	return Settings{
		BaseURL:                 DefaultBaseURL,
		ConsoleURL:              DefaultConsoleURL,
		Endpoint:                EndpointAuto,
		RoutingStrategy:         RoutingPriority,
		LogRetention:            DefaultLogRetention,
		StreamIdleSeconds:       DefaultStreamIdleSeconds,
		FirstByteSeconds:        DefaultFirstByteSeconds,
		FirstByteRetries:        DefaultFirstByteRetries,
		AffinityRotateOnTimeout: false,
		H2PingIntervalSeconds:   DefaultH2PingIntervalSeconds,
		IdleConnTimeoutSeconds:  DefaultIdleConnTimeoutSeconds,
		Failover:                true,
		IgnoreProxy:             false,
		CooldownSeconds:         DefaultCooldownSeconds,
		QuotaMonitoring:         true,
		QuotaRefreshSeconds:     DefaultQuotaRefreshSeconds,
		VibeBilling:             true,
		Models: []ModelAlias{
			{Client: "deepseek-v4.1-flash", Upstream: "deepseek-v4-1-flash-1017"},
			{Client: "glm-5.3", Upstream: "zai-glm-5-3"},
			{Client: "glm-5.3-flash", Upstream: "zai-glm-5-3-flash"},
			{Client: "mistral-vibe-cli-latest", Upstream: "mistral-vibe-cli-latest"},
			{Client: "mistral-vibe-cli-with-tools", Upstream: "mistral-vibe-cli-with-tools"},
			{Client: "mistral-vibe-cli-fast", Upstream: "mistral-vibe-cli-fast"},
		},
	}
}

// Clone returns a deep copy of Settings so callers can mutate slices safely.
func (s Settings) Clone() Settings {
	out := s
	out.Credentials = append([]Credential(nil), s.Credentials...)
	out.Models = append([]ModelAlias(nil), s.Models...)
	return out
}

// Upstream resolves the upstream model ID and optional forced reasoning effort
// for a client-facing model name.
func (s Settings) Upstream(client string) (string, string) {
	for _, item := range s.Models {
		if item.Client == client {
			upstream := item.Upstream
			if upstream == "" {
				upstream = item.Client
			}
			return upstream, item.Reasoning
		}
	}
	return client, ""
}

// FindModelAlias looks up an exact model mapping by client ID.
func (s Settings) FindModelAlias(id string) (ModelAlias, bool) {
	for _, item := range s.Models {
		if item.Client == id {
			return item, true
		}
	}
	return ModelAlias{}, false
}

// ChatEndpoint returns the target chat completions URL and whether that route
// speaks the OpenAI-compatible schema.
func (s Settings) ChatEndpoint() (string, bool) {
	base := strings.TrimRight(s.BaseURL, "/")
	switch NormalizeEndpoint(s.Endpoint) {
	case EndpointNative:
		return base + "/chat/completions", false
	case EndpointOpenAI:
		return openAICompatURLFor(base), true
	}
	if base == DefaultBaseURL {
		return OpenAICompatURL, true
	}
	return base + "/chat/completions", false
}

func openAICompatURLFor(base string) string {
	base = strings.TrimRight(base, "/")
	base = strings.TrimSuffix(base, "/v1")
	return base + openAICompatPath
}

// NormalizeEndpoint normalizes user-provided endpoint mode strings.
func NormalizeEndpoint(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case EndpointOpenAI, "openai-compatible", "compat":
		return EndpointOpenAI
	case EndpointNative, "legacy":
		return EndpointNative
	default:
		return EndpointAuto
	}
}

// NormalizeRoutingStrategy normalizes routing-strategy values.
func NormalizeRoutingStrategy(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case RoutingRoundRobin, "round_robin", "rr":
		return RoutingRoundRobin
	default:
		return RoutingPriority
	}
}

// HasUsableCredential reports whether at least one enabled credential has a non-empty API key.
func (s Settings) HasUsableCredential() bool {
	for _, item := range s.Credentials {
		if !item.Disabled && strings.TrimSpace(item.APIKey) != "" {
			return true
		}
	}
	return false
}

// Configured reports whether the plugin has at least one usable credential and one model mapping.
func (s Settings) Configured() bool {
	return s.HasUsableCredential() && len(s.Models) > 0
}

// ParseModelAlias parses a legacy "client=upstream" or "model" shorthand string.
func ParseModelAlias(raw string) (ModelAlias, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t") {
		return ModelAlias{}, false
	}
	client, upstream, ok := strings.Cut(raw, "=")
	client = strings.TrimSpace(client)
	upstream = strings.TrimSpace(upstream)
	if client == "" {
		return ModelAlias{}, false
	}
	if !ok || upstream == "" {
		upstream = client
	}
	return ModelAlias{Client: client, Upstream: upstream}, true
}

// MaskKey masks an API key for display and redacted config export.
func MaskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}

// ValidationResult describes hard validation errors and non-blocking warnings.
type ValidationResult struct {
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors"`
	Warnings []string `json:"warnings"`
}

// Validate checks every runtime setting bound and returns both hard errors and
// operational warnings.
func Validate(s Settings) ValidationResult {
	errs := make([]string, 0)
	warnings := make([]string, 0)

	if strings.TrimSpace(s.BaseURL) == "" {
		errs = append(errs, "base URL is required")
	} else {
		parsed, err := url.Parse(s.BaseURL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			errs = append(errs, "base URL must be an http or https URL")
		}
	}

	if strings.TrimSpace(s.ConsoleURL) != "" {
		parsedConsole, err := url.Parse(s.ConsoleURL)
		if err != nil || parsedConsole.Host == "" || (parsedConsole.Scheme != "http" && parsedConsole.Scheme != "https") {
			errs = append(errs, "console URL must be an http or https URL, or empty")
		}
	}

	switch strings.ToLower(strings.TrimSpace(s.Endpoint)) {
	case "", EndpointAuto, EndpointOpenAI, EndpointNative:
	default:
		errs = append(errs, "endpoint must be auto, openai, or native")
	}

	switch strings.ToLower(strings.TrimSpace(s.RoutingStrategy)) {
	case "", RoutingPriority, RoutingRoundRobin:
	default:
		errs = append(errs, "routing strategy must be priority or round-robin")
	}

	if s.LogRetention < 10 || s.LogRetention > 5000 {
		errs = append(errs, "log retention must be between 10 and 5000")
	}
	if s.StreamIdleSeconds < 0 || s.StreamIdleSeconds > 3600 {
		errs = append(errs, "stream idle seconds must be between 0 and 3600")
	}
	if s.FirstByteSeconds < 0 || s.FirstByteSeconds > 900 {
		errs = append(errs, "first byte seconds must be between 0 and 900")
	}
	if s.FirstByteRetries < 0 || s.FirstByteRetries > 1 {
		errs = append(errs, "first byte retries must be 0 or 1")
	}
	if s.H2PingIntervalSeconds < 0 || s.H2PingIntervalSeconds > 300 {
		errs = append(errs, "h2 ping interval seconds must be between 0 and 300")
	}
	if s.IdleConnTimeoutSeconds < 0 || s.IdleConnTimeoutSeconds > 600 {
		errs = append(errs, "idle conn timeout seconds must be between 0 and 600")
	}
	if s.CooldownSeconds < 0 || s.CooldownSeconds > 3600 {
		errs = append(errs, "cooldown seconds must be between 0 and 3600")
	}
	if s.QuotaRefreshSeconds < 10 || s.QuotaRefreshSeconds > 3600 {
		errs = append(errs, "quota refresh seconds must be between 10 and 3600")
	}

	// Operational warnings (non-blocking).
	if !s.HasUsableCredential() {
		warnings = append(warnings, "no enabled credential with an API key is configured")
	}
	if len(s.Models) == 0 {
		warnings = append(warnings, "no model mappings are configured")
	}
	if s.FirstByteRetries > 0 && (s.FirstByteSeconds <= 0 || s.FirstByteSeconds > 90) {
		warnings = append(warnings, "first-byte-retries only triggers when first-byte-seconds is between 1 and 90")
	}
	if s.FirstByteRetries > 0 && !s.IgnoreProxy {
		warnings = append(warnings, "first-byte-retries and HTTP/2 transport tuning only apply when ignore-proxy is enabled")
	}
	if s.AffinityRotateOnTimeout && (!s.IgnoreProxy || s.FirstByteSeconds == 0) {
		warnings = append(warnings, "affinity-rotate-on-timeout only triggers when ignore-proxy is enabled and first-byte-seconds > 0")
	}
	if s.StreamIdleSeconds == 0 {
		warnings = append(warnings, "stream-idle-seconds is 0: stalled streams will not be automatically cut off")
	}
	if s.FirstByteSeconds == 0 {
		warnings = append(warnings, "first-byte-seconds is 0: direct requests will wait indefinitely for response headers")
	}
	if s.VibeBilling {
		warnings = append(warnings, "vibe-billing is enabled: requests carry metadata.call_type to bill the Vibe Code allowance")
	}

	return ValidationResult{
		Valid:    len(errs) == 0,
		Errors:   errs,
		Warnings: warnings,
	}
}

// ValidateRuntimeSettings returns the first validation error, if any.
func ValidateRuntimeSettings(s Settings) error {
	res := Validate(s)
	if !res.Valid {
		return fmt.Errorf("%s", res.Errors[0])
	}
	return nil
}

// ExportResult is returned by the export-config management action.
type ExportResult struct {
	OK         bool     `json:"ok"`
	Format     string   `json:"format"`
	Content    string   `json:"content"`
	ConfigPath string   `json:"config_path"`
	Valid      bool     `json:"valid"`
	Warnings   []string `json:"warnings,omitempty"`
}

// Export renders a strictly API-key-redacted representation of settings in
// either "yaml" (default) or "json" format.
func Export(s Settings, format string, configPath string) (ExportResult, error) {
	redacted := s.Clone()
	for i := range redacted.Credentials {
		redacted.Credentials[i].APIKey = MaskKey(redacted.Credentials[i].APIKey)
	}
	val := Validate(s)
	fmtName := strings.ToLower(strings.TrimSpace(format))
	if fmtName == "" {
		fmtName = "yaml"
	}
	switch fmtName {
	case "yaml":
		node := buildPluginMappingNode(redacted, nil)
		doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{
			mappingNode("plugins", mappingNode("configs", mappingNode(abi.PluginConfigKey, node))),
		}}
		out, err := encodeYAMLNode(doc, 2)
		if err != nil {
			return ExportResult{}, err
		}
		return ExportResult{
			OK:         true,
			Format:     "yaml",
			Content:    string(out),
			ConfigPath: configPath,
			Valid:      val.Valid,
			Warnings:   val.Warnings,
		}, nil
	case "json":
		type exportedCred struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			APIKey   string `json:"api_key"`
			Disabled bool   `json:"disabled"`
			Priority int    `json:"priority"`
		}
		type exportedModel struct {
			ID         string `json:"id"`
			UpstreamID string `json:"upstream_id"`
			Reasoning  string `json:"reasoning"`
		}
		creds := make([]exportedCred, 0, len(redacted.Credentials))
		for _, c := range redacted.Credentials {
			creds = append(creds, exportedCred(c))
		}
		models := make([]exportedModel, 0, len(redacted.Models))
		for _, m := range redacted.Models {
			models = append(models, exportedModel{
				ID: m.Client, UpstreamID: m.Upstream, Reasoning: m.Reasoning,
			})
		}
		payload := map[string]any{
			"base_url":                   redacted.BaseURL,
			"console_url":                redacted.ConsoleURL,
			"endpoint":                   NormalizeEndpoint(redacted.Endpoint),
			"routing_strategy":           NormalizeRoutingStrategy(redacted.RoutingStrategy),
			"log_retention":              redacted.LogRetention,
			"stream_idle_seconds":        redacted.StreamIdleSeconds,
			"first_byte_seconds":         redacted.FirstByteSeconds,
			"first_byte_retries":         redacted.FirstByteRetries,
			"affinity_rotate_on_timeout": redacted.AffinityRotateOnTimeout,
			"h2_ping_interval_seconds":   redacted.H2PingIntervalSeconds,
			"idle_conn_timeout_seconds":  redacted.IdleConnTimeoutSeconds,
			"failover":                   redacted.Failover,
			"ignore_proxy":               redacted.IgnoreProxy,
			"cooldown_seconds":           redacted.CooldownSeconds,
			"quota_monitoring":           redacted.QuotaMonitoring,
			"quota_refresh_seconds":      redacted.QuotaRefreshSeconds,
			"vibe_billing":               redacted.VibeBilling,
			"credentials":                creds,
			"models":                     models,
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return ExportResult{}, err
		}
		return ExportResult{
			OK:         true,
			Format:     "json",
			Content:    string(raw) + "\n",
			ConfigPath: configPath,
			Valid:      val.Valid,
			Warnings:   val.Warnings,
		}, nil
	default:
		return ExportResult{}, fmt.Errorf("unsupported export format %q (use yaml or json)", format)
	}
}
