package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/billing"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/probe"
	"github.com/kaecho/mistral/internal/routing"
	"github.com/kaecho/mistral/internal/telemetry"
	"github.com/kaecho/mistral/internal/transport"
	"github.com/kaecho/mistral/internal/webui"
)

// Handler serves the CPA management console HTML and JSON RPC actions at
// POST /v0/management/mistral/api.
type Handler struct {
	version   string
	schema    *abi.SchemaTracker
	config    *config.Store
	routing   *routing.Tracker
	billing   *billing.Manager
	telemetry *telemetry.Store
	transport *transport.Manager
	probe     *probe.Runner
}

// Dependencies injects all services required by the management Handler.
type Dependencies struct {
	Version   string
	Schema    *abi.SchemaTracker
	Config    *config.Store
	Routing   *routing.Tracker
	Billing   *billing.Manager
	Telemetry *telemetry.Store
	Transport *transport.Manager
	Probe     *probe.Runner
}

// NewHandler constructs an isolated management Handler.
func NewHandler(deps Dependencies) *Handler {
	return &Handler{
		version:   deps.Version,
		schema:    deps.Schema,
		config:    deps.Config,
		routing:   deps.Routing,
		billing:   deps.Billing,
		telemetry: deps.Telemetry,
		transport: deps.Transport,
		probe:     deps.Probe,
	}
}

// CredentialView is the per-credential DTO in PublicState.
type CredentialView struct {
	ID       string             `json:"id"`
	Label    string             `json:"label"`
	Mask     string             `json:"mask"`
	HasKey   bool               `json:"has_key"`
	Disabled bool               `json:"disabled"`
	Priority int                `json:"priority"`
	Quota    *billing.QuotaView `json:"quota"`
	Health   routing.HealthView `json:"health"`
}

// ModelView is the per-model mapping DTO in PublicState.
type ModelView struct {
	ID         string `json:"id"`
	UpstreamID string `json:"upstream_id"`
	Reasoning  string `json:"reasoning"`
}

// PublicState is the complete state payload returned by state and mutating actions.
type PublicState struct {
	BaseURL                 string                 `json:"base_url"`
	ConsoleURL              string                 `json:"console_url"`
	Endpoint                string                 `json:"endpoint"`
	ChatEndpoint            string                 `json:"chat_endpoint"`
	RoutingStrategy         string                 `json:"routing_strategy"`
	LogRetention            int                    `json:"log_retention"`
	StreamIdleSeconds       int                    `json:"stream_idle_seconds"`
	FirstByteSeconds        int                    `json:"first_byte_seconds"`
	FirstByteRetries        int                    `json:"first_byte_retries"`
	AffinityRotateOnTimeout bool                   `json:"affinity_rotate_on_timeout"`
	H2PingIntervalSeconds   int                    `json:"h2_ping_interval_seconds"`
	IdleConnTimeoutSeconds  int                    `json:"idle_conn_timeout_seconds"`
	Failover                bool                   `json:"failover"`
	IgnoreProxy             bool                   `json:"ignore_proxy"`
	CooldownSeconds         int                    `json:"cooldown_seconds"`
	QuotaMonitoring         bool                   `json:"quota_monitoring"`
	QuotaRefreshSeconds     int                    `json:"quota_refresh_seconds"`
	VibeBilling             bool                   `json:"vibe_billing"`
	Credentials             []CredentialView       `json:"credentials"`
	Models                  []ModelView            `json:"models"`
	Active                  string                 `json:"active"`
	ActiveLabel             string                 `json:"active_label"`
	Configured              bool                   `json:"configured"`
	Stats                   telemetry.LogSummary   `json:"stats"`
	Recent                  []telemetry.RequestLog `json:"recent"`
	Version                 string                 `json:"version"`
	ConfigPath              string                 `json:"config_path"`
	SchemaVersion           uint32                 `json:"schema_version"`
	Transport               transport.Diagnostics  `json:"transport"`
}

// PublicState builds the current PublicState snapshot.
func (h *Handler) PublicState() PublicState {
	current := h.config.Get()
	h.routing.DropMissing(current)

	creds := make([]CredentialView, 0, len(current.Credentials))
	for _, item := range current.Credentials {
		exhausted := h.billing.ExhaustedFor(current, item.ID)
		creds = append(creds, CredentialView{
			ID:       item.ID,
			Label:    item.Label,
			Mask:     config.MaskKey(item.APIKey),
			HasKey:   strings.TrimSpace(item.APIKey) != "",
			Disabled: item.Disabled,
			Priority: item.Priority,
			Quota:    h.billing.View(item.ID, current.QuotaMonitoring, current.VibeBilling),
			Health:   h.routing.View(item, exhausted),
		})
	}

	models := make([]ModelView, 0, len(current.Models))
	for _, item := range current.Models {
		models = append(models, ModelView{
			ID:         item.Client,
			UpstreamID: item.Upstream,
			Reasoning:  item.Reasoning,
		})
	}

	activeItems := h.routing.AvailableCandidates(current, func(id string) bool {
		return h.billing.ExhaustedFor(current, id)
	}, false)
	var activeCred config.Credential
	if len(activeItems) > 0 {
		activeCred = activeItems[0]
	}

	logs := h.telemetry.Recent(200)
	recent := make([]telemetry.RequestLog, 0, 30)
	if len(logs) > 30 {
		recent = append(recent, logs[:30]...)
	} else {
		recent = append(recent, logs...)
	}

	chatEndpoint, _ := current.ChatEndpoint()
	schemaVer := uint32(abi.LegacySchemaVersion)
	if h.schema != nil {
		schemaVer = h.schema.DeclaredVersion()
	}

	return PublicState{
		BaseURL:                 current.BaseURL,
		ConsoleURL:              current.ConsoleURL,
		Endpoint:                config.NormalizeEndpoint(current.Endpoint),
		ChatEndpoint:            chatEndpoint,
		RoutingStrategy:         config.NormalizeRoutingStrategy(current.RoutingStrategy),
		LogRetention:            current.LogRetention,
		StreamIdleSeconds:       current.StreamIdleSeconds,
		FirstByteSeconds:        current.FirstByteSeconds,
		FirstByteRetries:        current.FirstByteRetries,
		AffinityRotateOnTimeout: current.AffinityRotateOnTimeout,
		H2PingIntervalSeconds:   current.H2PingIntervalSeconds,
		IdleConnTimeoutSeconds:  current.IdleConnTimeoutSeconds,
		Failover:                current.Failover,
		IgnoreProxy:             current.IgnoreProxy,
		CooldownSeconds:         current.CooldownSeconds,
		QuotaMonitoring:         current.QuotaMonitoring,
		QuotaRefreshSeconds:     current.QuotaRefreshSeconds,
		VibeBilling:             current.VibeBilling,
		Credentials:             creds,
		Models:                  models,
		Active:                  activeCred.ID,
		ActiveLabel:             activeCred.Label,
		Configured:              current.Configured(),
		Stats:                   telemetry.Summarize(logs),
		Recent:                  recent,
		Version:                 h.version,
		ConfigPath:              h.config.Paths().ConfigPath(),
		SchemaVersion:           schemaVer,
		Transport:               h.transport.Diagnostics(current),
	}
}

type modelInput struct {
	ID         string `json:"id"`
	UpstreamID string `json:"upstream_id"`
	Reasoning  string `json:"reasoning"`
}

type adminRequest struct {
	Action                  string       `json:"action"`
	ID                      string       `json:"id"`
	OriginalID              string       `json:"original_id"`
	Label                   string       `json:"label"`
	APIKey                  string       `json:"api_key"`
	Disabled                *bool        `json:"disabled"`
	Priority                *int         `json:"priority"`
	UpstreamID              string       `json:"upstream_id"`
	Reasoning               *string      `json:"reasoning"`
	BaseURL                 *string      `json:"base_url"`
	ConsoleURL              *string      `json:"console_url"`
	Endpoint                string       `json:"endpoint"`
	RoutingStrategy         *string      `json:"routing_strategy"`
	LogRetention            *int         `json:"log_retention"`
	StreamIdleSeconds       *int         `json:"stream_idle_seconds"`
	FirstByteSeconds        *int         `json:"first_byte_seconds"`
	FirstByteRetries        *int         `json:"first_byte_retries"`
	AffinityRotateOnTimeout *bool        `json:"affinity_rotate_on_timeout"`
	H2PingIntervalSeconds   *int         `json:"h2_ping_interval_seconds"`
	IdleConnTimeoutSeconds  *int         `json:"idle_conn_timeout_seconds"`
	Failover                *bool        `json:"failover"`
	IgnoreProxy             *bool        `json:"ignore_proxy"`
	CooldownSeconds         *int         `json:"cooldown_seconds"`
	QuotaMonitoring         *bool        `json:"quota_monitoring"`
	QuotaRefresh            *int         `json:"quota_refresh_seconds"`
	VibeBilling             *bool        `json:"vibe_billing"`
	Limit                   int          `json:"limit"`
	StatusClass             string       `json:"status_class"`
	Credential              string       `json:"credential"`
	Model                   string       `json:"model"`
	Billing                 string       `json:"billing"`
	IncludeProbes           *bool        `json:"include_probes"`
	Query                   string       `json:"query"`
	CredentialID            string       `json:"credential_id"`
	Items                   []modelInput `json:"items"`
	Prompt                  string       `json:"prompt"`
	SystemPrompt            string       `json:"system_prompt"`
	MaxTokens               int          `json:"max_tokens"`
	Probe                   bool         `json:"probe"`
	Format                  string       `json:"format"`
}

// HandleManagement dispatches CPA's management.handle RPC request.
func (h *Handler) HandleManagement(request []byte) []byte {
	var req struct {
		Method         string `json:"Method"`
		Path           string `json:"Path"`
		Body           []byte `json:"Body"`
		HostCallbackID string `json:"host_callback_id"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return abi.ErrorEnvelope("bad_request", err.Error(), http.StatusBadRequest)
	}
	if req.Method == http.MethodPost && strings.Contains(req.Path, "/mistral/api") {
		status, body := h.HandleAPI(context.Background(), req.Body, req.HostCallbackID)
		return abi.MustOK(map[string]any{
			"StatusCode": status,
			"Headers": map[string][]string{
				"content-type":  {"application/json"},
				"cache-control": {"no-store"},
			},
			"Body": body,
		})
	}
	return abi.MustOK(map[string]any{
		"StatusCode": http.StatusOK,
		"Headers": map[string][]string{
			"content-type":  {"text/html; charset=utf-8"},
			"cache-control": {"no-store"},
		},
		"Body": webui.ConsoleHTML(),
	})
}

type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// HandleAPI processes one JSON management API request.
func (h *Handler) HandleAPI(ctx context.Context, body []byte, callbackID string) (int, []byte) {
	var req adminRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return http.StatusBadRequest, jsonError("invalid json")
	}

	switch req.Action {
	case "", "state":
		return http.StatusOK, jsonValue(h.PublicState())

	case "logs":
		res := h.telemetry.Query(telemetry.LogFilter{
			Limit:         req.Limit,
			StatusClass:   req.StatusClass,
			Credential:    req.Credential,
			Model:         req.Model,
			Billing:       req.Billing,
			IncludeProbes: req.IncludeProbes,
			Query:         req.Query,
		})
		return http.StatusOK, jsonValue(res)

	case "clear-logs":
		cleared, err := h.telemetry.Clear()
		if err != nil {
			return http.StatusInternalServerError, jsonError(err.Error())
		}
		return http.StatusOK, jsonValue(map[string]any{"ok": true, "cleared": cleared})

	case "quota":
		current := h.config.Get()
		if current.QuotaMonitoring {
			h.billing.RefreshQuotas(ctx, current, callbackID, strings.TrimSpace(req.ID))
		}
		return http.StatusOK, jsonValue(h.PublicState())

	case "put-credential":
		var changedKeyID string
		_, err := h.config.Mutate(func(next *config.Settings) error {
			status, msg, resetID := putCredential(next, req)
			if status != 0 {
				return &statusError{code: status, msg: msg}
			}
			changedKeyID = resetID
			return nil
		})
		if err != nil {
			return mapMutateError(err)
		}
		if changedKeyID != "" {
			h.routing.Reset(changedKeyID)
			h.billing.DropSnapshot(changedKeyID)
		}
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "delete-credential":
		id := strings.TrimSpace(req.ID)
		_, err := h.config.Mutate(func(next *config.Settings) error {
			kept := make([]config.Credential, 0, len(next.Credentials))
			for _, item := range next.Credentials {
				if item.ID != id {
					kept = append(kept, item)
				}
			}
			next.Credentials = kept
			return nil
		})
		if err != nil {
			return mapMutateError(err)
		}
		h.routing.Reset(id)
		h.billing.DropSnapshot(id)
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "put-model":
		_, err := h.config.Mutate(func(next *config.Settings) error {
			return putModel(next, req)
		})
		if err != nil {
			return mapMutateError(err)
		}
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "put-models":
		_, err := h.config.Mutate(func(next *config.Settings) error {
			return putModels(next, req.Items)
		})
		if err != nil {
			return mapMutateError(err)
		}
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "delete-model":
		id := strings.TrimSpace(req.ID)
		_, err := h.config.Mutate(func(next *config.Settings) error {
			kept := make([]config.ModelAlias, 0, len(next.Models))
			for _, item := range next.Models {
				if item.Client != id {
					kept = append(kept, item)
				}
			}
			next.Models = kept
			return nil
		})
		if err != nil {
			return mapMutateError(err)
		}
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "put-settings":
		updated, err := h.config.Mutate(func(next *config.Settings) error {
			applySettingsPatch(next, req)
			if valErr := config.ValidateRuntimeSettings(*next); valErr != nil {
				return &statusError{code: http.StatusBadRequest, msg: valErr.Error()}
			}
			next.Endpoint = config.NormalizeEndpoint(next.Endpoint)
			next.RoutingStrategy = config.NormalizeRoutingStrategy(next.RoutingStrategy)
			return nil
		})
		if err != nil {
			return mapMutateError(err)
		}
		h.transport.SyncSettings(updated)
		h.billing.WakeMonitor()
		return http.StatusOK, jsonValue(h.PublicState())

	case "test-credential":
		return http.StatusOK, jsonValue(h.probe.TestCredential(ctx, callbackID, h.config.Get(), strings.TrimSpace(req.ID)))

	case "fetch-models":
		return http.StatusOK, jsonValue(h.probe.FetchModels(ctx, callbackID, h.config.Get(), strings.TrimSpace(req.CredentialID)))

	case "test-model":
		return http.StatusOK, jsonValue(h.probe.TestModel(ctx, callbackID, h.config.Get(), probe.TestModelInput{
			ID:           strings.TrimSpace(req.ID),
			CredentialID: strings.TrimSpace(req.CredentialID),
			Prompt:       req.Prompt,
			SystemPrompt: req.SystemPrompt,
			Reasoning:    req.Reasoning,
			MaxTokens:    req.MaxTokens,
		}))

	case "reset-cooldown":
		// Mutates in-memory health and 402 suspect state only; never touches config.yaml.
		id := strings.TrimSpace(req.ID)
		h.routing.Reset(id)
		h.billing.ClearSuspect(id)
		return http.StatusOK, jsonValue(h.PublicState())

	case "diagnostics":
		current := h.config.Get()
		resp := map[string]any{
			"ok":        true,
			"transport": h.transport.Diagnostics(current),
		}
		if req.Probe {
			resp["probes"] = h.probe.RunDiagnosticsProbes(ctx, callbackID, current, strings.TrimSpace(req.CredentialID))
		}
		return http.StatusOK, jsonValue(resp)

	case "reset-transport":
		h.transport.ResetPools()
		return http.StatusOK, jsonValue(map[string]any{
			"ok":        true,
			"transport": h.transport.Diagnostics(h.config.Get()),
		})

	case "export-config":
		exported, err := config.Export(h.config.Get(), req.Format, h.config.Paths().ConfigPath())
		if err != nil {
			return http.StatusBadRequest, jsonError(err.Error())
		}
		return http.StatusOK, jsonValue(exported)

	case "validate-config":
		candidate := h.config.Get()
		applySettingsPatch(&candidate, req)
		res := config.Validate(candidate)
		return http.StatusOK, jsonValue(map[string]any{
			"ok":       true,
			"valid":    res.Valid,
			"errors":   res.Errors,
			"warnings": res.Warnings,
		})

	default:
		return http.StatusBadRequest, jsonError("unknown action")
	}
}

func mapMutateError(err error) (int, []byte) {
	var se *statusError
	if errors.As(err, &se) {
		return se.code, jsonError(se.msg)
	}
	return http.StatusInternalServerError, jsonError(err.Error())
}

func applySettingsPatch(next *config.Settings, req adminRequest) {
	if req.BaseURL != nil {
		next.BaseURL = strings.TrimRight(strings.TrimSpace(*req.BaseURL), "/")
	}
	if req.ConsoleURL != nil {
		next.ConsoleURL = strings.TrimRight(strings.TrimSpace(*req.ConsoleURL), "/")
	}
	if value := strings.TrimSpace(req.Endpoint); value != "" {
		next.Endpoint = strings.ToLower(value)
	}
	if req.RoutingStrategy != nil {
		next.RoutingStrategy = strings.ToLower(strings.TrimSpace(*req.RoutingStrategy))
	}
	if req.LogRetention != nil {
		next.LogRetention = *req.LogRetention
	}
	if req.StreamIdleSeconds != nil {
		next.StreamIdleSeconds = *req.StreamIdleSeconds
	}
	if req.FirstByteSeconds != nil {
		next.FirstByteSeconds = *req.FirstByteSeconds
	}
	if req.FirstByteRetries != nil {
		next.FirstByteRetries = *req.FirstByteRetries
	}
	if req.AffinityRotateOnTimeout != nil {
		next.AffinityRotateOnTimeout = *req.AffinityRotateOnTimeout
	}
	if req.H2PingIntervalSeconds != nil {
		next.H2PingIntervalSeconds = *req.H2PingIntervalSeconds
	}
	if req.IdleConnTimeoutSeconds != nil {
		next.IdleConnTimeoutSeconds = *req.IdleConnTimeoutSeconds
	}
	if req.Failover != nil {
		next.Failover = *req.Failover
	}
	if req.IgnoreProxy != nil {
		next.IgnoreProxy = *req.IgnoreProxy
	}
	if req.CooldownSeconds != nil {
		next.CooldownSeconds = *req.CooldownSeconds
	}
	if req.QuotaMonitoring != nil {
		next.QuotaMonitoring = *req.QuotaMonitoring
	}
	if req.QuotaRefresh != nil {
		next.QuotaRefreshSeconds = *req.QuotaRefresh
	}
	if req.VibeBilling != nil {
		next.VibeBilling = *req.VibeBilling
	}
}

func putCredential(next *config.Settings, req adminRequest) (status int, msg string, resetID string) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = fmt.Sprintf("key-%d", time.Now().UnixNano())
	}
	label := strings.TrimSpace(req.Label)
	key := strings.TrimSpace(req.APIKey)
	if strings.ContainsAny(key, "\r\n") {
		return http.StatusBadRequest, "api key must be a single line", ""
	}
	for i := range next.Credentials {
		if next.Credentials[i].ID != id {
			continue
		}
		item := &next.Credentials[i]
		if label != "" {
			item.Label = label
		}
		if key != "" && key != item.APIKey {
			item.APIKey = key
			resetID = item.ID
		}
		if req.Disabled != nil {
			item.Disabled = *req.Disabled
		}
		if req.Priority != nil {
			item.Priority = abi.ClampInt(*req.Priority, 0, 1000)
		}
		if item.Label == "" {
			item.Label = item.ID
		}
		return 0, "", resetID
	}
	if key == "" {
		return http.StatusBadRequest, "api key is required", ""
	}
	priority := 10
	if req.Priority != nil {
		priority = abi.ClampInt(*req.Priority, 0, 1000)
	}
	disabled := false
	if req.Disabled != nil {
		disabled = *req.Disabled
	}
	if label == "" {
		label = id
	}
	next.Credentials = append(next.Credentials, config.Credential{
		ID:       id,
		Label:    label,
		APIKey:   key,
		Disabled: disabled,
		Priority: priority,
	})
	return 0, "", ""
}

func putModel(next *config.Settings, req adminRequest) error {
	id := strings.TrimSpace(req.ID)
	origID := strings.TrimSpace(req.OriginalID)
	upstream := strings.TrimSpace(req.UpstreamID)
	if id == "" || upstream == "" {
		return &statusError{code: http.StatusBadRequest, msg: "model id and upstream id are required"}
	}
	reasoning := ""
	if req.Reasoning != nil {
		reasoning = strings.TrimSpace(*req.Reasoning)
	}

	if origID != "" && origID != id {
		for _, item := range next.Models {
			if item.Client == id {
				return &statusError{code: http.StatusBadRequest, msg: "model id already exists"}
			}
		}
		for i := range next.Models {
			if next.Models[i].Client == origID {
				next.Models[i].Client = id
				next.Models[i].Upstream = upstream
				next.Models[i].Reasoning = reasoning
				return nil
			}
		}
	}

	for i := range next.Models {
		if next.Models[i].Client == id {
			next.Models[i].Upstream = upstream
			next.Models[i].Reasoning = reasoning
			return nil
		}
	}
	next.Models = append(next.Models, config.ModelAlias{
		Client:    id,
		Upstream:  upstream,
		Reasoning: reasoning,
	})
	return nil
}

func putModels(next *config.Settings, items []modelInput) error {
	if len(items) == 0 || len(items) > 200 {
		return &statusError{code: http.StatusBadRequest, msg: "between 1 and 200 models are required"}
	}
	existing := make(map[string]bool, len(next.Models))
	for _, item := range next.Models {
		existing[item.Client] = true
	}
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		upstream := strings.TrimSpace(item.UpstreamID)
		if id == "" || upstream == "" {
			return &statusError{code: http.StatusBadRequest, msg: "model id and upstream id are required"}
		}
		if existing[id] {
			continue
		}
		existing[id] = true
		next.Models = append(next.Models, config.ModelAlias{
			Client:    id,
			Upstream:  upstream,
			Reasoning: strings.TrimSpace(item.Reasoning),
		})
	}
	return nil
}

func jsonValue(value any) []byte {
	raw, _ := json.Marshal(value)
	return raw
}

func jsonError(message string) []byte {
	raw, _ := json.Marshal(map[string]string{"error": message})
	return raw
}
