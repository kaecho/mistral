package protocol

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/kaecho/mistral/internal/abi"
)

// MaxPendingSSEBytes bounds unframed SSE accumulation to prevent OOM when an
// upstream sends non-SSE data.
const MaxPendingSSEBytes = 8 << 20

// SplitSSE splits complete SSE frames separated by either LF (\n\n) or CRLF
// (\r\n\r\n), returning the extracted frames and any remaining partial suffix.
func SplitSSE(buf []byte) ([][]byte, []byte) {
	var frames [][]byte
	for {
		lfIdx := bytes.Index(buf, []byte("\n\n"))
		crlfIdx := bytes.Index(buf, []byte("\r\n\r\n"))

		var sepIdx, sepLen int
		switch {
		case lfIdx >= 0 && crlfIdx >= 0:
			if crlfIdx < lfIdx {
				sepIdx, sepLen = crlfIdx, 4
			} else {
				sepIdx, sepLen = lfIdx, 2
			}
		case lfIdx >= 0:
			sepIdx, sepLen = lfIdx, 2
		case crlfIdx >= 0:
			sepIdx, sepLen = crlfIdx, 4
		default:
			return frames, buf
		}

		frames = append(frames, append([]byte(nil), buf[:sepIdx+sepLen]...))
		buf = buf[sepIdx+sepLen:]
	}
}

// ExtractSSEData extracts the JSON data payload from an SSE frame, ignoring
// comment lines (": keep-alive") and returning nil for comments or [DONE].
func ExtractSSEData(frame []byte) []byte {
	trimmed := bytes.TrimSpace(frame)
	if len(trimmed) == 0 || trimmed[0] == ':' {
		return nil
	}
	var dataParts [][]byte
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] == ':' {
			continue
		}
		if bytes.HasPrefix(line, []byte("data:")) {
			dataParts = append(dataParts, bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:"))))
		}
	}
	var data []byte
	if len(dataParts) > 0 {
		data = bytes.Join(dataParts, []byte("\n"))
	} else {
		data = trimmed
	}
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return nil
	}
	return data
}

// FrameCarriesOutput reports whether an SSE frame contains actual model output
// (text, reasoning/thinking content, or tool calls) rather than keep-alive
// comments, [DONE], or empty role preambles. It handles both OpenAI-compat
// string content and native Mistral []any content blocks.
func FrameCarriesOutput(frame []byte) bool {
	data := ExtractSSEData(frame)
	if len(data) == 0 {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return false
	}
	choices, _ := doc["choices"].([]any)
	for _, item := range choices {
		choice, ok := item.(map[string]any)
		if !ok {
			continue
		}
		delta, _ := choice["delta"].(map[string]any)
		if delta == nil {
			delta, _ = choice["message"].(map[string]any)
		}
		if delta == nil {
			continue
		}
		switch content := delta["content"].(type) {
		case string:
			if content != "" {
				return true
			}
		case []any:
			for _, rawPart := range content {
				part, ok := rawPart.(map[string]any)
				if !ok {
					continue
				}
				switch part["type"] {
				case "text":
					if text, _ := part["text"].(string); text != "" {
						return true
					}
				case "thinking":
					if ThinkingText(part["thinking"]) != "" {
						return true
					}
				default:
					if text, _ := part["text"].(string); text != "" {
						return true
					}
				}
			}
		}
		if reasoning, _ := delta["reasoning_content"].(string); reasoning != "" {
			return true
		}
		if calls, _ := delta["tool_calls"].([]any); len(calls) > 0 {
			return true
		}
	}
	return false
}

// UsageInfo holds parsed token counts from an OpenAI or Mistral response.
type UsageInfo struct {
	Prompt     int64
	Completion int64
	Cached     int64
	Reasoning  int64
}

// UsageFromJSON extracts token usage from a JSON response or SSE chunk payload.
func UsageFromJSON(raw []byte) UsageInfo {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return UsageInfo{}
	}
	return UsageFromValue(doc["usage"])
}

// UsageFromValue parses a decoded usage object map.
func UsageFromValue(value any) UsageInfo {
	usage, ok := value.(map[string]any)
	if !ok {
		return UsageInfo{}
	}
	number := func(keys ...string) int64 {
		for _, key := range keys {
			if n := numberFromMap(usage, key); n > 0 {
				return n
			}
		}
		return 0
	}
	out := UsageInfo{
		Prompt:     number("prompt_tokens", "input_tokens"),
		Completion: number("completion_tokens", "output_tokens"),
		Cached:     number("cached_tokens", "num_cached_tokens"),
		Reasoning:  number("reasoning_tokens"),
	}
	if details, ok := usage["prompt_tokens_details"].(map[string]any); ok {
		if cached := numberFromMap(details, "cached_tokens"); cached > 0 {
			out.Cached = cached
		}
	}
	if details, ok := usage["completion_tokens_details"].(map[string]any); ok {
		if reasoning := numberFromMap(details, "reasoning_tokens"); reasoning > 0 {
			out.Reasoning = reasoning
		}
	}
	if out.Prompt == 0 && out.Completion == 0 {
		out.Prompt = number("total_tokens")
	}
	return out
}

func numberFromMap(values map[string]any, key string) int64 {
	switch item := values[key].(type) {
	case float64:
		return int64(item)
	case json.Number:
		n, _ := item.Int64()
		return n
	case int64:
		return item
	case int:
		return int64(item)
	}
	return 0
}

// UsageFromSSEFrame extracts token usage from one SSE frame, if present.
func UsageFromSSEFrame(frame []byte) (UsageInfo, bool) {
	data := ExtractSSEData(frame)
	if len(data) == 0 || !bytes.Contains(data, []byte(`"usage"`)) {
		return UsageInfo{}, false
	}
	usage := UsageFromJSON(data)
	if usage.Prompt == 0 && usage.Completion == 0 && usage.Cached == 0 && usage.Reasoning == 0 {
		return UsageInfo{}, false
	}
	return usage, true
}

// ResponsePreview extracts assistant reply text, reasoning text, and usage from
// a non-stream chat completions response body.
func ResponsePreview(body []byte) (reply, reasoning string, usage UsageInfo) {
	normalized := body
	if rewritten, ok := RewriteResponseBody(body); ok {
		normalized = rewritten
	}
	var doc map[string]any
	if err := json.Unmarshal(normalized, &doc); err != nil {
		return "", "", UsageInfo{}
	}
	usage = UsageFromValue(doc["usage"])
	choices, _ := doc["choices"].([]any)
	if len(choices) == 0 {
		return "", "", usage
	}
	choice, _ := choices[0].(map[string]any)
	message, _ := choice["message"].(map[string]any)
	return textFromValue(message["content"]), firstString(message["reasoning_content"]), usage
}

func textFromValue(value any) string {
	switch item := value.(type) {
	case string:
		return item
	case []any:
		parts := make([]string, 0, len(item))
		for _, raw := range item {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text := firstString(part["text"]); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "")
	}
	return ""
}

// FailedStreamFrames builds the terminating error + [DONE] SSE frames sent to
// a downstream client when a stream is interrupted mid-flight.
func FailedStreamFrames(cause error) [][]byte {
	message := "upstream stream failed"
	if cause != nil {
		message = abi.TruncateText(cause.Error(), 400)
	}
	event, err := abi.EncodeJSON(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "upstream_error",
			"code":    "stream_interrupted",
		},
	})
	frames := make([][]byte, 0, 2)
	if err == nil {
		frames = append(frames, append(append([]byte("data: "), event...), []byte("\n\n")...))
	}
	return append(frames, []byte("data: [DONE]\n\n"))
}
