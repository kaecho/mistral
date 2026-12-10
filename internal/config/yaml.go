package config

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
	"gopkg.in/yaml.v3"
)

// ParseSettings parses a Mistral plugin YAML configuration using yaml.v3 AST.
// It supports bare plugin mappings, wrapped "mistral:" blocks (at any indent),
// full "plugins.configs.mistral:" documents, legacy top-level "api-key", legacy
// "client=upstream" model lists, inline comments, and flow syntax.
func ParseSettings(configYAML []byte) Settings {
	current := DefaultSettings()
	if len(bytes.TrimSpace(configYAML)) == 0 {
		return current
	}
	var root yaml.Node
	if err := yaml.Unmarshal(configYAML, &root); err != nil {
		return current
	}
	mapping := unwrapPluginMapping(&root)
	if mapping == nil {
		return current
	}

	var legacyAPIKey string
	var parsedCreds []Credential
	var parsedModels []ModelAlias

	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := strings.TrimSpace(mapping.Content[i].Value)
		val := mapping.Content[i+1]

		switch key {
		case "base-url", "base_url":
			if s, ok := scalarString(val); ok && strings.TrimSpace(s) != "" {
				current.BaseURL = strings.TrimRight(strings.TrimSpace(s), "/")
			}
		case "console-url", "console_url":
			if s, ok := scalarString(val); ok {
				current.ConsoleURL = strings.TrimRight(strings.TrimSpace(s), "/")
			}
		case "endpoint":
			if s, ok := scalarString(val); ok && strings.TrimSpace(s) != "" {
				current.Endpoint = NormalizeEndpoint(s)
			}
		case "routing-strategy", "routing_strategy":
			if s, ok := scalarString(val); ok && strings.TrimSpace(s) != "" {
				current.RoutingStrategy = NormalizeRoutingStrategy(s)
			}
		case "api-key", "api_key":
			if s, ok := scalarString(val); ok {
				legacyAPIKey = strings.TrimSpace(s)
			}
		case "log-retention", "log_retention":
			if n, ok := scalarInt(val); ok && n > 0 {
				current.LogRetention = n
			}
		case "stream-idle-seconds", "stream_idle_seconds":
			if n, ok := scalarInt(val); ok {
				current.StreamIdleSeconds = abi.ClampInt(n, 0, 3600)
			}
		case "first-byte-seconds", "first_byte_seconds":
			if n, ok := scalarInt(val); ok {
				current.FirstByteSeconds = abi.ClampInt(n, 0, 900)
			}
		case "first-byte-retries", "first_byte_retries":
			if n, ok := scalarInt(val); ok {
				current.FirstByteRetries = abi.ClampInt(n, 0, 1)
			}
		case "affinity-rotate-on-timeout", "affinity_rotate_on_timeout":
			if b, ok := scalarBool(val); ok {
				current.AffinityRotateOnTimeout = b
			}
		case "h2-ping-interval-seconds", "h2_ping_interval_seconds":
			if n, ok := scalarInt(val); ok {
				current.H2PingIntervalSeconds = abi.ClampInt(n, 0, 300)
			}
		case "idle-conn-timeout-seconds", "idle_conn_timeout_seconds":
			if n, ok := scalarInt(val); ok {
				current.IdleConnTimeoutSeconds = abi.ClampInt(n, 0, 600)
			}
		case "failover":
			if b, ok := scalarBool(val); ok {
				current.Failover = b
			}
		case "ignore-proxy", "ignore_proxy":
			if b, ok := scalarBool(val); ok {
				current.IgnoreProxy = b
			}
		case "cooldown-seconds", "cooldown_seconds":
			if n, ok := scalarInt(val); ok {
				current.CooldownSeconds = abi.ClampInt(n, 0, 3600)
			}
		case "quota-monitoring", "quota_monitoring":
			if b, ok := scalarBool(val); ok {
				current.QuotaMonitoring = b
			}
		case "quota-refresh-seconds", "quota_refresh_seconds":
			if n, ok := scalarInt(val); ok {
				current.QuotaRefreshSeconds = abi.ClampInt(n, 10, 3600)
			}
		case "vibe-billing", "vibe_billing":
			if b, ok := scalarBool(val); ok {
				current.VibeBilling = b
			}
		case "credentials":
			parsedCreds = parseCredentialsNode(val)
		case "models":
			parsedModels = parseModelsNode(val)
		}
	}

	if len(parsedModels) > 0 {
		current.Models = parsedModels
	}
	if len(parsedCreds) > 0 {
		current.Credentials = parsedCreds
	} else if legacyAPIKey != "" {
		current.Credentials = []Credential{{
			ID:       "primary",
			Label:    "主凭据",
			APIKey:   legacyAPIKey,
			Priority: 10,
		}}
	}
	return current
}

func unwrapPluginMapping(root *yaml.Node) *yaml.Node {
	if root == nil {
		return nil
	}
	node := root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return nil
	}
	if plugins := findMapValue(node, "plugins"); plugins != nil && plugins.Kind == yaml.MappingNode {
		if configs := findMapValue(plugins, "configs"); configs != nil && configs.Kind == yaml.MappingNode {
			if mistral := findMapValue(configs, abi.PluginConfigKey); mistral != nil && mistral.Kind == yaml.MappingNode {
				return mistral
			}
		}
	}
	if mistral := findMapValue(node, abi.PluginConfigKey); mistral != nil && mistral.Kind == yaml.MappingNode {
		return mistral
	}
	return node
}

func parseCredentialsNode(node *yaml.Node) []Credential {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]Credential, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		var cred Credential
		for i := 0; i+1 < len(item.Content); i += 2 {
			k := strings.TrimSpace(item.Content[i].Value)
			v := item.Content[i+1]
			switch k {
			case "id":
				if s, ok := scalarString(v); ok {
					cred.ID = strings.TrimSpace(s)
				}
			case "label":
				if s, ok := scalarString(v); ok {
					cred.Label = strings.TrimSpace(s)
				}
			case "api-key", "api_key":
				if s, ok := scalarString(v); ok {
					cred.APIKey = strings.TrimSpace(s)
				}
			case "disabled":
				if b, ok := scalarBool(v); ok {
					cred.Disabled = b
				}
			case "priority":
				if n, ok := scalarInt(v); ok {
					cred.Priority = n
				}
			}
		}
		if cred.ID == "" && cred.APIKey == "" {
			continue
		}
		if cred.ID == "" {
			cred.ID = "key"
		}
		if cred.Label == "" {
			cred.Label = cred.ID
		}
		out = append(out, cred)
	}
	return out
}

func parseModelsNode(node *yaml.Node) []ModelAlias {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]ModelAlias, 0, len(node.Content))
	for _, item := range node.Content {
		switch item.Kind {
		case yaml.ScalarNode:
			if alias, ok := ParseModelAlias(item.Value); ok {
				out = append(out, alias)
			}
		case yaml.MappingNode:
			var model ModelAlias
			for i := 0; i+1 < len(item.Content); i += 2 {
				k := strings.TrimSpace(item.Content[i].Value)
				v := item.Content[i+1]
				switch k {
				case "id":
					if s, ok := scalarString(v); ok {
						model.Client = strings.TrimSpace(s)
					}
				case "upstream-id", "upstream_id":
					if s, ok := scalarString(v); ok {
						model.Upstream = strings.TrimSpace(s)
					}
				case "reasoning":
					if s, ok := scalarString(v); ok {
						model.Reasoning = strings.TrimSpace(s)
					}
				}
			}
			if model.Client == "" {
				continue
			}
			if model.Upstream == "" {
				model.Upstream = model.Client
			}
			out = append(out, model)
		}
	}
	return out
}

func scalarString(node *yaml.Node) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return "", false
	}
	if node.Tag == "!!null" {
		return "", true
	}
	return node.Value, true
}

func scalarInt(node *yaml.Node) (int, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return 0, false
	}
	trimmed := strings.TrimSpace(node.Value)
	if trimmed == "" {
		return 0, false
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, false
	}
	return n, true
}

func scalarBool(node *yaml.Node) (bool, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(node.Value)) {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func findMapValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// RenderPluginBlock renders the mistral plugin mapping as a YAML block for
// standalone inspection and round-trip tests.
func RenderPluginBlock(s Settings) string {
	node := buildPluginMappingNode(s, nil)
	wrapped := &yaml.Node{
		Kind:    yaml.DocumentNode,
		Content: []*yaml.Node{mappingNode(abi.PluginConfigKey, node)},
	}
	raw, err := encodeYAMLNode(wrapped, 2)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ReplacePluginBlock updates plugins.configs.mistral inside a full CPA
// config.yaml using yaml.v3 AST so comments, sibling keys, other plugins,
// original enabled/priority fields, and arbitrary indentation are preserved.
func ReplacePluginBlock(configRaw []byte, s Settings) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(configRaw, &root); err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("plugin config block %s was not found", abi.PluginConfigKey)
	}
	docMap := root.Content[0]
	plugins := findMapValue(docMap, "plugins")
	if plugins == nil || plugins.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("plugin config block %s was not found", abi.PluginConfigKey)
	}
	configs := findMapValue(plugins, "configs")
	if configs == nil || configs.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("plugin config block %s was not found", abi.PluginConfigKey)
	}

	foundIdx := -1
	for i := 0; i+1 < len(configs.Content); i += 2 {
		if configs.Content[i].Value == abi.PluginConfigKey {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		return nil, fmt.Errorf("plugin config block %s was not found", abi.PluginConfigKey)
	}

	existing := configs.Content[foundIdx+1]
	updated := buildPluginMappingNode(s, existing)
	if existing != nil {
		updated.HeadComment = existing.HeadComment
		updated.LineComment = existing.LineComment
		updated.FootComment = existing.FootComment
	}
	configs.Content[foundIdx+1] = updated

	indent := detectYAMLIndent(configRaw)
	return encodeYAMLNode(&root, indent)
}

var managedPluginKeys = map[string]bool{
	"enabled":                    true,
	"priority":                   true,
	"base-url":                   true,
	"base_url":                   true,
	"console-url":                true,
	"console_url":                true,
	"endpoint":                   true,
	"routing-strategy":           true,
	"routing_strategy":           true,
	"api-key":                    true,
	"api_key":                    true,
	"log-retention":              true,
	"log_retention":              true,
	"stream-idle-seconds":        true,
	"stream_idle_seconds":        true,
	"first-byte-seconds":         true,
	"first_byte_seconds":         true,
	"first-byte-retries":         true,
	"first_byte_retries":         true,
	"affinity-rotate-on-timeout": true,
	"affinity_rotate_on_timeout": true,
	"h2-ping-interval-seconds":   true,
	"h2_ping_interval_seconds":   true,
	"idle-conn-timeout-seconds":  true,
	"idle_conn_timeout_seconds":  true,
	"failover":                   true,
	"ignore-proxy":               true,
	"ignore_proxy":               true,
	"cooldown-seconds":           true,
	"cooldown_seconds":           true,
	"quota-monitoring":           true,
	"quota_monitoring":           true,
	"quota-refresh-seconds":      true,
	"quota_refresh_seconds":      true,
	"vibe-billing":               true,
	"vibe_billing":               true,
	"credentials":                true,
	"models":                     true,
}

func buildPluginMappingNode(s Settings, existing *yaml.Node) *yaml.Node {
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}

	enabledNode := boolNode(true)
	priorityNode := intNode(100)
	var extraPairs []*yaml.Node

	if existing != nil && existing.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(existing.Content); i += 2 {
			k := existing.Content[i]
			v := existing.Content[i+1]
			switch k.Value {
			case "enabled":
				enabledNode = cloneNode(v)
			case "priority":
				priorityNode = cloneNode(v)
			default:
				if !managedPluginKeys[k.Value] {
					extraPairs = append(extraPairs, cloneNode(k), cloneNode(v))
				}
			}
		}
	}

	appendKV(mapping, "enabled", enabledNode)
	appendKV(mapping, "priority", priorityNode)
	appendKV(mapping, "base-url", quotedStringNode(s.BaseURL))
	appendKV(mapping, "console-url", quotedStringNode(s.ConsoleURL))
	appendKV(mapping, "endpoint", quotedStringNode(NormalizeEndpoint(s.Endpoint)))
	appendKV(mapping, "routing-strategy", quotedStringNode(NormalizeRoutingStrategy(s.RoutingStrategy)))
	appendKV(mapping, "log-retention", intNode(s.LogRetention))
	appendKV(mapping, "stream-idle-seconds", intNode(s.StreamIdleSeconds))
	appendKV(mapping, "first-byte-seconds", intNode(s.FirstByteSeconds))
	appendKV(mapping, "first-byte-retries", intNode(s.FirstByteRetries))
	appendKV(mapping, "affinity-rotate-on-timeout", boolNode(s.AffinityRotateOnTimeout))
	appendKV(mapping, "h2-ping-interval-seconds", intNode(s.H2PingIntervalSeconds))
	appendKV(mapping, "idle-conn-timeout-seconds", intNode(s.IdleConnTimeoutSeconds))
	appendKV(mapping, "failover", boolNode(s.Failover))
	appendKV(mapping, "ignore-proxy", boolNode(s.IgnoreProxy))
	appendKV(mapping, "cooldown-seconds", intNode(s.CooldownSeconds))
	appendKV(mapping, "quota-monitoring", boolNode(s.QuotaMonitoring))
	appendKV(mapping, "quota-refresh-seconds", intNode(s.QuotaRefreshSeconds))
	appendKV(mapping, "vibe-billing", boolNode(s.VibeBilling))

	credsSeq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range s.Credentials {
		entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendKV(entry, "id", quotedStringNode(item.ID))
		appendKV(entry, "label", quotedStringNode(item.Label))
		appendKV(entry, "api-key", quotedStringNode(item.APIKey))
		appendKV(entry, "disabled", boolNode(item.Disabled))
		appendKV(entry, "priority", intNode(item.Priority))
		credsSeq.Content = append(credsSeq.Content, entry)
	}
	appendKV(mapping, "credentials", credsSeq)

	modelsSeq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range s.Models {
		entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendKV(entry, "id", quotedStringNode(item.Client))
		appendKV(entry, "upstream-id", quotedStringNode(item.Upstream))
		appendKV(entry, "reasoning", quotedStringNode(item.Reasoning))
		modelsSeq.Content = append(modelsSeq.Content, entry)
	}
	appendKV(mapping, "models", modelsSeq)

	// Preserve any custom/unrecognized keys the operator had in plugins.configs.mistral.
	mapping.Content = append(mapping.Content, extraPairs...)
	return mapping
}

func appendKV(mapping *yaml.Node, key string, val *yaml.Node) {
	mapping.Content = append(mapping.Content, &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: key,
	}, val)
}

func mappingNode(key string, val *yaml.Node) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	appendKV(m, key, val)
	return m
}

func quotedStringNode(value string) *yaml.Node {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Style: yaml.DoubleQuotedStyle,
		Value: value,
	}
}

func intNode(value int) *yaml.Node {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!int",
		Value: strconv.Itoa(value),
	}
}

func boolNode(value bool) *yaml.Node {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!bool",
		Value: strconv.FormatBool(value),
	}
}

func cloneNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	cp := *n
	if len(n.Content) > 0 {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			cp.Content[i] = cloneNode(child)
		}
	}
	return &cp
}

func encodeYAMLNode(node *yaml.Node, indent int) ([]byte, error) {
	if indent < 2 || indent > 8 {
		indent = 2
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indent)
	if err := enc.Encode(node); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// detectYAMLIndent inspects the leading space indentation of plugins.configs
// (falling back to 2 spaces) so re-serialized config.yaml keeps the host's style.
func detectYAMLIndent(raw []byte) int {
	lines := bytes.Split(raw, []byte("\n"))
	for i, line := range lines {
		if bytes.Equal(bytes.TrimSpace(line), []byte("plugins:")) {
			for j := i + 1; j < len(lines); j++ {
				trimmed := bytes.TrimSpace(lines[j])
				if len(trimmed) == 0 || trimmed[0] == '#' {
					continue
				}
				spaces := len(lines[j]) - len(bytes.TrimLeft(lines[j], " "))
				if spaces >= 2 && spaces <= 8 {
					return spaces
				}
				break
			}
			break
		}
	}
	return 2
}
