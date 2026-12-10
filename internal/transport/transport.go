package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/config"
)

const (
	// StatusClientGone is the non-standard 499 recorded when downstream closes
	// before a response completes.
	StatusClientGone = 499

	// DownstreamGoneMessage replaces host-internal stream error text.
	DownstreamGoneMessage = "downstream stream closed before the response was delivered"

	// DefaultH2PingTimeoutSeconds is the HTTP/2 PING ACK timeout (10s).
	DefaultH2PingTimeoutSeconds = 10

	// DefaultH2WriteByteTimeoutSeconds bounds blocked HTTP/2 writes (30s).
	DefaultH2WriteByteTimeoutSeconds = 30

	defaultDownstreamPoll = 2 * time.Second
)

// ErrFirstByteTimeout marks a request that received no response headers within
// the configured first-byte budget.
var ErrFirstByteTimeout = errors.New("upstream first byte timeout")

// ErrDownstreamGone marks a request cancelled because the caller closed the connection.
var ErrDownstreamGone = errors.New(DownstreamGoneMessage)

// Counters holds atomic operational transport counters exposed by Diagnostics.
type Counters struct {
	RequestsTotal       int64 `json:"requests_total"`
	DirectStreamsOpened int64 `json:"direct_streams_opened"`
	FirstByteTimeouts   int64 `json:"first_byte_timeouts"`
	IdleCutoffs         int64 `json:"idle_cutoffs"`
	DownstreamCancels   int64 `json:"downstream_cancels"`
	UpstreamRetries     int64 `json:"upstream_retries"`
	Failovers           int64 `json:"failovers"`
	H2Errors            int64 `json:"h2_errors"`
	H2PingFailures      int64 `json:"h2_ping_failures"`
	ReusedConnTimeouts  int64 `json:"reused_conn_timeouts"`
	FreshConnTimeouts   int64 `json:"fresh_conn_timeouts"`
	AffinityEscapes     int64 `json:"affinity_escapes"`
	AffinityRotations   int64 `json:"affinity_rotations"`
	PoolResets          int64 `json:"pool_resets"`
}

// Diagnostics is the JSON DTO returned in PublicState.transport and the
// diagnostics / reset-transport management actions.
type Diagnostics struct {
	Mode                     string   `json:"mode"`
	IgnoreProxy              bool     `json:"ignore_proxy"`
	ChatEndpoint             string   `json:"chat_endpoint"`
	EndpointMode             string   `json:"endpoint_mode"`
	FirstByteSeconds         int      `json:"first_byte_seconds"`
	FirstByteRetries         int      `json:"first_byte_retries"`
	AffinityRotateOnTimeout  bool     `json:"affinity_rotate_on_timeout"`
	ActiveAffinityRotations  int      `json:"active_affinity_rotations"`
	StreamIdleSeconds        int      `json:"stream_idle_seconds"`
	H2PingIntervalSeconds    int      `json:"h2_ping_interval_seconds"`
	H2PingTimeoutSeconds     int      `json:"h2_ping_timeout_seconds"`
	IdleConnTimeoutSeconds   int      `json:"idle_conn_timeout_seconds"`
	HTTP2Enabled             bool     `json:"http2_enabled"`
	HostContextDoneSupported bool     `json:"host_context_done_supported"`
	SchemaVersion            uint32   `json:"schema_version"`
	Counters                 Counters `json:"counters"`
	LastPoolResetAt          string   `json:"last_pool_reset_at"`
	LastError                string   `json:"last_error"`
	LastErrorAt              string   `json:"last_error_at"`
}

// DoOptions configures a non-streaming HTTP request through Manager.Do.
type DoOptions struct {
	CallbackID      string
	IgnoreProxy     bool
	Method          string
	URL             string
	Headers         map[string][]string
	Body            []byte
	FirstByteBudget time.Duration
	Timeout         time.Duration
	H2PingInterval  int
	IdleConnTimeout int
	ForceFreshConn  bool
	RedactSecret    string
}

// HTTPResult holds the result of a non-streaming upstream call.
type HTTPResult struct {
	StatusCode int
	Body       []byte
	Headers    http.Header
	Trace      TraceInfo
	Transport  string // "direct" | "host_bridge"
}

type poolConfigKey struct {
	firstByte       time.Duration
	h2PingInterval  int
	idleConnTimeout int
}

// Manager owns hardened Go 1.26 HTTP/2 direct transport pools, host-bridge
// adapters, downstream cancellation watchers, and diagnostic counters.
type Manager struct {
	host                    abi.HostCaller
	schema                  *abi.SchemaTracker
	userAgent               string
	contextPoller           func(callbackID string) (bool, error)
	pollInterval            time.Duration
	activeAffinityRotations func() int

	poolMu     sync.Mutex
	directPool *http.Transport
	directCfg  poolConfigKey
	streamPool *http.Transport
	streamCfg  poolConfigKey

	requestsTotal       atomic.Int64
	directStreamsOpened atomic.Int64
	firstByteTimeouts   atomic.Int64
	idleCutoffs         atomic.Int64
	downstreamCancels   atomic.Int64
	upstreamRetries     atomic.Int64
	failovers           atomic.Int64
	h2Errors            atomic.Int64
	h2PingFailures      atomic.Int64
	reusedConnTimeouts  atomic.Int64
	freshConnTimeouts   atomic.Int64
	affinityEscapes     atomic.Int64
	affinityRotations   atomic.Int64
	poolResets          atomic.Int64

	metaMu          sync.Mutex
	lastPoolResetAt time.Time
	lastError       string
	lastErrorAt     time.Time
}

// Options configures a transport Manager.
type Options struct {
	Host                    abi.HostCaller
	Schema                  *abi.SchemaTracker
	Version                 string
	PollInterval            time.Duration
	ContextPoller           func(callbackID string) (bool, error)
	ActiveAffinityRotations func() int
}

// NewManager creates an isolated transport Manager with zero package globals.
func NewManager(opts Options) *Manager {
	ua := "kaecho-mistral/0.8.0"
	if strings.TrimSpace(opts.Version) != "" {
		ua = "kaecho-mistral/" + strings.TrimSpace(opts.Version)
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultDownstreamPoll
	}
	schema := opts.Schema
	if schema == nil {
		schema = &abi.SchemaTracker{}
	}
	m := &Manager{
		host:                    opts.Host,
		schema:                  schema,
		userAgent:               ua,
		pollInterval:            poll,
		contextPoller:           opts.ContextPoller,
		activeAffinityRotations: opts.ActiveAffinityRotations,
	}
	if m.contextPoller == nil {
		m.contextPoller = m.defaultHostContextDone
	}
	return m
}

// BuildDirectTransport constructs a hardened Go 1.26 HTTP/2 transport bypassing
// process proxies, with TCP keepalive, Linux TCP_USER_TIMEOUT, and HTTP/2 PING
// health checks.
func (m *Manager) BuildDirectTransport(firstByte time.Duration, h2PingSeconds, idleConnSeconds int, bypassProxy bool) *http.Transport {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     15 * time.Second,
			Interval: 5 * time.Second,
			Count:    3,
		},
		Control: socketControl,
	}

	h2Cfg := &http.HTTP2Config{
		PingTimeout:      DefaultH2PingTimeoutSeconds * time.Second,
		WriteByteTimeout: DefaultH2WriteByteTimeoutSeconds * time.Second,
		CountError:       m.recordH2Error,
	}
	if h2PingSeconds > 0 {
		h2Cfg.SendPingTimeout = time.Duration(h2PingSeconds) * time.Second
	}

	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       time.Duration(idleConnSeconds) * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: firstByte,
		HTTP2:                 h2Cfg,
	}
	if bypassProxy {
		tr.Proxy = nil
	} else {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return tr
}

// DirectTransport returns a pooled proxy-bypassing transport tuned with the
// configured HTTP/2 ping and idle connection timeout.
func (m *Manager) DirectTransport(h2PingSeconds, idleConnSeconds int) *http.Transport {
	cfg := poolConfigKey{
		h2PingInterval:  h2PingSeconds,
		idleConnTimeout: idleConnSeconds,
	}
	m.poolMu.Lock()
	defer m.poolMu.Unlock()
	if m.directPool != nil && m.directCfg == cfg {
		return m.directPool
	}
	if m.directPool != nil {
		m.directPool.CloseIdleConnections()
	}
	m.directPool = m.BuildDirectTransport(0, h2PingSeconds, idleConnSeconds, true)
	m.directCfg = cfg
	return m.directPool
}

// DirectStreamTransport returns a pooled proxy-bypassing transport configured
// with ResponseHeaderTimeout = firstByte and HTTP/2 PING health checks.
// Evicted pools always have CloseIdleConnections() called to avoid socket leaks.
func (m *Manager) DirectStreamTransport(firstByte time.Duration, h2PingSeconds, idleConnSeconds int) *http.Transport {
	cfg := poolConfigKey{
		firstByte:       firstByte,
		h2PingInterval:  h2PingSeconds,
		idleConnTimeout: idleConnSeconds,
	}
	m.poolMu.Lock()
	defer m.poolMu.Unlock()
	if m.streamPool != nil && m.streamCfg == cfg {
		return m.streamPool
	}
	if m.streamPool != nil {
		m.streamPool.CloseIdleConnections()
	}
	m.streamPool = m.BuildDirectTransport(firstByte, h2PingSeconds, idleConnSeconds, true)
	m.streamCfg = cfg
	return m.streamPool
}

// ResetPools closes all idle connections on all direct transport pools and
// updates pool reset diagnostics.
func (m *Manager) ResetPools() {
	m.poolMu.Lock()
	if m.directPool != nil {
		m.directPool.CloseIdleConnections()
	}
	if m.streamPool != nil {
		m.streamPool.CloseIdleConnections()
	}
	m.poolMu.Unlock()

	m.poolResets.Add(1)
	m.metaMu.Lock()
	m.lastPoolResetAt = time.Now()
	m.metaMu.Unlock()
}

// Shutdown closes all idle connections across all pools cleanly on plugin unload.
func (m *Manager) Shutdown() {
	m.poolMu.Lock()
	if m.directPool != nil {
		m.directPool.CloseIdleConnections()
		m.directPool = nil
	}
	if m.streamPool != nil {
		m.streamPool.CloseIdleConnections()
		m.streamPool = nil
	}
	m.poolMu.Unlock()
}

// SyncSettings proactively applies updated HTTP/2 ping and idle timeout settings
// to pools (closing evicted idle connections immediately if they changed).
func (m *Manager) SyncSettings(s config.Settings) {
	m.poolMu.Lock()
	defer m.poolMu.Unlock()
	if m.directPool != nil && (m.directCfg.h2PingInterval != s.H2PingIntervalSeconds || m.directCfg.idleConnTimeout != s.IdleConnTimeoutSeconds) {
		m.directPool.CloseIdleConnections()
		m.directPool = nil
	}
	fb := time.Duration(s.FirstByteSeconds) * time.Second
	if m.streamPool != nil && (m.streamCfg.firstByte != fb || m.streamCfg.h2PingInterval != s.H2PingIntervalSeconds || m.streamCfg.idleConnTimeout != s.IdleConnTimeoutSeconds) {
		m.streamPool.CloseIdleConnections()
		m.streamPool = nil
	}
}

func (m *Manager) recordH2Error(errType string) {
	m.h2Errors.Add(1)
	lower := strings.ToLower(errType)
	if strings.Contains(lower, "ping") || strings.Contains(lower, "read_idle") {
		m.h2PingFailures.Add(1)
	}
}

// RecordRequest increments the total requests counter.
func (m *Manager) RecordRequest() { m.requestsTotal.Add(1) }

// RecordUpstreamRetry increments the upstream retries counter.
func (m *Manager) RecordUpstreamRetry() { m.upstreamRetries.Add(1) }

// RecordFailover increments the failover counter.
func (m *Manager) RecordFailover() { m.failovers.Add(1) }

// RecordAffinityEscape increments the sticky-pod x-affinity escape counter.
func (m *Manager) RecordAffinityEscape() { m.affinityEscapes.Add(1) }

// RecordAffinityRotation increments the session x-affinity epoch rotation counter.
func (m *Manager) RecordAffinityRotation() { m.affinityRotations.Add(1) }

// RecordError records the most recent redacted transport error for Diagnostics.
func (m *Manager) RecordError(message string) {
	message = abi.TruncateText(message, 400)
	if message == "" {
		return
	}
	m.metaMu.Lock()
	m.lastError = message
	m.lastErrorAt = time.Now()
	m.metaMu.Unlock()
}

// Diagnostics builds a Diagnostics snapshot aligned with current settings.
func (m *Manager) Diagnostics(s config.Settings) Diagnostics {
	chatURL, _ := s.ChatEndpoint()
	mode := "host_bridge"
	if s.IgnoreProxy {
		mode = "direct"
	}
	m.metaMu.Lock()
	lastReset := abi.FormatTime(m.lastPoolResetAt)
	lastErr := m.lastError
	lastErrAt := abi.FormatTime(m.lastErrorAt)
	m.metaMu.Unlock()

	activeRotations := 0
	if m.activeAffinityRotations != nil {
		activeRotations = m.activeAffinityRotations()
	}

	return Diagnostics{
		Mode:                     mode,
		IgnoreProxy:              s.IgnoreProxy,
		ChatEndpoint:             chatURL,
		EndpointMode:             config.NormalizeEndpoint(s.Endpoint),
		FirstByteSeconds:         s.FirstByteSeconds,
		FirstByteRetries:         s.FirstByteRetries,
		AffinityRotateOnTimeout:  s.AffinityRotateOnTimeout,
		ActiveAffinityRotations:  activeRotations,
		StreamIdleSeconds:        s.StreamIdleSeconds,
		H2PingIntervalSeconds:    s.H2PingIntervalSeconds,
		H2PingTimeoutSeconds:     DefaultH2PingTimeoutSeconds,
		IdleConnTimeoutSeconds:   s.IdleConnTimeoutSeconds,
		HTTP2Enabled:             true,
		HostContextDoneSupported: m.schema.SupportsContextDone(),
		SchemaVersion:            m.schema.DeclaredVersion(),
		Counters: Counters{
			RequestsTotal:       m.requestsTotal.Load(),
			DirectStreamsOpened: m.directStreamsOpened.Load(),
			FirstByteTimeouts:   m.firstByteTimeouts.Load(),
			IdleCutoffs:         m.idleCutoffs.Load(),
			DownstreamCancels:   m.downstreamCancels.Load(),
			UpstreamRetries:     m.upstreamRetries.Load(),
			Failovers:           m.failovers.Load(),
			H2Errors:            m.h2Errors.Load(),
			H2PingFailures:      m.h2PingFailures.Load(),
			ReusedConnTimeouts:  m.reusedConnTimeouts.Load(),
			FreshConnTimeouts:   m.freshConnTimeouts.Load(),
			AffinityEscapes:     m.affinityEscapes.Load(),
			AffinityRotations:   m.affinityRotations.Load(),
			PoolResets:          m.poolResets.Load(),
		},
		LastPoolResetAt: lastReset,
		LastError:       lastErr,
		LastErrorAt:     lastErrAt,
	}
}

// IsDownstreamDone asks the host once whether the request behind callbackID
// has already been cancelled by the downstream caller.
func (m *Manager) IsDownstreamDone(callbackID string) bool {
	if callbackID == "" || !m.schema.SupportsContextDone() || m.contextPoller == nil {
		return false
	}
	done, err := m.contextPoller(callbackID)
	return err == nil && done
}

func (m *Manager) defaultHostContextDone(callbackID string) (bool, error) {
	if m.host == nil {
		return false, errors.New("host caller not configured")
	}
	raw, err := m.host.Call("host.context.done", map[string]any{"host_callback_id": callbackID})
	if err != nil {
		return false, err
	}
	var state struct {
		Done bool `json:"done"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return false, err
	}
	return state.Done, nil
}

// WatchDownstream polls the host and cancels the in-flight context when the
// downstream caller disconnects.
func (m *Manager) WatchDownstream(callbackID string, stop <-chan struct{}, cancel context.CancelFunc, lost *atomic.Bool) {
	WatchDownstreamWith(callbackID, stop, cancel, lost, m.pollInterval, m.contextPoller)
}

// WatchDownstreamWith runs the downstream cancellation watcher with explicit
// poll interval and probe function for deterministic tests.
func WatchDownstreamWith(callbackID string, stop <-chan struct{}, cancel context.CancelFunc, lost *atomic.Bool, poll time.Duration, probe func(string) (bool, error)) {
	if probe == nil {
		return
	}
	if poll <= 0 {
		poll = defaultDownstreamPoll
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		done, err := probe(callbackID)
		if err != nil {
			return
		}
		if !done {
			continue
		}
		lost.Store(true)
		cancel()
		return
	}
}

// Do executes a non-streaming HTTP request via either the CPA host bridge
// (when ignoreProxy is false and callbackID is present) or the hardened direct
// HTTP/2 transport (with first-byte budget, httptrace, and watchDownstream).
func (m *Manager) Do(ctx context.Context, opts DoOptions) (HTTPResult, error) {
	if opts.CallbackID != "" && !opts.IgnoreProxy && m.host != nil {
		request := map[string]any{
			"host_callback_id": opts.CallbackID,
			"method":           opts.Method,
			"url":              opts.URL,
			"headers":          opts.Headers,
		}
		if len(opts.Body) > 0 {
			request["body"] = opts.Body
		}
		raw, err := m.host.Call("host.http.do", request)
		if err != nil {
			clean := abi.RedactSecret(err.Error(), opts.RedactSecret)
			m.RecordError(clean)
			return HTTPResult{Transport: "host_bridge"}, fmt.Errorf("%s", clean)
		}
		var response struct {
			StatusCode int    `json:"status_code"`
			LegacyCode int    `json:"StatusCode"`
			Body       []byte `json:"body"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return HTTPResult{Transport: "host_bridge"}, err
		}
		status := response.StatusCode
		if status == 0 {
			status = response.LegacyCode
		}
		return HTTPResult{
			StatusCode: status,
			Body:       response.Body,
			Transport:  "host_bridge",
		}, nil
	}

	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if opts.Timeout > 0 {
		var timeoutCancel context.CancelFunc
		reqCtx, timeoutCancel = context.WithTimeout(reqCtx, opts.Timeout)
		defer timeoutCancel()
	}

	tracedCtx, collector := newTraceContext(reqCtx)
	var bodyReader io.Reader
	if len(opts.Body) > 0 {
		bodyReader = bytes.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(tracedCtx, opts.Method, opts.URL, bodyReader)
	if err != nil {
		return HTTPResult{Transport: "direct"}, err
	}
	for name, values := range opts.Headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", m.userAgent)
	}

	var lost atomic.Bool
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if opts.CallbackID != "" && m.schema.SupportsContextDone() {
		go m.WatchDownstream(opts.CallbackID, stopWatch, cancel, &lost)
	}

	var tr *http.Transport
	var cleanupTransport *http.Transport
	switch {
	case opts.ForceFreshConn:
		tr = m.BuildDirectTransport(opts.FirstByteBudget, opts.H2PingInterval, opts.IdleConnTimeout, opts.IgnoreProxy)
		cleanupTransport = tr
	case opts.IgnoreProxy && opts.FirstByteBudget > 0:
		tr = m.DirectStreamTransport(opts.FirstByteBudget, opts.H2PingInterval, opts.IdleConnTimeout)
	case opts.IgnoreProxy:
		tr = m.DirectTransport(opts.H2PingInterval, opts.IdleConnTimeout)
	default:
		// Fallback when callbackID is empty and ignoreProxy is false: still use
		// a hardened transport honoring system proxy settings.
		tr = m.BuildDirectTransport(opts.FirstByteBudget, opts.H2PingInterval, opts.IdleConnTimeout, false)
		cleanupTransport = tr
	}
	if cleanupTransport != nil {
		defer cleanupTransport.CloseIdleConnections()
	}

	client := &http.Client{Transport: tr}
	resp, err := client.Do(req)
	if err != nil {
		traceInfo := collector.snapshot(nil)
		if lost.Load() {
			m.downstreamCancels.Add(1)
			return HTTPResult{StatusCode: StatusClientGone, Trace: traceInfo, Transport: "direct"}, ErrDownstreamGone
		}
		if IsHeaderTimeout(err) {
			m.recordFirstByteTimeout(traceInfo)
			fbErr := FirstByteTimeoutError(opts.FirstByteBudget)
			m.RecordError(fbErr.Error())
			return HTTPResult{Trace: traceInfo, Transport: "direct"}, fbErr
		}
		clean := abi.RedactSecret(err.Error(), opts.RedactSecret)
		m.RecordError(clean)
		return HTTPResult{Trace: traceInfo, Transport: "direct"}, fmt.Errorf("direct upstream request: %s", clean)
	}
	defer func() { _ = resp.Body.Close() }()

	payload, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	traceInfo := collector.snapshot(resp)
	if readErr != nil {
		if lost.Load() {
			m.downstreamCancels.Add(1)
			return HTTPResult{StatusCode: StatusClientGone, Trace: traceInfo, Transport: "direct"}, ErrDownstreamGone
		}
		clean := abi.RedactSecret(readErr.Error(), opts.RedactSecret)
		m.RecordError(clean)
		return HTTPResult{StatusCode: resp.StatusCode, Headers: resp.Header, Trace: traceInfo, Transport: "direct"}, fmt.Errorf("%s", clean)
	}
	return HTTPResult{
		StatusCode: resp.StatusCode,
		Body:       payload,
		Headers:    resp.Header,
		Trace:      traceInfo,
		Transport:  "direct",
	}, nil
}

func (m *Manager) recordFirstByteTimeout(trace TraceInfo) {
	m.firstByteTimeouts.Add(1)
	if trace.ReusedConn != nil && *trace.ReusedConn {
		m.reusedConnTimeouts.Add(1)
	} else {
		m.freshConnTimeouts.Add(1)
	}
}

// FirstByteTimeoutError builds a clear operator-facing first-byte timeout error
// wrapping ErrFirstByteTimeout.
func FirstByteTimeoutError(budget time.Duration) error {
	return fmt.Errorf("%w after %ds without response headers", ErrFirstByteTimeout, int(budget/time.Second))
}

// IsHeaderTimeout recognizes Go's net/http and http2 ResponseHeaderTimeout error.
func IsHeaderTimeout(err error) bool {
	return err != nil && strings.Contains(err.Error(), "timeout awaiting response headers")
}

// StreamIdleTimeoutError formats the error reported when a stream stays silent
// past stream-idle-seconds without emitting model output.
func StreamIdleTimeoutError(idle int) error {
	return fmt.Errorf("upstream timed out after %ds without model output", idle)
}

// StreamStopCause maps a local idle-timer body close back into a timeout error.
func StreamStopCause(idle int, idleFired bool, readErr error) (cause error, idleCut bool) {
	if idleFired {
		return StreamIdleTimeoutError(idle), true
	}
	return readErr, false
}

// UpstreamStatusOK reports whether an HTTP status code is 2xx or 3xx.
func UpstreamStatusOK(status int) bool {
	return status >= 200 && status < 400
}
