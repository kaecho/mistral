package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/admin"
	"github.com/kaecho/mistral/internal/billing"
	"github.com/kaecho/mistral/internal/cache"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/probe"
	"github.com/kaecho/mistral/internal/routing"
	"github.com/kaecho/mistral/internal/telemetry"
	"github.com/kaecho/mistral/internal/transport"
)

// Options configures a self-contained plugin Runtime (zero package globals).
type Options struct {
	Version              string
	Host                 abi.HostCaller
	PathOptions          config.PathOptions
	ContextPollInterval  time.Duration
	ContextPoller        func(callbackID string) (bool, error)
	DisableQuotaMonitor  bool
	UpstreamRetryBackoff *time.Duration
	AffinityEpochs       *cache.AffinityEpochStore
	DoFunc               func(ctx context.Context, opts transport.DoOptions) (transport.HTTPResult, error)
	StreamFunc           func(opts transport.StreamOptions) (int, transport.TraceInfo, error)
}

// Runtime wires every Mistral plugin subsystem via explicit dependency
// injection so multiple instances can coexist and run t.Parallel() tests.
type Runtime struct {
	version             string
	disableQuotaMonitor bool
	retryBackoff        time.Duration

	Schema         *abi.SchemaTracker
	Config         *config.Store
	Routing        *routing.Tracker
	AffinityEpochs *cache.AffinityEpochStore
	Transport      *transport.Manager
	Billing        *billing.Manager
	Telemetry      *telemetry.Store
	Probe          *probe.Runner
	Admin          *admin.Handler

	doFunc     func(ctx context.Context, opts transport.DoOptions) (transport.HTTPResult, error)
	streamFunc func(opts transport.StreamOptions) (int, transport.TraceInfo, error)
}

// NewRuntime constructs a fully wired Mistral plugin Runtime.
func NewRuntime(opts Options) *Runtime {
	ver := opts.Version
	if ver == "" {
		ver = "0.8.1"
	}
	retryBackoff := routing.UpstreamRetryBackoff
	if opts.UpstreamRetryBackoff != nil {
		retryBackoff = *opts.UpstreamRetryBackoff
	}

	paths := config.NewPathResolver(opts.PathOptions)
	cfgStore := config.NewStore(paths)
	schema := &abi.SchemaTracker{}
	rt := routing.NewTracker()
	affinityEpochs := opts.AffinityEpochs
	if affinityEpochs == nil {
		affinityEpochs = cache.NewAffinityEpochStore()
	}
	tr := transport.NewManager(transport.Options{
		Host:                    opts.Host,
		Schema:                  schema,
		Version:                 ver,
		PollInterval:            opts.ContextPollInterval,
		ContextPoller:           opts.ContextPoller,
		ActiveAffinityRotations: affinityEpochs.ActiveCount,
	})
	tel := telemetry.NewStore(paths.RequestLogPath, func() int {
		return cfgStore.Get().LogRetention
	})

	bill := billing.NewManager(paths.QuotaCachePath, func(ctx context.Context, current config.Settings, cred config.Credential, callbackID, url string) (int, []byte, error) {
		res, err := tr.Do(ctx, transport.DoOptions{
			CallbackID:  callbackID,
			IgnoreProxy: current.IgnoreProxy,
			Method:      http.MethodGet,
			URL:         url,
			Headers: map[string][]string{
				"Authorization": {"Bearer " + cred.APIKey},
				"Accept":        {"application/json"},
				"User-Agent":    {"kaecho-mistral/" + ver},
			},
			Timeout:         billing.RequestTimeout,
			H2PingInterval:  current.H2PingIntervalSeconds,
			IdleConnTimeout: current.IdleConnTimeoutSeconds,
			RedactSecret:    cred.APIKey,
		})
		return res.StatusCode, res.Body, err
	})

	pr := probe.NewRunner(tr, rt, tel)
	adm := admin.NewHandler(admin.Dependencies{
		Version:   ver,
		Schema:    schema,
		Config:    cfgStore,
		Routing:   rt,
		Billing:   bill,
		Telemetry: tel,
		Transport: tr,
		Probe:     pr,
	})

	doFn := opts.DoFunc
	if doFn == nil {
		doFn = tr.Do
	}
	streamFn := opts.StreamFunc
	if streamFn == nil {
		streamFn = tr.StreamUpstream
	}

	return &Runtime{
		version:             ver,
		disableQuotaMonitor: opts.DisableQuotaMonitor,
		retryBackoff:        retryBackoff,
		Schema:              schema,
		Config:              cfgStore,
		Routing:             rt,
		AffinityEpochs:      affinityEpochs,
		Transport:           tr,
		Billing:             bill,
		Telemetry:           tel,
		Probe:               pr,
		Admin:               adm,
		doFunc:              doFn,
		streamFunc:          streamFn,
	}
}

// Shutdown cleanly cancels background goroutines (quota monitor) and closes
// all idle HTTP/2 transport pools.
func (r *Runtime) Shutdown() {
	if r == nil {
		return
	}
	if r.Billing != nil {
		r.Billing.Shutdown()
	}
	if r.Transport != nil {
		r.Transport.Shutdown()
	}
	if r.AffinityEpochs != nil {
		r.AffinityEpochs.Reset()
	}
}

// HandleMethod dispatches one CPA JSON ABI v1 plugin method call.
func (r *Runtime) HandleMethod(method string, request []byte) []byte {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		var life abi.LifecycleRequest
		_ = json.Unmarshal(request, &life)
		r.Schema.SetHostVersion(life.SchemaVersion)
		parsed := config.ParseSettings(life.ConfigYAML)
		r.Config.Set(parsed)
		r.Transport.SyncSettings(parsed)
		if !r.disableQuotaMonitor {
			r.Billing.StartMonitor(r.Config.Get)
		}
		return r.RegistrationJSON()

	case "model.register", "model.static", "model.for_auth":
		return r.ModelsJSON()

	case "auth.identifier":
		return abi.MustOK(map[string]any{"identifier": abi.PluginConfigKey})

	case "auth.parse", "auth.refresh":
		return AuthResponse(request)

	case "auth.login.start", "auth.login.poll":
		return abi.MustOK(map[string]any{
			"status":  "error",
			"message": "paste the API key in the Mistral menu",
		})

	case "executor.identifier":
		return abi.MustOK(map[string]any{"identifier": abi.PluginConfigKey})

	case "executor.execute":
		return r.Execute(request, false)

	case "executor.execute_stream":
		return r.Execute(request, true)

	case "executor.count_tokens":
		return abi.MustOK(map[string]any{"Payload": []byte(`{"input_tokens":0,"output_tokens":0}`)})

	case "quota.identifier":
		return abi.MustOK(map[string]any{"identifier": abi.PluginConfigKey})

	case "quota.describe":
		return billing.DescribeJSON()

	case "quota.fetch":
		current := r.Config.Get()
		return r.Billing.FetchJSON(context.Background(), request, current, func() (config.Credential, bool) {
			return r.Routing.SelectCredential(current, "")
		})

	case "quota.reset":
		return billing.ResetJSON()

	case "executor.http_request":
		return abi.MustOK(map[string]any{
			"StatusCode": http.StatusNotFound,
			"Body":       []byte(`{"error":"not found"}`),
		})

	case "management.register":
		return abi.MustOK(map[string]any{
			"resources": []map[string]string{{
				"Path":        "/console",
				"Menu":        "Mistral",
				"Description": "Mistral credentials, model mappings, transport diagnostics, and request logs.",
			}},
			"routes": []map[string]string{{
				"Method": http.MethodPost,
				"Path":   "/mistral/api",
			}},
		})

	case "management.handle":
		return r.Admin.HandleManagement(request)

	default:
		return abi.ErrorEnvelope("unknown_method", "unknown method: "+method, 0)
	}
}

// RegistrationJSON returns the CPA plugin.register metadata and capabilities envelope.
func (r *Runtime) RegistrationJSON() []byte {
	return abi.MustOK(map[string]any{
		"schema_version": r.Schema.DeclaredVersion(),
		"metadata": map[string]any{
			"Name":             abi.PluginConfigKey,
			"Version":          r.version,
			"Author":           "kaecho",
			"GitHubRepository": "https://github.com/kaecho/mistral",
			"ConfigFields": []map[string]string{
				{"Name": "base-url", "Type": "string", "Description": "Mistral API base URL, including /v1."},
				{"Name": "endpoint", "Type": "string", "Description": "auto, openai, or native. auto uses the /openai/v1 compatibility route on the official host."},
				{"Name": "console-url", "Type": "string", "Description": "Mistral console origin used to read the key scope (/api/vibe/whoami). Empty disables scope detection."},
				{"Name": "routing-strategy", "Type": "string", "Description": "priority (default) or round-robin across equal-priority healthy credentials."},
				{"Name": "api-key", "Type": "string", "Description": "Legacy single Mistral API key."},
				{"Name": "models", "Type": "string", "Description": "Client model names, optionally client=upstream."},
				{"Name": "log-retention", "Type": "number", "Description": "Number of request log entries to keep (10 to 5000)."},
				{"Name": "stream-idle-seconds", "Type": "number", "Description": "Cancel a stream after this many seconds without model output. 0 disables it. Default 300."},
				{"Name": "first-byte-seconds", "Type": "number", "Description": "Direct-mode response-header budget in seconds (0 to 900). 0 disables it. Default 300."},
				{"Name": "first-byte-retries", "Type": "number", "Description": "Opt-in retry count (0 or 1) on first-byte timeout when first-byte-seconds <= 90, using a fresh connection and escaping sticky x-affinity."},
				{"Name": "affinity-rotate-on-timeout", "Type": "bool", "Description": "Opt-in session-level x-affinity epoch rotation on first-byte timeout (30m in-memory TTL). Default false."},
				{"Name": "h2-ping-interval-seconds", "Type": "number", "Description": "HTTP/2 PING health-check interval on direct connections (0 to 300). 0 disables it. Default 15."},
				{"Name": "idle-conn-timeout-seconds", "Type": "number", "Description": "Idle HTTP connection pool timeout on direct connections (0 to 600). Default 45."},
				{"Name": "failover", "Type": "bool", "Description": "Try the next credential when the upstream rejects the current one."},
				{"Name": "ignore-proxy", "Type": "bool", "Description": "Dial Mistral directly instead of through the proxy the host configures."},
				{"Name": "cooldown-seconds", "Type": "number", "Description": "Base cooldown after a credential failure (0 to 3600)."},
				{"Name": "quota-monitoring", "Type": "bool", "Description": "Read the included monthly allowance per credential and route around keys whose allowance is spent."},
				{"Name": "quota-refresh-seconds", "Type": "number", "Description": "How often the background quota check runs (10 to 3600 seconds)."},
				{"Name": "vibe-billing", "Type": "bool", "Description": "Book forwarded requests against the Vibe Code allowance (default). Set false to bill the API allowance."},
			},
		},
		"capabilities": map[string]any{
			"model_registrar":         true,
			"auth_provider":           true,
			"executor":                true,
			"executor_model_scope":    "both",
			"executor_input_formats":  []string{"chat-completions", "responses", "anthropic", "gemini"},
			"executor_output_formats": []string{"chat-completions"},
			"management_api":          true,
			"quota_provider":          true,
		},
	})
}

// AuthResponse claims auth documents belonging to the mistral provider.
func AuthResponse(request []byte) []byte {
	ours := bytes.Contains(request, []byte("mistral.json"))
	if !ours {
		var doc struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(request, &doc); err == nil && doc.Type == abi.PluginConfigKey {
			ours = true
		}
	}
	if !ours {
		return abi.MustOK(map[string]any{"Handled": false})
	}
	return abi.MustOK(map[string]any{
		"Handled": true,
		"Auth": map[string]any{
			"Provider": abi.PluginConfigKey,
			"ID":       abi.PluginConfigKey,
			"FileName": "mistral.json",
			"Label":    "Mistral",
			"Metadata": map[string]any{"type": abi.PluginConfigKey},
		},
	})
}

// ModelsJSON advertises all configured client model aliases and supported
// reasoning effort levels to CPA.
func (r *Runtime) ModelsJSON() []byte {
	current := r.Config.Get()
	models := make([]map[string]any, 0, len(current.Models))
	for _, item := range current.Models {
		models = append(models, map[string]any{
			"ID":          item.Client,
			"Object":      "model",
			"OwnedBy":     "mistral",
			"DisplayName": item.Client,
			"Type":        "chat",
			"Thinking": map[string]any{
				"Min":            0,
				"Max":            128000,
				"ZeroAllowed":    true,
				"DynamicAllowed": true,
				"Levels":         []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"},
			},
		})
	}
	return abi.MustOK(map[string]any{
		"Provider": abi.PluginConfigKey,
		"Models":   models,
	})
}
