package protocol

import (
	"fmt"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
)

// NormalizeFormat canonicalizes CPA source format names.
func NormalizeFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "none":
		return ""
	case "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions", "openai":
		return "openai"
	case "responses", "openai-responses", "openai_responses", "openai-response":
		return "openai-response"
	case "anthropic", "claude":
		return "claude"
	case "gemini":
		return "gemini"
	default:
		return strings.ToLower(strings.TrimSpace(format))
	}
}

// SniffFormatDoc classifies an already-decoded request body.
func SniffFormatDoc(doc map[string]any) string {
	if _, ok := doc["contents"]; ok {
		return "gemini"
	}
	if _, ok := doc["input"]; ok {
		if _, hasMessages := doc["messages"]; !hasMessages {
			return "openai-response"
		}
	}
	if looksLikeClaude(doc) {
		return "claude"
	}
	return "openai"
}

func looksLikeOpenAIChatDoc(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	if _, ok := doc["messages"]; !ok {
		return false
	}
	return !looksLikeClaude(doc) && SniffFormatDoc(doc) == "openai"
}

func looksLikeClaude(doc map[string]any) bool {
	if _, ok := doc["messages"]; !ok {
		return false
	}
	if _, ok := doc["system"]; ok {
		return true
	}
	messages, _ := doc["messages"].([]any)
	for _, item := range messages {
		msg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		parts, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		for _, part := range parts {
			obj, ok := part.(map[string]any)
			if !ok {
				continue
			}
			switch obj["type"] {
			case "tool_use", "tool_result", "thinking":
				return true
			}
		}
	}
	return false
}

func claudeToChat(doc map[string]any) map[string]any {
	messages := make([]any, 0)
	if system := textOf(doc["system"]); system != "" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	for _, item := range asArray(doc["messages"]) {
		msg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role == "" {
			role = "user"
		}
		text, parts, hasMedia, thinking, toolCalls, toolResults := splitClaudeContent(msg["content"])
		messages = append(messages, toolResults...)
		// Omit empty user shells left over after tool_result-only turns.
		if len(toolResults) > 0 && text == "" && !hasMedia && len(toolCalls) == 0 && thinking == "" {
			continue
		}
		out := map[string]any{"role": role}
		switch {
		case hasMedia:
			out["content"] = parts
		case text != "" || len(toolCalls) == 0:
			out["content"] = text
		}
		if thinking != "" {
			out["reasoning_content"] = thinking
		}
		if len(toolCalls) > 0 {
			out["tool_calls"] = toolCalls
			if text == "" && !hasMedia {
				out["content"] = nil
			}
		}
		messages = append(messages, out)
	}

	chat := map[string]any{"messages": messages}
	if effort := claudeEffort(doc); effort != "" {
		chat["reasoning_effort"] = effort
	}
	if tools := claudeTools(doc["tools"]); len(tools) > 0 {
		chat["tools"] = tools
	}
	if tc := claudeToolChoice(doc["tool_choice"]); tc != nil {
		chat["tool_choice"] = tc
	}
	copyIfPresent(chat, doc, "max_tokens", "temperature", "top_p", "stop_sequences")
	if _, ok := chat["stop_sequences"]; ok {
		chat["stop"] = chat["stop_sequences"]
		delete(chat, "stop_sequences")
	}
	return chat
}

func splitClaudeContent(content any) (text string, contentParts []any, hasMedia bool, thinking string, toolCalls, toolResults []any) {
	switch typed := content.(type) {
	case string:
		return typed, nil, false, "", nil, nil
	case []any:
		var visible strings.Builder
		var thought strings.Builder
		parts := make([]any, 0, len(typed))
		for _, item := range typed {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch part["type"] {
			case "text":
				if value, ok := part["text"].(string); ok {
					visible.WriteString(value)
					if value != "" {
						parts = append(parts, map[string]any{"type": "text", "text": value})
					}
				}
			case "image":
				if img := claudeImagePart(part); img != nil {
					hasMedia = true
					parts = append(parts, img)
				}
			case "thinking":
				thought.WriteString(textOf(part["thinking"]))
			case "tool_use":
				raw, _ := abi.EncodeJSON(part["input"])
				if len(raw) == 0 || string(raw) == "null" {
					raw = []byte("{}")
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   part["id"],
					"type": "function",
					"function": map[string]any{
						"name":      part["name"],
						"arguments": string(raw),
					},
				})
			case "tool_result":
				toolResults = append(toolResults, map[string]any{
					"role":         "tool",
					"tool_call_id": part["tool_use_id"],
					"content":      textOf(part["content"]),
				})
			}
		}
		return visible.String(), parts, hasMedia, thought.String(), toolCalls, toolResults
	default:
		return textOf(content), nil, false, "", nil, nil
	}
}

func claudeImagePart(part map[string]any) map[string]any {
	source, ok := part["source"].(map[string]any)
	if !ok {
		return nil
	}
	kind, _ := source["type"].(string)
	switch kind {
	case "base64":
		data, _ := source["data"].(string)
		if data == "" {
			return nil
		}
		mediaType, _ := source["media_type"].(string)
		if mediaType == "" {
			mediaType = "image/png"
		}
		return map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": "data:" + mediaType + ";base64," + data,
			},
		}
	case "url":
		urlStr, _ := source["url"].(string)
		if urlStr == "" {
			return nil
		}
		return map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": urlStr,
			},
		}
	default:
		return nil
	}
}

func claudeTools(raw any) []any {
	var tools []any
	for _, item := range asArray(raw) {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if tool["type"] == "function" {
			if nested, ok := tool["function"].(map[string]any); ok {
				tools = append(tools, map[string]any{"type": "function", "function": nested})
				continue
			}
		}
		name, _ := tool["name"].(string)
		if name == "" {
			continue
		}
		fn := map[string]any{"name": name}
		if desc, ok := tool["description"]; ok && desc != nil {
			fn["description"] = desc
		}
		if schema, ok := tool["input_schema"]; ok && schema != nil {
			fn["parameters"] = schema
		} else if params, ok := tool["parameters"]; ok && params != nil {
			fn["parameters"] = params
		}
		tools = append(tools, map[string]any{"type": "function", "function": fn})
	}
	return tools
}

func claudeToolChoice(raw any) any {
	switch typed := raw.(type) {
	case string:
		if typed != "" {
			return typed
		}
	case map[string]any:
		kind, _ := typed["type"].(string)
		switch kind {
		case "auto":
			return "auto"
		case "any":
			return "required"
		case "none":
			return "none"
		case "tool":
			if name, _ := typed["name"].(string); name != "" {
				return map[string]any{
					"type":     "function",
					"function": map[string]any{"name": name},
				}
			}
		}
	}
	return nil
}

func claudeEffort(doc map[string]any) string {
	if outCfg, ok := doc["output_config"].(map[string]any); ok {
		if effort, ok := outCfg["effort"].(string); ok && strings.TrimSpace(effort) != "" {
			return effort
		}
	}
	return ThinkingToEffort(doc["thinking"])
}

func responsesToChat(doc map[string]any) map[string]any {
	messages := make([]any, 0)
	if instructions := textOf(doc["instructions"]); instructions != "" {
		messages = append(messages, map[string]any{"role": "system", "content": instructions})
	}
	switch input := doc["input"].(type) {
	case string:
		messages = append(messages, map[string]any{"role": "user", "content": input})
	case []any:
		for _, item := range input {
			switch typed := item.(type) {
			case string:
				messages = append(messages, map[string]any{"role": "user", "content": typed})
			case map[string]any:
				if msg := responsesMessage(typed); msg != nil {
					messages = append(messages, msg)
				}
			}
		}
	}
	chat := map[string]any{"messages": messages}
	if reasoning, ok := doc["reasoning"].(map[string]any); ok {
		if effort, ok := reasoning["effort"].(string); ok && effort != "" {
			chat["reasoning_effort"] = effort
		}
	}
	if value, ok := doc["max_output_tokens"]; ok {
		chat["max_tokens"] = value
	}
	copyIfPresent(chat, doc, "temperature", "top_p")
	if tools := responsesTools(doc["tools"]); len(tools) > 0 {
		chat["tools"] = tools
	}
	if tc := responsesToolChoice(doc["tool_choice"]); tc != nil {
		chat["tool_choice"] = tc
	}
	return chat
}

func responsesMessage(item map[string]any) map[string]any {
	kind, _ := item["type"].(string)
	switch kind {
	case "function_call":
		return map[string]any{
			"role":    "assistant",
			"content": nil,
			"tool_calls": []any{map[string]any{
				"id":   item["call_id"],
				"type": "function",
				"function": map[string]any{
					"name":      item["name"],
					"arguments": textOf(item["arguments"]),
				},
			}},
		}
	case "function_call_output":
		return map[string]any{
			"role":         "tool",
			"tool_call_id": item["call_id"],
			"content":      textOf(item["output"]),
		}
	}
	role, _ := item["role"].(string)
	if role == "" {
		role = "user"
	}
	text, parts, hasMedia, thinking := responsesContent(item["content"])
	if text == "" && !hasMedia && thinking == "" && kind != "" {
		return nil
	}
	out := map[string]any{"role": role}
	if hasMedia {
		out["content"] = parts
	} else {
		out["content"] = text
	}
	if thinking != "" {
		out["reasoning_content"] = thinking
	}
	return out
}

func responsesContent(content any) (text string, contentParts []any, hasMedia bool, thinking string) {
	switch typed := content.(type) {
	case string:
		return typed, nil, false, ""
	case []any:
		var visible, thought strings.Builder
		parts := make([]any, 0, len(typed))
		for _, item := range typed {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch part["type"] {
			case "reasoning_text", "reasoning":
				thought.WriteString(textOf(part["text"]))
			case "input_image", "image_url":
				if img := responsesImagePart(part); img != nil {
					hasMedia = true
					parts = append(parts, img)
				}
			default:
				chunk := textOf(firstPresent(part["text"], part["output_text"], part["content"]))
				if chunk != "" {
					visible.WriteString(chunk)
					parts = append(parts, map[string]any{"type": "text", "text": chunk})
				}
			}
		}
		return visible.String(), parts, hasMedia, thought.String()
	default:
		return textOf(content), nil, false, ""
	}
}

func responsesImagePart(part map[string]any) map[string]any {
	switch img := part["image_url"].(type) {
	case string:
		if img == "" {
			return nil
		}
		return map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}}
	case map[string]any:
		urlStr, _ := img["url"].(string)
		if urlStr == "" {
			return nil
		}
		return map[string]any{"type": "image_url", "image_url": map[string]any{"url": urlStr}}
	}
	if urlStr, _ := part["url"].(string); urlStr != "" {
		return map[string]any{"type": "image_url", "image_url": map[string]any{"url": urlStr}}
	}
	return nil
}

func responsesTools(raw any) []any {
	var tools []any
	for _, item := range asArray(raw) {
		tool, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if tool["type"] == "function" {
			if nested, ok := tool["function"].(map[string]any); ok {
				tools = append(tools, map[string]any{"type": "function", "function": nested})
				continue
			}
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name":        tool["name"],
				"description": tool["description"],
				"parameters":  tool["parameters"],
			}})
		}
	}
	return tools
}

func responsesToolChoice(raw any) any {
	switch typed := raw.(type) {
	case string:
		if typed != "" {
			return typed
		}
	case map[string]any:
		if typed["type"] == "function" {
			if nested, ok := typed["function"].(map[string]any); ok {
				return map[string]any{"type": "function", "function": nested}
			}
			if name, _ := typed["name"].(string); name != "" {
				return map[string]any{
					"type":     "function",
					"function": map[string]any{"name": name},
				}
			}
		}
	}
	return nil
}

func geminiToChat(doc map[string]any) map[string]any {
	messages := make([]any, 0)
	if system := geminiText(firstPresent(doc["systemInstruction"], doc["system_instruction"])); system != "" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	callSeq := 0
	lastCallIDByName := map[string]string{}

	for _, item := range asArray(doc["contents"]) {
		content, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role, _ := content["role"].(string)
		if role == "model" {
			role = "assistant"
		}
		if role == "" {
			role = "user"
		}

		var visible strings.Builder
		var contentParts []any
		hasMedia := false
		var toolCalls []any
		var toolResults []any

		for _, rawPart := range asArray(content["parts"]) {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := part["text"].(string); ok && text != "" {
				visible.WriteString(text)
				contentParts = append(contentParts, map[string]any{"type": "text", "text": text})
			}
			if inline := asMap(firstPresent(part["inlineData"], part["inline_data"])); inline != nil {
				data, _ := inline["data"].(string)
				mime, _ := firstPresent(inline["mimeType"], inline["mime_type"]).(string)
				if data != "" {
					if mime == "" {
						mime = "image/png"
					}
					hasMedia = true
					contentParts = append(contentParts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": "data:" + mime + ";base64," + data},
					})
				}
			}
			if fileData := asMap(firstPresent(part["fileData"], part["file_data"])); fileData != nil {
				uri, _ := firstPresent(fileData["fileUri"], fileData["file_uri"]).(string)
				if uri != "" {
					hasMedia = true
					contentParts = append(contentParts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": uri},
					})
				}
			}
			if fc := asMap(firstPresent(part["functionCall"], part["function_call"])); fc != nil {
				name, _ := fc["name"].(string)
				callSeq++
				callID, _ := fc["id"].(string)
				if callID == "" {
					callID = fmt.Sprintf("call_%d_%s", callSeq, name)
				}
				lastCallIDByName[name] = callID
				argsRaw, _ := abi.EncodeJSON(fc["args"])
				if len(argsRaw) == 0 || string(argsRaw) == "null" {
					argsRaw = []byte("{}")
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   callID,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": string(argsRaw),
					},
				})
			}
			if fr := asMap(firstPresent(part["functionResponse"], part["function_response"])); fr != nil {
				name, _ := fr["name"].(string)
				callID, _ := fr["id"].(string)
				if callID == "" {
					callID = lastCallIDByName[name]
				}
				if callID == "" {
					callID = name
				}
				respText := ""
				if respObj, ok := fr["response"]; ok && respObj != nil {
					if s, isStr := respObj.(string); isStr {
						respText = s
					} else if raw, err := abi.EncodeJSON(respObj); err == nil {
						respText = string(raw)
					}
				}
				toolResults = append(toolResults, map[string]any{
					"role":         "tool",
					"tool_call_id": callID,
					"content":      respText,
				})
			}
		}

		messages = append(messages, toolResults...)
		if len(toolResults) > 0 && visible.Len() == 0 && !hasMedia && len(toolCalls) == 0 {
			continue
		}
		out := map[string]any{"role": role}
		switch {
		case hasMedia:
			out["content"] = contentParts
		case visible.Len() > 0 || len(toolCalls) == 0:
			out["content"] = visible.String()
		default:
			out["content"] = nil
		}
		if len(toolCalls) > 0 {
			out["tool_calls"] = toolCalls
		}
		messages = append(messages, out)
	}

	chat := map[string]any{"messages": messages}
	if tools := geminiTools(doc["tools"]); len(tools) > 0 {
		chat["tools"] = tools
	}
	if tc := geminiToolChoice(firstPresent(doc["toolConfig"], doc["tool_config"])); tc != nil {
		chat["tool_choice"] = tc
	}
	if cfg := asMap(firstPresent(doc["generationConfig"], doc["generation_config"])); cfg != nil {
		copyIfPresent(chat, cfg, "temperature", "topP", "top_p")
		if topP, ok := chat["topP"]; ok {
			chat["top_p"] = topP
			delete(chat, "topP")
		}
		if value := firstPresent(cfg["maxOutputTokens"], cfg["max_output_tokens"]); value != nil {
			chat["max_tokens"] = value
		}
		if thinking := asMap(firstPresent(cfg["thinkingConfig"], cfg["thinking_config"])); thinking != nil {
			if budget, ok := numberOf(firstPresent(thinking["thinkingBudget"], thinking["thinking_budget"])); ok {
				if effort := budgetToEffort(budget); effort != "" {
					chat["reasoning_effort"] = effort
				}
			}
		}
	}
	return chat
}

func geminiTools(raw any) []any {
	var tools []any
	for _, entry := range asArray(raw) {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		decls := asArray(firstPresent(obj["functionDeclarations"], obj["function_declarations"]))
		for _, rawDecl := range decls {
			decl, ok := rawDecl.(map[string]any)
			if !ok {
				continue
			}
			name, _ := decl["name"].(string)
			if name == "" {
				continue
			}
			fn := map[string]any{"name": name}
			if desc, ok := decl["description"]; ok && desc != nil {
				fn["description"] = desc
			}
			if params, ok := decl["parameters"]; ok && params != nil {
				fn["parameters"] = params
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
	}
	return tools
}

func geminiToolChoice(raw any) any {
	cfg := asMap(raw)
	if cfg == nil {
		return nil
	}
	fc := asMap(firstPresent(cfg["functionCallingConfig"], cfg["function_calling_config"]))
	if fc == nil {
		return nil
	}
	mode, _ := fc["mode"].(string)
	switch strings.ToUpper(strings.TrimSpace(mode)) {
	case "AUTO":
		return "auto"
	case "ANY":
		return "required"
	case "NONE":
		return "none"
	default:
		return nil
	}
}

func geminiText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case map[string]any:
		if parts, ok := typed["parts"]; ok {
			return geminiText(parts)
		}
		return textOf(typed["text"])
	case []any:
		var buf strings.Builder
		for _, item := range typed {
			buf.WriteString(geminiText(item))
		}
		return buf.String()
	default:
		return ""
	}
}

func textOf(value any) string {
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

func asArray(value any) []any {
	items, _ := value.([]any)
	return items
}

func asMap(value any) map[string]any {
	m, _ := value.(map[string]any)
	return m
}

func copyIfPresent(dst, src map[string]any, keys ...string) {
	for _, key := range keys {
		if value, ok := src[key]; ok {
			dst[key] = value
		}
	}
}

func firstPresent(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

type jsonNumber interface {
	Float64() (float64, error)
}

func numberOf(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case jsonNumber:
		number, err := typed.Float64()
		return number, err == nil
	default:
		return 0, false
	}
}

// budgetToEffort maps a numeric thinking token budget onto a standard effort level.
func budgetToEffort(budget float64) string {
	switch {
	case budget <= 0:
		return "none"
	case budget <= 2048:
		return "low"
	case budget <= 8192:
		return "medium"
	case budget <= 24576:
		return "high"
	default:
		return "max"
	}
}
