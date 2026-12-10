package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/billing"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/protocol"
	"github.com/kaecho/mistral/internal/routing"
	"github.com/kaecho/mistral/internal/telemetry"
	"github.com/kaecho/mistral/internal/transport"
)

const (
	modelsPath        = "/models"
	billingBudgetPath = "/billing/budget"
	probeTimeout      = 15 * time.Second
	maxPlaygroundText = 4000
)

// UpstreamModel represents a model entry discovered from GET /models.
type UpstreamModel struct {
	ID           string         `json:"id"`
	OwnedBy      string         `json:"owned_by,omitempty"`
	Created      int64          `json:"created,omitempty"`
	Capabilities map[string]any `json:"capabilities,omitempty"`
}

// EndpointProbe reports connectivity check results for one diagnostic target.
type EndpointProbe struct {
	Target     string `json:"target"`
	URL        string `json:"url"`
	OK         bool   `json:"ok"`
	Status     int    `json:"status"`
	DurationMs int64  `json:"duration_ms"`
	Protocol   string `json:"protocol,omitempty"`
	Error      string `json:"error,omitempty"`
	Skipped    bool   `json:"skipped,omitempty"`
}

// TestModelInput configures an interactive model playground or quick check request.
type TestModelInput struct {
	ID           string
	CredentialID string
	Prompt       string
	SystemPrompt string
	Reasoning    *string
	MaxTokens    int
}

// Runner performs active probes, upstream model discovery, interactive model
// playground runs, and parallel multi-endpoint diagnostics.
type Runner struct {
	transport *transport.Manager
	routing   *routing.Tracker
	telemetry *telemetry.Store
}

// NewRunner constructs a probe Runner wired to isolated runtime components.
func NewRunner(tr *transport.Manager, rt *routing.Tracker, logs *telemetry.Store) *Runner {
	return &Runner{
		transport: tr,
		routing:   rt,
		telemetry: logs,
	}
}

// ParseModelList parses OpenAI/Mistral GET /models JSON payloads into a sorted,
// deduplicated list.
func ParseModelList(body []byte) ([]UpstreamModel, error) {
	var envelope struct {
		Data   []UpstreamModel `json:"data"`
		Models []UpstreamModel `json:"models"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	items := envelope.Data
	if len(items) == 0 {
		items = envelope.Models
	}
	seen := map[string]bool{}
	out := make([]UpstreamModel, 0, len(items))
	for _, item := range items {
		item.ID = strings.TrimSpace(item.ID)
		if item.ID == "" || seen[item.ID] || strings.ContainsAny(item.ID, "\r\n\t") {
			continue
		}
		seen[item.ID] = true
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out, nil
}

func firstModelIDs(models []UpstreamModel, limit int) []string {
	if limit <= 0 || limit > len(models) {
		limit = len(models)
	}
	ids := make([]string, 0, limit)
	for _, item := range models[:limit] {
		ids = append(ids, item.ID)
	}
	return ids
}

func modelHeaders(cred config.Credential) map[string][]string {
	return map[string][]string{
		"Authorization": {"Bearer " + cred.APIKey},
		"Accept":        {"application/json"},
	}
}

// TestCredential probes GET /models for one credential.
func (r *Runner) TestCredential(ctx context.Context, callbackID string, current config.Settings, id string) map[string]any {
	cred, ok := r.routing.SelectCredential(current, id)
	if !ok {
		return map[string]any{"ok": false, "error": "select a credential that has an API key"}
	}
	started := time.Now()
	res, err := r.transport.Do(ctx, transport.DoOptions{
		CallbackID:      callbackID,
		IgnoreProxy:     current.IgnoreProxy,
		Method:          http.MethodGet,
		URL:             strings.TrimRight(current.BaseURL, "/") + modelsPath,
		Headers:         modelHeaders(cred),
		Timeout:         probeTimeout,
		H2PingInterval:  current.H2PingIntervalSeconds,
		IdleConnTimeout: current.IdleConnTimeoutSeconds,
		RedactSecret:    cred.APIKey,
	})
	elapsed := time.Since(started)
	if err != nil {
		msg := abi.RedactSecret(err.Error(), cred.APIKey)
		r.routing.RecordProbe(cred.ID, 0, elapsed, msg, current.CooldownSeconds)
		return map[string]any{
			"ok": false, "status": 0, "duration_ms": elapsed.Milliseconds(),
			"credential_id": cred.ID, "credential_label": cred.Label, "error": msg,
		}
	}
	if !transport.UpstreamStatusOK(res.StatusCode) {
		message := abi.TruncateText(abi.RedactSecret(string(res.Body), cred.APIKey), 500)
		if message == "" {
			message = fmt.Sprintf("upstream status %d", res.StatusCode)
		}
		r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, message, current.CooldownSeconds)
		return map[string]any{
			"ok": false, "status": res.StatusCode, "duration_ms": elapsed.Milliseconds(),
			"credential_id": cred.ID, "credential_label": cred.Label, "error": message,
		}
	}
	models, parseErr := ParseModelList(res.Body)
	r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, "", current.CooldownSeconds)
	result := map[string]any{
		"ok": true, "status": res.StatusCode, "duration_ms": elapsed.Milliseconds(),
		"model_count": len(models), "models": firstModelIDs(models, 8),
		"credential_id": cred.ID, "credential_label": cred.Label,
	}
	if parseErr != nil {
		result["warning"] = "models response was not understood: " + parseErr.Error()
	}
	return result
}

// FetchModels retrieves the full upstream model catalog from GET /models.
func (r *Runner) FetchModels(ctx context.Context, callbackID string, current config.Settings, credentialID string) map[string]any {
	cred, ok := r.routing.SelectCredential(current, credentialID)
	if !ok {
		return map[string]any{"ok": false, "error": "select a credential that has an API key"}
	}
	started := time.Now()
	res, err := r.transport.Do(ctx, transport.DoOptions{
		CallbackID:      callbackID,
		IgnoreProxy:     current.IgnoreProxy,
		Method:          http.MethodGet,
		URL:             strings.TrimRight(current.BaseURL, "/") + modelsPath,
		Headers:         modelHeaders(cred),
		Timeout:         probeTimeout,
		H2PingInterval:  current.H2PingIntervalSeconds,
		IdleConnTimeout: current.IdleConnTimeoutSeconds,
		RedactSecret:    cred.APIKey,
	})
	elapsed := time.Since(started)
	if err != nil {
		msg := abi.RedactSecret(err.Error(), cred.APIKey)
		r.routing.RecordProbe(cred.ID, 0, elapsed, msg, current.CooldownSeconds)
		return map[string]any{"ok": false, "error": msg, "credential_id": cred.ID, "credential_label": cred.Label}
	}
	if !transport.UpstreamStatusOK(res.StatusCode) {
		message := abi.TruncateText(abi.RedactSecret(string(res.Body), cred.APIKey), 500)
		if message == "" {
			message = fmt.Sprintf("upstream status %d", res.StatusCode)
		}
		r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, message, current.CooldownSeconds)
		return map[string]any{
			"ok": false, "status": res.StatusCode, "error": message,
			"credential_id": cred.ID, "credential_label": cred.Label,
		}
	}
	models, parseErr := ParseModelList(res.Body)
	if parseErr != nil {
		r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, "", current.CooldownSeconds)
		return map[string]any{
			"ok": false, "status": res.StatusCode,
			"error":         "models response was not understood: " + parseErr.Error(),
			"credential_id": cred.ID, "credential_label": cred.Label,
		}
	}
	r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, "", current.CooldownSeconds)
	return map[string]any{
		"ok": true, "status": res.StatusCode, "duration_ms": elapsed.Milliseconds(),
		"models": models, "credential_id": cred.ID, "credential_label": cred.Label,
	}
}

// TestModel sends a non-stream chat probe (or interactive Playground turn) for
// a mapped model, honoring vibe-billing, custom prompts, reasoning override,
// and smart max_tokens defaults.
func (r *Runner) TestModel(ctx context.Context, callbackID string, current config.Settings, in TestModelInput) map[string]any {
	alias, ok := current.FindModelAlias(strings.TrimSpace(in.ID))
	if !ok {
		return map[string]any{"ok": false, "error": "model mapping was not found"}
	}
	cred, ok := r.routing.SelectCredential(current, strings.TrimSpace(in.CredentialID))
	if !ok {
		return map[string]any{"ok": false, "error": "select a credential that has an API key"}
	}

	rawReasoning := alias.Reasoning
	if in.Reasoning != nil {
		rawReasoning = strings.TrimSpace(*in.Reasoning)
	}
	effort := ""
	if rawReasoning != "" {
		effort = protocol.NormalizeEffort(alias.Upstream, rawReasoning)
	}

	prompt := strings.TrimSpace(in.Prompt)
	customPrompt := prompt != ""
	if prompt == "" {
		prompt = "Reply with OK."
	}

	maxTokens := in.MaxTokens
	if maxTokens < 0 || maxTokens > 4096 {
		return map[string]any{"ok": false, "error": "max_tokens must be between 1 and 4096"}
	}
	if maxTokens == 0 {
		if (effort != "" && effort != "none") || customPrompt {
			maxTokens = 256
		} else {
			maxTokens = 64
		}
	}

	messages := make([]any, 0, 2)
	if sys := strings.TrimSpace(in.SystemPrompt); sys != "" {
		messages = append(messages, map[string]any{"role": "system", "content": sys})
	}
	messages = append(messages, map[string]any{"role": "user", "content": prompt})

	payload := map[string]any{
		"model":      alias.Upstream,
		"messages":   messages,
		"max_tokens": maxTokens,
		"stream":     false,
	}
	if effort != "" {
		payload["reasoning_effort"] = effort
	}
	if current.VibeBilling {
		protocol.ApplyVibeAttribution(payload)
	}
	raw, err := abi.EncodeJSON(payload)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}

	started := time.Now()
	chatURL, _ := current.ChatEndpoint()
	billingMode := protocol.BillingLabel(current.VibeBilling)
	billingDisplay := billingMode
	if billingDisplay == "" {
		billingDisplay = "api"
	}

	firstByte := time.Duration(current.FirstByteSeconds) * time.Second
	res, err := r.transport.Do(ctx, transport.DoOptions{
		CallbackID:  callbackID,
		IgnoreProxy: current.IgnoreProxy,
		Method:      http.MethodPost,
		URL:         chatURL,
		Headers: map[string][]string{
			"Authorization": {"Bearer " + cred.APIKey},
			"Content-Type":  {"application/json"},
			"Accept":        {"application/json"},
		},
		Body:            raw,
		FirstByteBudget: firstByte,
		H2PingInterval:  current.H2PingIntervalSeconds,
		IdleConnTimeout: current.IdleConnTimeoutSeconds,
		RedactSecret:    cred.APIKey,
	})
	elapsed := time.Since(started)
	entry := telemetry.RequestLog{
		Model:      alias.Client,
		Upstream:   alias.Upstream,
		Credential: cred.Label,
		Status:     res.StatusCode,
		TTFBMs:     elapsed.Milliseconds(),
		DurationMs: elapsed.Milliseconds(),
		Billing:    billingMode,
		Attempts:   1,
		Probe:      true,
		Endpoint:   chatURL,
		Transport:  res.Transport,
	}
	transport.ApplyTrace(&entry, res.Trace)

	result := map[string]any{
		"ok":               false,
		"status":           res.StatusCode,
		"duration_ms":      elapsed.Milliseconds(),
		"ttfb_ms":          elapsed.Milliseconds(),
		"model":            alias.Client,
		"upstream_id":      alias.Upstream,
		"credential_id":    cred.ID,
		"credential_label": cred.Label,
		"endpoint":         chatURL,
		"billing":          billingDisplay,
	}
	if effort != "" {
		result["reasoning_effort"] = effort
	}

	if err != nil {
		status := http.StatusBadGateway
		if res.StatusCode == transport.StatusClientGone {
			status = transport.StatusClientGone
		}
		clean := abi.RedactSecret(err.Error(), cred.APIKey)
		entry.Status = status
		entry.Error = clean
		result["status"] = status
		result["error"] = clean
		r.routing.RecordProbe(cred.ID, 0, elapsed, clean, current.CooldownSeconds)
		if r.telemetry != nil {
			r.telemetry.Append(entry)
		}
		return result
	}
	if !transport.UpstreamStatusOK(res.StatusCode) {
		message := abi.TruncateText(abi.RedactSecret(string(res.Body), cred.APIKey), 800)
		if message == "" {
			message = fmt.Sprintf("upstream status %d", res.StatusCode)
		}
		entry.Error = message
		result["error"] = message
		if routing.CredentialFaultStatus(res.StatusCode) {
			r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, message, current.CooldownSeconds)
		} else {
			r.routing.RecordSuccess(cred.ID)
			r.routing.RecordLatency(cred.ID, elapsed)
		}
		if r.telemetry != nil {
			r.telemetry.Append(entry)
		}
		return result
	}

	reply, reasoning, usage := protocol.ResponsePreview(res.Body)
	entry.Status = res.StatusCode
	entry.ApplyUsage(usage, elapsed.Milliseconds())
	r.routing.RecordProbe(cred.ID, res.StatusCode, elapsed, "", current.CooldownSeconds)
	if r.telemetry != nil {
		r.telemetry.Append(entry)
	}

	result["ok"] = true
	result["reply"] = abi.TruncateText(reply, maxPlaygroundText)
	if reasoning != "" {
		result["reasoning"] = abi.TruncateText(reasoning, maxPlaygroundText)
	}
	result["prompt_tokens"] = usage.Prompt
	result["completion_tokens"] = usage.Completion
	result["cached_tokens"] = usage.Cached
	return result
}

// RunDiagnosticsProbes probes models, billing, and console endpoints in parallel.
func (r *Runner) RunDiagnosticsProbes(ctx context.Context, callbackID string, current config.Settings, credentialID string) []EndpointProbe {
	base := strings.TrimRight(current.BaseURL, "/")
	console := strings.TrimRight(strings.TrimSpace(current.ConsoleURL), "/")

	cred, hasCred := r.routing.SelectCredential(current, credentialID)

	targets := []struct {
		name string
		url  string
		skip string
	}{
		{name: "models", url: base + modelsPath},
		{name: "billing", url: base + billingBudgetPath},
		{name: "console", url: console + billing.WhoamiPath},
	}
	if console == "" {
		targets[2].url = ""
		targets[2].skip = "console-url is empty"
	}

	results := make([]EndpointProbe, len(targets))
	var wg sync.WaitGroup

	for i, target := range targets {
		if target.skip != "" {
			results[i] = EndpointProbe{
				Target:  target.name,
				URL:     target.url,
				Skipped: true,
				Error:   target.skip,
			}
			continue
		}
		if !hasCred {
			results[i] = EndpointProbe{
				Target:  target.name,
				URL:     target.url,
				Skipped: true,
				Error:   "no credential with API key configured",
			}
			continue
		}
		wg.Add(1)
		go func(idx int, name, targetURL string) {
			defer wg.Done()
			started := time.Now()
			res, err := r.transport.Do(ctx, transport.DoOptions{
				CallbackID:      callbackID,
				IgnoreProxy:     current.IgnoreProxy,
				Method:          http.MethodGet,
				URL:             targetURL,
				Headers:         modelHeaders(cred),
				Timeout:         probeTimeout,
				H2PingInterval:  current.H2PingIntervalSeconds,
				IdleConnTimeout: current.IdleConnTimeoutSeconds,
				RedactSecret:    cred.APIKey,
			})
			dur := time.Since(started).Milliseconds()
			if err != nil {
				results[idx] = EndpointProbe{
					Target:     name,
					URL:        targetURL,
					OK:         false,
					Status:     res.StatusCode,
					DurationMs: dur,
					Protocol:   res.Trace.Protocol,
					Error:      abi.TruncateText(abi.RedactSecret(err.Error(), cred.APIKey), 300),
				}
				return
			}
			ok := transport.UpstreamStatusOK(res.StatusCode)
			errMsg := ""
			if !ok {
				errMsg = abi.TruncateText(abi.RedactSecret(string(res.Body), cred.APIKey), 300)
				if errMsg == "" {
					errMsg = fmt.Sprintf("HTTP %d", res.StatusCode)
				}
			}
			results[idx] = EndpointProbe{
				Target:     name,
				URL:        targetURL,
				OK:         ok,
				Status:     res.StatusCode,
				DurationMs: dur,
				Protocol:   res.Trace.Protocol,
				Error:      errMsg,
			}
		}(i, target.name, target.url)
	}
	wg.Wait()
	return results
}
