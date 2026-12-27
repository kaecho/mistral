package protocol

import (
	"encoding/json"
	"testing"
)

func decodeMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode json: %v", err)
	}
	return doc
}

// Regression test for the 9 production 400 errors observed on server 59:
// {"code":"3051","message":"thinking: Extra inputs are not permitted","param":"thinking"}
func TestOpenAIChatTranslatesAndStripsTopLevelThinking(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		body       string
		compat     bool
		model      string
		wantEffort string
	}{
		{
			name:       "compat_disabled_to_none",
			body:       `{"model":"deepseek-v4.1-flash","thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`,
			compat:     true,
			model:      "deepseek-v4-1-flash-1017",
			wantEffort: "none",
		},
		{
			name:       "native_disabled_to_none",
			body:       `{"model":"deepseek-v4.1-flash","thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`,
			compat:     false,
			model:      "deepseek-v4-1-flash-1017",
			wantEffort: "none",
		},
		{
			name:       "compat_enabled_with_budget",
			body:       `{"model":"deepseek-v4.1-flash","thinking":{"type":"enabled","budget_tokens":16000},"messages":[{"role":"user","content":"hi"}]}`,
			compat:     true,
			model:      "deepseek-v4-1-flash-1017",
			wantEffort: "high",
		},
		{
			name:       "compat_adaptive_sets_high",
			body:       `{"model":"deepseek-v4.1-flash","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`,
			compat:     true,
			model:      "deepseek-v4-1-flash-1017",
			wantEffort: "high",
		},
		{
			name:       "existing_reasoning_effort_not_overwritten",
			body:       `{"model":"deepseek-v4.1-flash","reasoning_effort":"max","thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`,
			compat:     true,
			model:      "deepseek-v4-1-flash-1017",
			wantEffort: "max",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, ok := PrepareRequest(PrepareInput{
				OriginalRequest: []byte(tc.body),
				SourceFormat:    "openai",
				UpstreamModel:   tc.model,
				Stream:          true,
				Compat:          tc.compat,
			})
			if !ok {
				t.Fatal("PrepareRequest rejected payload")
			}
			doc := decodeMap(t, out.Payload)
			if _, exists := doc["thinking"]; exists {
				t.Fatalf("top-level thinking survived: %#v", doc)
			}
			if doc["reasoning_effort"] != tc.wantEffort {
				t.Fatalf("reasoning_effort = %#v, want %q", doc["reasoning_effort"], tc.wantEffort)
			}
		})
	}
}

func TestClaudeToChatToolsImagesEffortAndNoEmptyUserShell(t *testing.T) {
	t.Parallel()
	body := []byte(`{
		"max_tokens": 128,
		"system": "be brief",
		"thinking": {"type": "enabled", "budget_tokens": 1000},
		"tools": [{"name": "bash", "description": "run shell", "input_schema": {"type": "object"}}],
		"tool_choice": {"type": "any"},
		"messages": [
			{"role": "user", "content": [
				{"type": "text", "text": "describe"},
				{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "QUJD"}}
			]},
			{"role": "assistant", "content": [
				{"type": "thinking", "thinking": "calc"},
				{"type": "tool_use", "id": "call_1", "name": "bash", "input": {"command": "ls"}}
			]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "call_1", "content": "file.go"}
			]}
		]
	}`)
	out, ok := PrepareRequest(PrepareInput{
		Payload:       body,
		SourceFormat:  "claude",
		UpstreamModel: "zai-glm-5-3",
		Compat:        true,
		VibeBilling:   true,
	})
	if !ok {
		t.Fatal("PrepareRequest failed")
	}
	doc := decodeMap(t, out.Payload)
	// budget_tokens 1000 -> low (valid on zai-glm-5-3: low/high/max).
	if doc["reasoning_effort"] != "low" {
		t.Fatalf("reasoning_effort = %#v, want low", doc["reasoning_effort"])
	}
	if doc["tool_choice"] != "required" {
		t.Fatalf("tool_choice = %#v, want required", doc["tool_choice"])
	}
	tools, _ := doc["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["function"].(map[string]any)["name"] != "bash" {
		t.Fatalf("tools = %#v", doc["tools"])
	}
	msgs := doc["messages"].([]any)
	// system + user(image) + assistant(tool_calls) + tool(tool_result) = 4 messages (NO empty user shell!)
	if len(msgs) != 4 {
		t.Fatalf("len(messages) = %d, want 4 (empty user shell must be omitted): %#v", len(msgs), msgs)
	}
	if msgs[3].(map[string]any)["role"] != "tool" {
		t.Fatalf("last message should be tool result, got %#v", msgs[3])
	}
	userParts, ok := msgs[1].(map[string]any)["content"].([]any)
	if !ok || len(userParts) != 2 || userParts[1].(map[string]any)["type"] != "image_url" {
		t.Fatalf("multimodal user content = %#v", msgs[1])
	}
	// Vibe billing attribution must survive sanitization.
	meta, _ := doc["metadata"].(map[string]any)
	if meta[VibeAttributionField] != VibeAttributionValue {
		t.Fatalf("vibe metadata missing: %#v", doc["metadata"])
	}
}

func TestResponsesToChatInstructionsToolChoiceAndImages(t *testing.T) {
	t.Parallel()
	body := []byte(`{
		"instructions": "you are concise",
		"input": [
			{"role": "user", "content": [
				{"type": "input_text", "text": "inspect"},
				{"type": "input_image", "image_url": "https://example.com/a.png"}
			]}
		],
		"tools": [{"type": "function", "name": "lookup", "parameters": {"type": "object"}}],
		"tool_choice": {"type": "function", "name": "lookup"},
		"reasoning": {"effort": "low"},
		"max_output_tokens": 64
	}`)
	out, ok := PrepareRequest(PrepareInput{
		Payload:       body,
		SourceFormat:  "openai-response",
		UpstreamModel: "mistral-vibe-cli-latest",
		Stream:        true,
		Compat:        true,
	})
	if !ok {
		t.Fatal("PrepareRequest failed")
	}
	doc := decodeMap(t, out.Payload)
	if doc["reasoning_effort"] != "high" {
		t.Fatalf("reasoning_effort = %#v, want high on vibe-cli ladder", doc["reasoning_effort"])
	}
	msgs := doc["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "you are concise" {
		t.Fatalf("instructions not prepended: %#v", msgs)
	}
	userParts := msgs[1].(map[string]any)["content"].([]any)
	if len(userParts) != 2 || userParts[1].(map[string]any)["type"] != "image_url" {
		t.Fatalf("image part lost: %#v", userParts)
	}
	tc, _ := doc["tool_choice"].(map[string]any)
	if tc == nil || tc["function"].(map[string]any)["name"] != "lookup" {
		t.Fatalf("tool_choice = %#v", doc["tool_choice"])
	}
}

func TestGeminiToChatToolsFunctionCallsAndMultimodal(t *testing.T) {
	t.Parallel()
	body := []byte(`{
		"systemInstruction": {"parts": [{"text": "brief"}]},
		"tools": [{"functionDeclarations": [{"name": "weather", "description": "get weather", "parameters": {"type": "object"}}]}],
		"toolConfig": {"functionCallingConfig": {"mode": "ANY"}},
		"contents": [
			{"role": "user", "parts": [{"text": "check"}, {"inlineData": {"mimeType": "image/jpeg", "data": "AAAA"}}]},
			{"role": "model", "parts": [{"functionCall": {"name": "weather", "args": {"city": "Paris"}}}]},
			{"role": "user", "parts": [{"functionResponse": {"name": "weather", "response": {"temp": 20}}}]}
		],
		"generationConfig": {"maxOutputTokens": 64, "thinkingConfig": {"thinkingBudget": 30000}}
	}`)
	out, ok := PrepareRequest(PrepareInput{
		Payload:       body,
		SourceFormat:  "gemini",
		UpstreamModel: "zai-glm-5-3",
		Compat:        true,
	})
	if !ok {
		t.Fatal("PrepareRequest failed")
	}
	doc := decodeMap(t, out.Payload)
	if doc["reasoning_effort"] != "max" || doc["tool_choice"] != "required" {
		t.Fatalf("effort=%v tool_choice=%v", doc["reasoning_effort"], doc["tool_choice"])
	}
	msgs := doc["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("len(msgs) = %d, want 4: %#v", len(msgs), msgs)
	}
	if msgs[2].(map[string]any)["role"] != "assistant" || len(msgs[2].(map[string]any)["tool_calls"].([]any)) != 1 {
		t.Fatalf("assistant function call = %#v", msgs[2])
	}
	if msgs[3].(map[string]any)["role"] != "tool" {
		t.Fatalf("tool response = %#v", msgs[3])
	}
}

func TestSplitSSEHandlesLFAndCRLF(t *testing.T) {
	t.Parallel()
	input := []byte("data: {\"a\":1}\r\n\r\ndata: {\"b\":2}\n\ndata: partial")
	frames, rest := SplitSSE(input)
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2: %q", len(frames), frames)
	}
	if string(rest) != "data: partial" {
		t.Fatalf("rest = %q", rest)
	}
}

func TestFrameCarriesOutputNativeAndCompatAndKeepAlive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		frame string
		want  bool
	}{
		{"keepalive_comment", ": keep-alive\n\n", false},
		{"done_marker", "data: [DONE]\n\n", false},
		{"empty_role_preamble", "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\n", false},
		{"compat_text", "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n", true},
		{"compat_reasoning", "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"think\"}}]}\n\n", true},
		{"tool_call", "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"1\"}]}}]}\n\n", true},
		{"native_thinking_array", "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"pondering\"}]}]}}]}\n\n", true},
		{"native_text_array", "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"answer\"}]}}]}\n\n", true},
		{"native_empty_thinking_array", "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[]}]}}]}\n\n", false},
		{"crlf_compat_text", "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\r\n\r\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := FrameCarriesOutput([]byte(tc.frame)); got != tc.want {
				t.Fatalf("FrameCarriesOutput(%q) = %v, want %v", tc.frame, got, tc.want)
			}
		})
	}
}

func TestEffortNormalizationAndUsageReasoningTokens(t *testing.T) {
	t.Parallel()
	if got := NormalizeEffort("deepseek-v4-1-flash-1017", "medium"); got != "high" {
		t.Fatalf("deepseek medium -> %q, want high", got)
	}
	if got := NormalizeEffort("mistral-vibe-cli-latest", "off"); got != "none" {
		t.Fatalf("vibe off -> %q, want none", got)
	}
	if got := NormalizeEffort("mistral-large-latest", "bogus"); got != "" {
		t.Fatalf("unknown effort -> %q, want empty", got)
	}
	for _, model := range []string{"mistral-5-flash", "mistral-5-0-flash", "mistral-5-nano", "mistral-5-0-nano"} {
		if got := NormalizeEffort(model, "xhigh"); got != "max" {
			t.Fatalf("%s xhigh -> %q, want max", model, got)
		}
		if got := NormalizeEffort(model, "medium"); got != "high" {
			t.Fatalf("%s medium -> %q, want high", model, got)
		}
	}

	usage := UsageFromJSON([]byte(`{"usage":{"prompt_tokens":100,"completion_tokens":50,"prompt_tokens_details":{"cached_tokens":80},"completion_tokens_details":{"reasoning_tokens":30}}}`))
	if usage.Prompt != 100 || usage.Completion != 50 || usage.Cached != 80 || usage.Reasoning != 30 {
		t.Fatalf("usage = %#v", usage)
	}
}
