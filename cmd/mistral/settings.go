package main

import (
	"fmt"
	"strings"
)

const (
	defaultBaseURL  = "https://api.mistral.ai/v1"
	pluginConfigKey = "mistral"
	// The native Mistral route validates the body against a literal schema and
	// answers 422 for anything outside it. The OpenAI-compatible facade on the
	// same host accepts the OpenAI chat schema (store=false, developer role,
	// reasoning_content, seed/user/metadata and so on) and flattens thinking
	// into reasoning_content itself, so it is the default for the official API.
	openAICompatURL  = "https://api.mistral.ai/openai/v1/chat/completions"
	openAICompatPath = "/openai/v1/chat/completions"
	endpointAuto     = "auto"
	endpointOpenAI   = "openai"
	endpointNative   = "native"
	// defaultStreamIdleSeconds is how long a started stream may stay silent
	// before it is treated as stalled. It matches the upstream Vibe client's
	// 300s idle limit.
	defaultStreamIdleSeconds = 300
	// defaultFirstByteSeconds bounds the wait for response headers on a direct
	// stream. Headers only arrive once the model starts producing output, so
	// this is the first-token budget, not a round-trip budget: at high effort
	// a long prompt legitimately stays silent for minutes. 300s is where the
	// observed traffic separates — every first token that arrived did so
	// within 232s, and every attempt still silent at 464s never produced a
	// byte. The upstream Vibe client waits 720s for the same thing, but that
	// also holds a dead request far past the point its caller gave up. Unlike
	// stream-idle-seconds this budget covers the time before the response body
	// exists, so it is the only cutoff that can end a request whose headers
	// never arrive.
	defaultFirstByteSeconds = 300
)

type settings struct {
	BaseURL             string
	ConsoleURL          string
	Endpoint            string
	LogRetention        int
	StreamIdleSeconds   int
	FirstByteSeconds    int
	Failover            bool
	IgnoreProxy         bool
	CooldownSeconds     int
	QuotaMonitoring     bool
	QuotaRefreshSeconds int
	// VibeBilling marks forwarded requests with the metadata field Mistral's
	// billing pipeline reads to book a completion against the Vibe monthly
	// allowance instead of the API one. On by default: this plugin is meant for
	// Vibe-plan accounts whose Vibe allowance is the large one. Set it false to
	// follow the documented rule (third-party tools bill API usage). See
	// applyVibeAttribution.
	VibeBilling bool
	Credentials []credential
	Models      []modelAlias
}

type credential struct {
	ID       string
	Label    string
	APIKey   string
	Disabled bool
	Priority int
}

type modelAlias struct {
	Client    string
	Upstream  string
	Reasoning string
}

func (s settings) upstream(client string) (string, string) {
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

// chatEndpoint returns the URL the chat request is posted to and whether that
// URL speaks the OpenAI-compatible schema. The compatibility sanitizer works on
// a different field set than the native one, so the two decisions travel
// together.
func (s settings) chatEndpoint() (string, bool) {
	base := strings.TrimRight(s.BaseURL, "/")
	switch normalizeEndpoint(s.Endpoint) {
	case endpointNative:
		return base + "/chat/completions", false
	case endpointOpenAI:
		return openAICompatURLFor(base), true
	}
	// A custom base URL is most likely a mirror or a gateway that only exposes
	// the native route. Only the official host is known to serve the facade.
	if base == defaultBaseURL {
		return openAICompatURL, true
	}
	return base + "/chat/completions", false
}

// openAICompatURLFor mounts the facade next to the native /v1 prefix, so a
// mirror of api.mistral.ai keeps working when it is selected explicitly.
func openAICompatURLFor(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") {
		base = strings.TrimSuffix(base, "/v1")
	}
	return base + openAICompatPath
}

func normalizeEndpoint(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case endpointOpenAI, "openai-compatible", "compat":
		return endpointOpenAI
	case endpointNative, "legacy":
		return endpointNative
	default:
		return endpointAuto
	}
}

func (s settings) clientNames() []string {
	names := make([]string, 0, len(s.Models))
	for _, item := range s.Models {
		if item.Client != "" {
			names = append(names, item.Client)
		}
	}
	return names
}

func (s settings) pick() (credential, bool) {
	items := s.candidates()
	if len(items) == 0 {
		return credential{}, false
	}
	return items[0], true
}

func (s settings) configured() bool {
	_, ok := s.pick()
	return ok && len(s.Models) > 0
}

func defaultSettings() settings {
	return settings{
		BaseURL:         defaultBaseURL,
		ConsoleURL:      defaultConsoleURL,
		Endpoint:        endpointAuto,
		LogRetention:    200,
		Failover:        true,
		CooldownSeconds: 60,
		// A silent stream is a real failure mode, but the default has to sit
		// above the longest legitimate silence. Mistral generates a tool call
		// whole before sending it, so minutes can pass with no output. The
		// upstream Vibe client allows 300s of idle for the same reason; below
		// that the guard would abort healthy generations.
		StreamIdleSeconds:   defaultStreamIdleSeconds,
		FirstByteSeconds:    defaultFirstByteSeconds,
		QuotaMonitoring:     true,
		QuotaRefreshSeconds: 60,
		// On by default: the operator ships this plugin for Vibe-plan accounts,
		// where the Vibe allowance is the large one. Set false to bill the API
		// allowance instead.
		VibeBilling: true,
		Models: []modelAlias{
			{Client: "deepseek-v4.1-flash", Upstream: "deepseek-v4-1-flash-1017"},
			{Client: "glm-5.3", Upstream: "zai-glm-5-3"},
			{Client: "glm-5.3-flash", Upstream: "zai-glm-5-3-flash"},
			{Client: "mistral-vibe-cli-latest", Upstream: "mistral-vibe-cli-latest"},
			{Client: "mistral-vibe-cli-with-tools", Upstream: "mistral-vibe-cli-with-tools"},
			{Client: "mistral-vibe-cli-fast", Upstream: "mistral-vibe-cli-fast"},
		},
	}
}

func parseSettings(configYAML []byte) settings {
	current := defaultSettings()
	text := strings.TrimSpace(string(configYAML))
	if text == "" {
		return current
	}
	parsed := parseSettingsText(text)
	if parsed.BaseURL != "" {
		current.BaseURL = strings.TrimRight(parsed.BaseURL, "/")
	}
	if parsed.ConsoleURL != nil {
		current.ConsoleURL = strings.TrimRight(*parsed.ConsoleURL, "/")
	}
	if parsed.Endpoint != "" {
		current.Endpoint = normalizeEndpoint(parsed.Endpoint)
	}
	if parsed.LogRetention > 0 {
		current.LogRetention = parsed.LogRetention
	}
	// Only an explicit setting overrides the default. Reading the parsed zero
	// value as "disable" would silently switch the idle guard off for every
	// config written before the key existed.
	if parsed.StreamIdleSeconds != nil {
		current.StreamIdleSeconds = *parsed.StreamIdleSeconds
	}
	// 0 disables the first-byte budget, like stream-idle-seconds. Anything
	// above the gateway's own 15-minute ceiling only makes the plugin wait
	// longer than the upstream ever would.
	if parsed.FirstByteSeconds != nil {
		current.FirstByteSeconds = clampInt(*parsed.FirstByteSeconds, 0, 900)
	}
	if parsed.Failover != nil {
		current.Failover = *parsed.Failover
	}
	if parsed.IgnoreProxy != nil {
		current.IgnoreProxy = *parsed.IgnoreProxy
	}
	if parsed.CooldownSeconds != nil {
		current.CooldownSeconds = clampInt(*parsed.CooldownSeconds, 0, 3600)
	}
	if parsed.QuotaMonitoring != nil {
		current.QuotaMonitoring = *parsed.QuotaMonitoring
	}
	if parsed.QuotaRefreshSeconds != nil {
		current.QuotaRefreshSeconds = clampInt(*parsed.QuotaRefreshSeconds, 10, 3600)
	}
	if parsed.VibeBilling != nil {
		current.VibeBilling = *parsed.VibeBilling
	}
	if len(parsed.Models) > 0 {
		current.Models = parsed.Models
	}
	if len(parsed.Credentials) > 0 {
		current.Credentials = parsed.Credentials
	} else if parsed.APIKey != "" {
		current.Credentials = []credential{{ID: "primary", Label: "主凭据", APIKey: parsed.APIKey, Priority: 10}}
	}
	return current
}

type parsedSettings struct {
	BaseURL             string
	ConsoleURL          *string
	Endpoint            string
	APIKey              string
	LogRetention        int
	StreamIdleSeconds   *int
	FirstByteSeconds    *int
	Failover            *bool
	IgnoreProxy         *bool
	CooldownSeconds     *int
	QuotaMonitoring     *bool
	QuotaRefreshSeconds *int
	VibeBilling         *bool
	Credentials         []credential
	Models              []modelAlias
}

func parseSettingsText(text string) parsedSettings {
	var out parsedSettings
	section := ""
	var cred credential
	var model modelAlias
	inCred := false
	inModel := false
	flushCred := func() {
		if cred.ID != "" || cred.APIKey != "" {
			if cred.ID == "" {
				cred.ID = "key"
			}
			if cred.Label == "" {
				cred.Label = cred.ID
			}
			out.Credentials = append(out.Credentials, cred)
		}
		cred = credential{}
	}
	flushModel := func() {
		if model.Client != "" {
			if model.Upstream == "" {
				model.Upstream = model.Client
			}
			out.Models = append(out.Models, model)
		}
		model = modelAlias{}
	}
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		// Only column-zero lines are top-level keys. CPA re-serializes the
		// plugin block with yaml.v3 before handing it to plugin.register, so a
		// nested "api-key" under a credential arrives indented; treating it as
		// the legacy top-level api-key would flush the credential before its
		// key is read and silently drop the key.
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if indent == 0 {
			if inCred {
				flushCred()
				inCred = false
			}
			if inModel && !strings.HasPrefix(trim, "-") && !strings.Contains(trim, "upstream-id") && !strings.Contains(trim, "reasoning") && !strings.HasPrefix(trim, "id:") {
				flushModel()
				inModel = false
			}
		}
		if trim == "credentials:" {
			section = "credentials"
			continue
		}
		if trim == "models:" {
			if inModel {
				flushModel()
			}
			section = "models"
			inModel = false
			continue
		}
		name, value, ok := splitYAML(trim)
		if !ok && strings.HasPrefix(trim, "-") {
			item := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trim, "-")), `"'`)
			if section == "models" && !strings.Contains(item, ":") {
				if alias, good := parseModelAlias(item); good {
					out.Models = append(out.Models, alias)
				}
			}
			if section == "credentials" {
				flushCred()
				inCred = true
			}
			if section == "models" && strings.Contains(item, "id:") {
				flushModel()
				inModel = true
				_, value, _ = splitYAML(strings.TrimPrefix(item, "-"))
				model.Client = unquote(strings.TrimSpace(value))
			}
			continue
		}
		if !ok {
			continue
		}
		switch {
		case section == "credentials" && name == "id":
			if inCred && cred.ID != "" {
				flushCred()
			}
			inCred = true
			cred.ID = value
		case section == "credentials" && name == "label":
			cred.Label = value
		case section == "credentials" && (name == "api-key" || name == "api_key"):
			cred.APIKey = value
		case section == "credentials" && name == "disabled":
			cred.Disabled = value == "true"
		case section == "credentials" && name == "priority":
			fmt.Sscanf(value, "%d", &cred.Priority)
		case section == "models" && name == "id":
			if inModel && model.Client != "" {
				flushModel()
			}
			inModel = true
			model.Client = value
		case section == "models" && (name == "upstream-id" || name == "upstream_id"):
			model.Upstream = value
		case section == "models" && name == "reasoning":
			model.Reasoning = value
		case name == "base-url" || name == "base_url":
			out.BaseURL = value
		case name == "console-url" || name == "console_url":
			console := value
			out.ConsoleURL = &console
		case name == "endpoint":
			out.Endpoint = value
		case name == "api-key" || name == "api_key":
			out.APIKey = value
		case name == "log-retention":
			fmt.Sscanf(value, "%d", &out.LogRetention)
		case name == "stream-idle-seconds":
			idle := 0
			if _, scanErr := fmt.Sscanf(value, "%d", &idle); scanErr == nil {
				out.StreamIdleSeconds = &idle
			}
		case name == "first-byte-seconds" || name == "first_byte_seconds":
			var firstByte int
			if _, scanErr := fmt.Sscanf(value, "%d", &firstByte); scanErr == nil {
				out.FirstByteSeconds = &firstByte
			}
		case name == "failover":
			enabled := value == "true" || value == "1" || value == "yes" || value == "on"
			out.Failover = &enabled
		case name == "ignore-proxy" || name == "ignore_proxy":
			enabled := value == "true" || value == "1" || value == "yes" || value == "on"
			out.IgnoreProxy = &enabled
		case name == "cooldown-seconds":
			var seconds int
			fmt.Sscanf(value, "%d", &seconds)
			out.CooldownSeconds = &seconds
		case name == "quota-monitoring" || name == "quota_monitoring":
			enabled := value == "true" || value == "1" || value == "yes" || value == "on"
			out.QuotaMonitoring = &enabled
		case name == "quota-refresh-seconds" || name == "quota_refresh_seconds":
			var seconds int
			fmt.Sscanf(value, "%d", &seconds)
			out.QuotaRefreshSeconds = &seconds
		case name == "vibe-billing" || name == "vibe_billing":
			enabled := value == "true" || value == "1" || value == "yes" || value == "on"
			out.VibeBilling = &enabled
		}
	}
	if inCred {
		flushCred()
	}
	if inModel {
		flushModel()
	}
	return out
}

func parseModelAlias(raw string) (modelAlias, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t") {
		return modelAlias{}, false
	}
	client, upstream, ok := strings.Cut(raw, "=")
	client = strings.TrimSpace(client)
	upstream = strings.TrimSpace(upstream)
	if client == "" {
		return modelAlias{}, false
	}
	if !ok || upstream == "" {
		upstream = client
	}
	return modelAlias{Client: client, Upstream: upstream}, true
}

func splitYAML(line string) (string, string, bool) {
	name, value, ok := strings.Cut(line, ":")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(name, "-")), unquote(strings.TrimSpace(value)), true
}

func unquote(value string) string {
	if len(value) >= 2 {
		if value[0] == '"' && value[len(value)-1] == '"' {
			return strings.ReplaceAll(value[1:len(value)-1], `\"`, `"`)
		}
		if value[0] == '\'' && value[len(value)-1] == '\'' {
			return value[1 : len(value)-1]
		}
	}
	return value
}

// quoteYAML writes a double-quoted YAML scalar. Backslash is escaped first:
// replacing quotes alone left a trailing backslash, or an escaped quote, to
// consume the closing quote and produce a document the host cannot parse.
func quoteYAML(value string) string {
	var builder strings.Builder
	builder.Grow(len(value) + 2)
	builder.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\':
			builder.WriteString(`\\`)
		case '"':
			builder.WriteString(`\"`)
		case '\n':
			builder.WriteString(`\n`)
		case '\r':
			builder.WriteString(`\r`)
		case '\t':
			builder.WriteString(`\t`)
		default:
			builder.WriteRune(r)
		}
	}
	builder.WriteByte('"')
	return builder.String()
}

func renderPluginBlock(s settings) string {
	var buf strings.Builder
	fmt.Fprintf(&buf, "    %s:\n", pluginConfigKey)
	buf.WriteString("      enabled: true\n")
	buf.WriteString("      priority: 100\n")
	fmt.Fprintf(&buf, "      base-url: %s\n", quoteYAML(s.BaseURL))
	fmt.Fprintf(&buf, "      console-url: %s\n", quoteYAML(s.ConsoleURL))
	fmt.Fprintf(&buf, "      endpoint: %s\n", quoteYAML(normalizeEndpoint(s.Endpoint)))
	fmt.Fprintf(&buf, "      log-retention: %d\n", s.LogRetention)
	fmt.Fprintf(&buf, "      stream-idle-seconds: %d\n", s.StreamIdleSeconds)
	fmt.Fprintf(&buf, "      first-byte-seconds: %d\n", s.FirstByteSeconds)
	fmt.Fprintf(&buf, "      failover: %t\n", s.Failover)
	fmt.Fprintf(&buf, "      ignore-proxy: %t\n", s.IgnoreProxy)
	fmt.Fprintf(&buf, "      cooldown-seconds: %d\n", s.CooldownSeconds)
	fmt.Fprintf(&buf, "      quota-monitoring: %t\n", s.QuotaMonitoring)
	fmt.Fprintf(&buf, "      quota-refresh-seconds: %d\n", s.QuotaRefreshSeconds)
	fmt.Fprintf(&buf, "      vibe-billing: %t\n", s.VibeBilling)
	buf.WriteString("      credentials:\n")
	for _, item := range s.Credentials {
		fmt.Fprintf(&buf, "        - id: %s\n", quoteYAML(item.ID))
		fmt.Fprintf(&buf, "          label: %s\n", quoteYAML(item.Label))
		fmt.Fprintf(&buf, "          api-key: %s\n", quoteYAML(item.APIKey))
		fmt.Fprintf(&buf, "          disabled: %t\n", item.Disabled)
		fmt.Fprintf(&buf, "          priority: %d\n", item.Priority)
	}
	buf.WriteString("      models:\n")
	for _, item := range s.Models {
		fmt.Fprintf(&buf, "        - id: %s\n", quoteYAML(item.Client))
		fmt.Fprintf(&buf, "          upstream-id: %s\n", quoteYAML(item.Upstream))
		fmt.Fprintf(&buf, "          reasoning: %s\n", quoteYAML(item.Reasoning))
	}
	return buf.String()
}

func replacePluginBlock(config, block string) (string, error) {
	lines := strings.Split(config, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == pluginConfigKey+":" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			start = i
			break
		}
	}
	if start < 0 {
		return "", fmt.Errorf("plugin config block %s was not found", pluginConfigKey)
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "     ") {
			end = i
			break
		}
	}
	var buf strings.Builder
	buf.WriteString(strings.Join(lines[:start], "\n"))
	if start > 0 {
		buf.WriteByte('\n')
	}
	buf.WriteString(strings.TrimRight(block, "\n"))
	buf.WriteByte('\n')
	if end < len(lines) {
		buf.WriteString(strings.Join(lines[end:], "\n"))
		if !strings.HasSuffix(buf.String(), "\n") {
			buf.WriteByte('\n')
		}
	}
	return buf.String(), nil
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func maskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}
