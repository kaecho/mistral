package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
)

// PromptCacheKeyField is the Mistral chat completions field that hints which
// requests are likely to share a prefix.
const PromptCacheKeyField = "prompt_cache_key"

// PromptCacheAffinityHeader is Mistral's load-balancer routing hint pinning
// turns of a conversation onto the inference pod that holds its KV prefix.
const PromptCacheAffinityHeader = "x-affinity"

var promptCacheRootKeys = []string{
	"root_session_id",
	"canonical_root_session_id",
	"parent_root_session_id",
}

var promptCacheSessionKeys = []string{
	"canonical_session_id",
	"execution_session_id",
	"derived_session_id",
}

// Routing carries the two independent cache signals for a request:
//   - Key is the body prompt_cache_key derived from the conversation root.
//   - Affinity is the x-affinity header routing turns to the pod holding the prefix.
type Routing struct {
	Key            string
	KeySource      string
	Affinity       string
	AffinitySource string
}

// ApplyToDoc resolves prompt_cache_key and x-affinity directly against an
// already-decoded request map, avoiding extra JSON decode/encode passes.
// originalDoc may be nil; if provided it is checked for an explicit client
// prompt_cache_key that protocol conversion may not have copied.
func ApplyToDoc(doc, originalDoc map[string]any, metadata map[string]any, headers map[string][]string, model string) Routing {
	var routing Routing
	if doc == nil {
		return routing
	}
	if existing, _ := doc[PromptCacheKeyField].(string); strings.TrimSpace(existing) != "" {
		routing.Key, routing.KeySource = strings.TrimSpace(existing), "client"
	} else if clientKey := clientPromptCacheKeyFromDoc(originalDoc); clientKey != "" {
		routing.Key, routing.KeySource = clientKey, "client"
	} else {
		routing.Key, routing.KeySource = derivePromptCacheKey(doc, metadata, model)
	}
	routing.Affinity, routing.AffinitySource = resolveCacheAffinity(metadata, headers, routing)
	if routing.Key != "" {
		doc[PromptCacheKeyField] = routing.Key
	}
	return routing
}

// ApplyPromptCacheRouting is the byte-slice convenience wrapper around
// ApplyToDoc for callers and tests operating on raw JSON payloads.
func ApplyPromptCacheRouting(payload, original []byte, metadata map[string]any, headers map[string][]string, model string) ([]byte, Routing) {
	var doc map[string]any
	if err := abi.DecodeJSON(payload, &doc); err != nil {
		return payload, Routing{}
	}
	var originalDoc map[string]any
	if len(original) > 0 {
		_ = abi.DecodeJSON(original, &originalDoc)
	}
	existing, _ := doc[PromptCacheKeyField].(string)
	routing := ApplyToDoc(doc, originalDoc, metadata, headers, model)
	if routing.Key == "" || strings.TrimSpace(existing) == routing.Key {
		return payload, routing
	}
	out, err := abi.EncodeJSON(doc)
	if err != nil {
		return payload, routing
	}
	return out, routing
}

// resolveCacheAffinity picks the value for the x-affinity header.
func resolveCacheAffinity(metadata map[string]any, headers map[string][]string, routing Routing) (value, source string) {
	if client := HeaderValue(headers, PromptCacheAffinityHeader); client != "" {
		return AffinityHeaderValue(client), "client"
	}
	for _, name := range promptCacheRootKeys {
		raw, ok := metadata[name].(string)
		if !ok || strings.TrimSpace(raw) == "" {
			continue
		}
		if resolved := AffinityHeaderValue(raw); resolved != "" {
			return resolved, "session"
		}
	}
	if routing.Key != "" {
		return AffinityHeaderValue(routing.Key), routing.KeySource
	}
	return "", ""
}

func clientPromptCacheKeyFromDoc(originalDoc map[string]any) string {
	if originalDoc == nil {
		return ""
	}
	key, _ := originalDoc[PromptCacheKeyField].(string)
	return strings.TrimSpace(key)
}

func derivePromptCacheKey(doc map[string]any, metadata map[string]any, model string) (key, source string) {
	instructions, firstUser := leadingPromptParts(doc)
	if instructions != "" || firstUser != "" {
		return hashPromptCacheKey(model, "root", instructions+"\x00"+firstUser), "root"
	}
	for _, name := range promptCacheSessionKeys {
		if value, ok := metadata[name].(string); ok && strings.TrimSpace(value) != "" {
			return hashPromptCacheKey(model, name, value), "session"
		}
	}
	return "", ""
}

func leadingPromptParts(doc map[string]any) (instructions, firstUser string) {
	messages, _ := doc["messages"].([]any)
	parts := make([]string, 0, 4)
	for _, item := range messages {
		message, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := message["role"].(string)
		switch role {
		case "system", "developer":
			if text := textForCacheKey(message["content"]); text != "" {
				parts = append(parts, text)
			}
		case "user":
			if firstUser == "" {
				firstUser = textForCacheKey(message["content"])
			}
		}
	}
	return strings.Join(parts, "\x00"), firstUser
}

func hashPromptCacheKey(model, kind, identity string) string {
	identity = strings.Join([]string{
		"cli-proxy-api:mistral:prompt-cache",
		strings.ToLower(strings.TrimSpace(model)),
		kind,
		strings.TrimSpace(identity),
	}, "\x00")
	sum := sha256.Sum256([]byte(identity))
	return "mstrl-" + hex.EncodeToString(sum[:20])
}

// AffinityHeaderValue converts a session or cache key into a safe HTTP header
// token. Client tokens up to 128 visible ASCII bytes are preserved verbatim.
func AffinityHeaderValue(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 128 && isHeaderToken(key) {
		return key
	}
	sum := sha256.Sum256([]byte("cli-proxy-api:mistral:affinity-header\x00" + key))
	return "mstrl-" + hex.EncodeToString(sum[:20])
}

func isHeaderToken(value string) bool {
	for _, char := range value {
		if char < 0x21 || char > 0x7e {
			return false
		}
	}
	return true
}

// HeaderValue looks up a header case-insensitively and returns the first
// non-empty trimmed value.
func HeaderValue(headers map[string][]string, name string) string {
	for key, values := range headers {
		if !strings.EqualFold(strings.TrimSpace(key), name) {
			continue
		}
		for _, value := range values {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func textForCacheKey(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		var buf strings.Builder
		for _, item := range typed {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok {
				buf.WriteString(text)
			}
		}
		return buf.String()
	default:
		return ""
	}
}

// ShortHash fingerprints a cache key or affinity value for request logs.
func ShortHash(value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:6])
}

// PayloadPrefixHash fingerprints the first 64 KiB of the upstream request body.
func PayloadPrefixHash(payload []byte) string {
	if len(payload) == 0 {
		return ""
	}
	window := payload
	if len(window) > 64*1024 {
		window = window[:64*1024]
	}
	sum := sha256.Sum256(window)
	return hex.EncodeToString(sum[:6])
}
