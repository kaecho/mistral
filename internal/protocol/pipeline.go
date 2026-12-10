package protocol

import (
	"strings"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/cache"
)

const (
	// VibeAttributionField is the metadata field Mistral's gateway inspects to
	// attribute completions to the Vibe Code monthly allowance.
	VibeAttributionField = "call_type"
	// VibeAttributionValue is the default attribution value matching Mistral Vibe.
	VibeAttributionValue = "main_call"
)

// BillingLabel returns "vibe" when vibeBilling is enabled and "" for API billing.
func BillingLabel(vibeBilling bool) string {
	if vibeBilling {
		return "vibe"
	}
	return ""
}

// ApplyVibeAttribution attaches metadata.call_type to doc unless the client
// already supplied a non-empty call_type value.
func ApplyVibeAttribution(doc map[string]any) {
	if doc == nil {
		return
	}
	metadata, ok := doc["metadata"].(map[string]any)
	if !ok {
		metadata = map[string]any{}
		doc["metadata"] = metadata
	}
	if current, ok := metadata[VibeAttributionField].(string); ok && strings.TrimSpace(current) != "" {
		return
	}
	metadata[VibeAttributionField] = VibeAttributionValue
}

// PrepareInput holds all inputs needed by the single-pass request pipeline.
type PrepareInput struct {
	Payload         []byte
	OriginalRequest []byte
	SourceFormat    string
	UpstreamModel   string
	ForcedReasoning string
	Stream          bool
	Compat          bool
	VibeBilling     bool
	Metadata        map[string]any
	Headers         map[string][]string
}

// PrepareOutput carries the single-encoded upstream payload and resolved cache signals.
type PrepareOutput struct {
	Payload    []byte
	Cache      cache.Routing
	PrefixHash string
}

// PrepareRequest runs the entire request transformation in a single JSON
// decode -> convert -> sanitize -> forceEffort -> vibeBilling -> promptCache -> encode pass.
func PrepareRequest(in PrepareInput) (PrepareOutput, bool) {
	source := NormalizeFormat(in.SourceFormat)

	var doc map[string]any
	var originalDoc map[string]any
	usedOriginal := false

	// Prefer the raw client OpenAI chat body when present so CPA's own
	// intermediate translation doesn't strip fields the compat route accepts.
	if (source == "" || source == "openai") && len(in.OriginalRequest) > 0 {
		var orig map[string]any
		if err := abi.DecodeJSON(in.OriginalRequest, &orig); err == nil {
			originalDoc = orig
			if looksLikeOpenAIChatDoc(orig) {
				doc = orig
				source = "openai"
				usedOriginal = true
			}
		}
	}

	if doc == nil {
		raw := in.Payload
		if len(raw) == 0 {
			if originalDoc != nil {
				doc = originalDoc
				usedOriginal = true
			} else {
				raw = in.OriginalRequest
			}
		}
		if doc == nil {
			if len(raw) == 0 {
				return PrepareOutput{}, false
			}
			if err := abi.DecodeJSON(raw, &doc); err != nil || doc == nil {
				return PrepareOutput{}, false
			}
		}
	}

	if source == "" {
		source = SniffFormatDoc(doc)
	}

	// Only decode OriginalRequest for prompt_cache_key recovery if it wasn't
	// already decoded and the converted payload doesn't already carry one.
	if originalDoc == nil && !usedOriginal && len(in.OriginalRequest) > 0 {
		if existing, _ := doc[cache.PromptCacheKeyField].(string); strings.TrimSpace(existing) == "" {
			var orig map[string]any
			if err := abi.DecodeJSON(in.OriginalRequest, &orig); err == nil {
				originalDoc = orig
			}
		}
	}

	var chat map[string]any
	switch source {
	case "claude":
		chat = claudeToChat(doc)
	case "openai-response":
		chat = responsesToChat(doc)
	case "gemini":
		chat = geminiToChat(doc)
	default:
		chat = doc
	}

	// Sanitize in place (handles thinking/reasoning translation, field allowlists,
	// role normalization, and model-specific effort normalization).
	RewriteRequestDoc(chat, in.UpstreamModel, in.Compat)

	// Model-level forced reasoning effort overrides any client effort.
	if forced := strings.TrimSpace(in.ForcedReasoning); forced != "" {
		if normalized := NormalizeEffort(in.UpstreamModel, forced); normalized != "" {
			chat["reasoning_effort"] = normalized
		}
	}

	// Apply Vibe billing attribution after sanitization so metadata survives both
	// native and compat field sets.
	if in.VibeBilling {
		ApplyVibeAttribution(chat)
	}

	chat["model"] = in.UpstreamModel
	chat["stream"] = in.Stream

	// Resolve prompt_cache_key and x-affinity directly on the decoded map.
	routing := cache.ApplyToDoc(chat, originalDoc, in.Metadata, in.Headers, in.UpstreamModel)

	encoded, err := abi.EncodeJSON(chat)
	if err != nil {
		return PrepareOutput{}, false
	}
	return PrepareOutput{
		Payload:    encoded,
		Cache:      routing,
		PrefixHash: cache.PayloadPrefixHash(encoded),
	}, true
}
