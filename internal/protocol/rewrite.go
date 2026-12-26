package protocol

import (
	"bytes"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
)

// Mistral validates the chat body against a strict schema and rejects unknown
// top-level fields (400/422 "Extra inputs are not permitted").
// Both lists include "thinking" to fix production 400s from clients sending
// Anthropic-style top-level thinking objects on OpenAI chat endpoints.
var unsupportedTopLevelFields = []string{
	"store", "logit_bias", "web_search", "web_search_options",
	"continue_final_message", "prefix", "verbosity", "reasoning", "thinking",
	"text", "instructions", "input", "top_k", "prompt_mode",
}

var compatUnsupportedTopLevelFields = []string{
	"store", "logit_bias", "web_search", "web_search_options",
	"continue_final_message", "prefix", "verbosity", "reasoning", "thinking",
	"text", "instructions", "input", "top_k", "prompt_mode",
	"service_tier", "prompt_cache_retention", "cache_control",
}

var allowedMessageFields = map[string]map[string]bool{
	"system":    {"role": true, "content": true},
	"user":      {"role": true, "content": true},
	"assistant": {"role": true, "content": true, "tool_calls": true, "prefix": true},
	"tool":      {"role": true, "content": true, "tool_call_id": true},
}

var compatMessageFields = map[string]map[string]bool{
	"system":    {"role": true, "content": true},
	"user":      {"role": true, "content": true},
	"assistant": {"role": true, "content": true, "tool_calls": true, "reasoning_content": true, "name": true},
	"tool":      {"role": true, "content": true, "tool_call_id": true},
}

// ThinkingToEffort translates a top-level "thinking" payload into a standard
// reasoning_effort level before the field is stripped.
func ThinkingToEffort(raw any) string {
	switch typed := raw.(type) {
	case bool:
		if !typed {
			return "none"
		}
		return "high"
	case map[string]any:
		kind, _ := typed["type"].(string)
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "disabled", "none", "off":
			return "none"
		case "enabled", "adaptive":
			if effort, ok := typed["effort"].(string); ok && strings.TrimSpace(effort) != "" {
				return effort
			}
			if budget, ok := numberOf(firstPresent(typed["budget_tokens"], typed["budgetTokens"])); ok {
				return budgetToEffort(budget)
			}
			return "high"
		}
	}
	return ""
}

// RewriteRequestDoc sanitizes an already-decoded chat completions request map
// in place for either the OpenAI-compatible facade (compat=true) or the native
// Mistral route (compat=false).
func RewriteRequestDoc(doc map[string]any, model string, compat bool) bool {
	changed := false
	if reasoning, ok := doc["reasoning"].(map[string]any); ok {
		if effort, ok := reasoning["effort"].(string); ok && effort != "" {
			if _, exists := doc["reasoning_effort"]; !exists {
				doc["reasoning_effort"] = effort
				changed = true
			}
		}
	}
	if thinkingRaw, hasThinking := doc["thinking"]; hasThinking {
		if _, exists := doc["reasoning_effort"]; !exists {
			if effort := ThinkingToEffort(thinkingRaw); effort != "" {
				doc["reasoning_effort"] = effort
				changed = true
			}
		}
	}

	fields := unsupportedTopLevelFields
	if compat {
		fields = compatUnsupportedTopLevelFields
	}
	for _, key := range fields {
		if _, ok := doc[key]; ok {
			delete(doc, key)
			changed = true
		}
	}

	if effort, ok := doc["reasoning_effort"].(string); ok {
		normalized := NormalizeEffort(model, effort)
		if normalized != effort {
			if normalized == "" {
				delete(doc, "reasoning_effort")
			} else {
				doc["reasoning_effort"] = normalized
			}
			changed = true
		}
	}

	messages, ok := doc["messages"].([]any)
	if !ok {
		return changed
	}
	for _, item := range messages {
		msg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if rewriteMessage(msg, compat) {
			changed = true
		}
	}
	return changed
}

func rewriteMessage(msg map[string]any, compat bool) bool {
	changed := false
	role, _ := msg["role"].(string)
	if role == "developer" {
		role = "system"
		msg["role"] = role
		changed = true
	}
	if compat {
		if flattenThinkingParts(msg) {
			changed = true
		}
		if reasoning := firstString(msg["reasoning"]); reasoning != "" && role == "assistant" {
			if firstString(msg["reasoning_content"]) == "" {
				msg["reasoning_content"] = reasoning
			}
			delete(msg, "reasoning")
			changed = true
		}
		if allowed, known := compatMessageFields[role]; known {
			for key := range msg {
				if allowed[key] {
					continue
				}
				delete(msg, key)
				changed = true
			}
		} else {
			for key := range msg {
				if key == "role" || key == "content" {
					continue
				}
				delete(msg, key)
				changed = true
			}
		}
	} else {
		if reasoning := firstString(msg["reasoning_content"], msg["reasoning"]); reasoning != "" && role == "assistant" {
			msg["content"] = appendThinking(msg["content"], reasoning)
			changed = true
		}
		if allowed, known := allowedMessageFields[role]; known {
			for key := range msg {
				if allowed[key] {
					continue
				}
				delete(msg, key)
				changed = true
			}
		} else {
			for key := range msg {
				if key == "role" || key == "content" {
					continue
				}
				delete(msg, key)
				changed = true
			}
		}
	}
	if parts, ok := msg["content"].([]any); ok {
		if normalizeContentParts(parts) {
			changed = true
		}
	}
	return changed
}

func flattenThinkingParts(msg map[string]any) bool {
	parts, ok := msg["content"].([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(parts))
	var thought strings.Builder
	sawThinking := false
	for _, item := range parts {
		part, isMap := item.(map[string]any)
		if isMap {
			if kind, _ := part["type"].(string); kind == "thinking" {
				sawThinking = true
				thought.WriteString(ThinkingText(part["thinking"]))
				continue
			}
		}
		kept = append(kept, item)
	}
	if !sawThinking {
		return false
	}
	if len(kept) == 0 {
		msg["content"] = ""
	} else {
		msg["content"] = kept
	}
	if thought.Len() > 0 {
		msg["reasoning_content"] = joinExisting(msg["reasoning_content"], thought.String())
	}
	return true
}

func normalizeContentParts(parts []any) bool {
	changed := false
	for _, item := range parts {
		part, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if _, ok := part["cache_control"]; ok {
			delete(part, "cache_control")
			changed = true
		}
		kind, _ := part["type"].(string)
		if kind != "input_text" && kind != "output_text" {
			continue
		}
		part["type"] = "text"
		changed = true
	}
	return changed
}

func appendThinking(content any, reasoning string) []any {
	thinking := map[string]any{
		"type":     "thinking",
		"thinking": []any{map[string]any{"type": "text", "text": reasoning}},
		"closed":   true,
	}
	switch typed := content.(type) {
	case []any:
		return append([]any{thinking}, typed...)
	case string:
		if typed == "" {
			return []any{thinking}
		}
		return []any{thinking, map[string]any{"type": "text", "text": typed}}
	default:
		if content == nil {
			return []any{thinking}
		}
		return []any{thinking, map[string]any{"type": "text", "text": content}}
	}
}

// RewriteResponseBody splits native Mistral thinking blocks inside choices'
// message/delta content arrays into OpenAI-style reasoning_content + string content.
func RewriteResponseBody(body []byte) ([]byte, bool) {
	var doc map[string]any
	if err := abi.DecodeJSON(body, &doc); err != nil {
		return nil, false
	}
	choices, ok := doc["choices"].([]any)
	if !ok {
		return nil, false
	}
	changed := false
	for _, item := range choices {
		choice, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if msg, ok := choice["message"].(map[string]any); ok {
			if splitContentField(msg, "content", "reasoning_content") {
				changed = true
			}
		}
		if delta, ok := choice["delta"].(map[string]any); ok {
			if splitContentField(delta, "content", "reasoning_content") {
				changed = true
			}
		}
	}
	if !changed {
		return nil, false
	}
	out, err := abi.EncodeJSON(doc)
	if err != nil {
		return nil, false
	}
	return out, true
}

// RewriteFrame normalizes one SSE frame, rewriting native thinking blocks when present.
func RewriteFrame(frame []byte) []byte {
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 {
		return append([]byte(nil), frame...)
	}
	if trimmed[0] == ':' {
		// Preserve SSE keep-alive comments as-is (normalized to \n\n).
		return append(append([]byte(nil), trimmed...), []byte("\n\n")...)
	}
	prefix := ""
	data := trimmed
	if bytes.HasPrefix(trimmed, []byte("data:")) {
		prefix = "data: "
		data = bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	}
	if bytes.Equal(data, []byte("[DONE]")) {
		return []byte("data: [DONE]\n\n")
	}
	if rewritten, ok := RewriteResponseBody(data); ok {
		return append(append([]byte("data: "), rewritten...), []byte("\n\n")...)
	}
	if prefix != "" {
		return append(append([]byte("data: "), data...), []byte("\n\n")...)
	}
	return append(append([]byte("data: "), trimmed...), []byte("\n\n")...)
}

func splitContentField(obj map[string]any, contentKey, reasoningKey string) bool {
	parts, ok := obj[contentKey].([]any)
	if !ok {
		return false
	}
	reasoning, text, ok := splitParts(parts)
	if !ok {
		return false
	}
	if reasoning == "" && text == "" {
		return false
	}
	if text == "" {
		delete(obj, contentKey)
	} else {
		obj[contentKey] = text
	}
	if reasoning != "" {
		obj[reasoningKey] = joinExisting(obj[reasoningKey], reasoning)
	}
	return true
}

func splitParts(parts []any) (reasoning, text string, ok bool) {
	var reasoningBuf, textBuf strings.Builder
	sawThinking := false
	for _, item := range parts {
		part, isMap := item.(map[string]any)
		if !isMap {
			return "", "", false
		}
		kind, _ := part["type"].(string)
		switch kind {
		case "thinking":
			sawThinking = true
			reasoningBuf.WriteString(ThinkingText(part["thinking"]))
		case "text":
			value, isString := part["text"].(string)
			if !isString {
				return "", "", false
			}
			textBuf.WriteString(value)
		default:
			return "", "", false
		}
	}
	if !sawThinking {
		return "", "", false
	}
	return reasoningBuf.String(), textBuf.String(), true
}

// ThinkingText extracts plain text from a native Mistral thinking payload.
func ThinkingText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		var buf strings.Builder
		for _, item := range typed {
			switch inner := item.(type) {
			case string:
				buf.WriteString(inner)
			case map[string]any:
				if text, ok := inner["text"].(string); ok {
					buf.WriteString(text)
				}
			}
		}
		return buf.String()
	default:
		return ""
	}
}

func joinExisting(current any, extra string) string {
	if text, ok := current.(string); ok && text != "" {
		return text + extra
	}
	return extra
}

func firstString(values ...any) string {
	for _, value := range values {
		text, ok := value.(string)
		if ok && text != "" {
			return text
		}
	}
	return ""
}

var effortByModel = map[string][]string{
	"mistral-vibe-cli-latest":     {"none", "high"},
	"mistral-vibe-cli-with-tools": {"none", "high"},
	"mistral-vibe-cli-fast":       {"none", "high"},
	"zai-glm-5-3":                 {"low", "high", "max"},
	"zai-glm-5-3-flash":           {"low", "high", "max"},
	"deepseek-v4-1-flash-1017":    {"none", "low", "high", "xhigh", "max"},
	"mistral-5-flash":             {"low", "high", "max"},
	"mistral-5-0-flash":           {"low", "high", "max"},
	"mistral-5-nano":              {"low", "high", "max"},
	"mistral-5-0-nano":            {"low", "high", "max"},
}

var defaultEffortLadder = []string{"none", "low", "medium", "high", "xhigh", "max"}

var effortRank = map[string]int{
	"none": 0, "low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5,
}

var effortAliases = map[string]string{
	"off":     "none",
	"minimal": "low",
	"default": "medium",
	"auto":    "medium",
}

// NormalizeEffort maps a client reasoning_effort onto a level accepted by model.
func NormalizeEffort(model, effort string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" {
		return ""
	}
	levels := effortByModel[model]
	if len(levels) == 0 {
		levels = defaultEffortLadder
	}
	for _, level := range levels {
		if level == effort {
			return effort
		}
	}
	target := effort
	if alias, ok := effortAliases[target]; ok {
		target = alias
	}
	if rank, ok := effortRank[target]; ok {
		if rank <= effortRank[levels[0]] {
			return levels[0]
		}
		best := ""
		for _, level := range levels {
			if effortRank[level] >= rank {
				if best == "" || effortRank[level] < effortRank[best] {
					best = level
				}
			}
		}
		if best != "" {
			return best
		}
		return levels[len(levels)-1]
	}
	return ""
}
