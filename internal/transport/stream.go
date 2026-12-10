package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/protocol"
	"github.com/kaecho/mistral/internal/telemetry"
)

// StreamOptions configures opening and pumping one streaming upstream completion.
type StreamOptions struct {
	CallbackID      string
	StreamID        string
	URL             string
	Headers         map[string][]string
	Payload         []byte
	Started         time.Time
	Entry           telemetry.RequestLog
	Direct          bool
	FirstByteBudget time.Duration
	StreamIdleSecs  int
	H2PingInterval  int
	IdleConnTimeout int
	ForceFreshConn  bool
	RedactSecret    string
	OnLog           func(telemetry.RequestLog)
}

// DirectOpenOptions configures OpenDirectStream.
type DirectOpenOptions struct {
	CallbackID      string
	URL             string
	Headers         map[string][]string
	Body            []byte
	FirstByteBudget time.Duration
	H2PingInterval  int
	IdleConnTimeout int
	ForceFreshConn  bool
	RedactSecret    string
}

type requestContextBody struct {
	io.ReadCloser
	cancel    context.CancelFunc
	onCleanup func()
}

func (b *requestContextBody) Close() error {
	err := b.ReadCloser.Close()
	if b.cancel != nil {
		b.cancel()
	}
	if b.onCleanup != nil {
		b.onCleanup()
	}
	return err
}

// OpenDirectStream dials Mistral directly with Go 1.26 HTTP/2 PING health
// checks, httptrace capture, and downstream cancellation watching.
func (m *Manager) OpenDirectStream(opts DirectOpenOptions) (*http.Response, TraceInfo, error) {
	ctx, cancel := context.WithCancel(context.Background())
	handedOff := false
	defer func() {
		if !handedOff {
			cancel()
		}
	}()

	tracedCtx, collector := newTraceContext(ctx)
	request, err := http.NewRequestWithContext(tracedCtx, http.MethodPost, opts.URL, bytes.NewReader(opts.Body))
	if err != nil {
		return nil, TraceInfo{}, err
	}
	for name, values := range opts.Headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	if request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", m.userAgent)
	}

	var lost atomic.Bool
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if opts.CallbackID != "" && m.schema.SupportsContextDone() {
		go m.WatchDownstream(opts.CallbackID, stopWatch, cancel, &lost)
	}

	var tr *http.Transport
	var cleanupFn func()
	if opts.ForceFreshConn {
		freshTr := m.BuildDirectTransport(opts.FirstByteBudget, opts.H2PingInterval, opts.IdleConnTimeout, true)
		tr = freshTr
		cleanupFn = freshTr.CloseIdleConnections
	} else {
		tr = m.DirectStreamTransport(opts.FirstByteBudget, opts.H2PingInterval, opts.IdleConnTimeout)
	}

	client := &http.Client{Transport: tr}
	response, err := client.Do(request)
	if err != nil {
		if cleanupFn != nil {
			cleanupFn()
		}
		traceInfo := collector.snapshot(nil)
		if lost.Load() {
			m.downstreamCancels.Add(1)
			return nil, traceInfo, ErrDownstreamGone
		}
		if IsHeaderTimeout(err) {
			m.recordFirstByteTimeout(traceInfo)
			fbErr := FirstByteTimeoutError(opts.FirstByteBudget)
			m.RecordError(fbErr.Error())
			return nil, traceInfo, fbErr
		}
		clean := abi.RedactSecret(err.Error(), opts.RedactSecret)
		m.RecordError(clean)
		return nil, traceInfo, fmt.Errorf("direct upstream request: %s", clean)
	}

	traceInfo := collector.snapshot(response)
	response.Body = &requestContextBody{
		ReadCloser: response.Body,
		cancel:     cancel,
		onCleanup:  cleanupFn,
	}
	handedOff = true
	return response, traceInfo, nil
}

// ApplyTrace copies httptrace fields onto a RequestLog entry.
func ApplyTrace(entry *telemetry.RequestLog, trace TraceInfo) {
	if entry == nil {
		return
	}
	if trace.Protocol != "" {
		entry.Protocol = trace.Protocol
	}
	if trace.ReusedConn != nil {
		v := *trace.ReusedConn
		entry.ReusedConn = &v
	}
	if trace.ConnIdleMs > 0 {
		entry.ConnIdleMs = trace.ConnIdleMs
	}
	if trace.DialMs > 0 {
		entry.DialMs = trace.DialMs
	}
	if trace.WroteRequestMs > 0 {
		entry.WroteRequestMs = trace.WroteRequestMs
	}
	if trace.RemoteAddr != "" {
		entry.RemoteAddr = trace.RemoteAddr
	}
	if trace.UpstreamRequestID != "" {
		entry.UpstreamRequestID = trace.UpstreamRequestID
	}
}

// StreamUpstream opens either a direct or host-bridge SSE stream and spawns
// the background pump goroutine on 2xx responses.
func (m *Manager) StreamUpstream(opts StreamOptions) (int, TraceInfo, error) {
	if opts.Direct {
		resp, traceInfo, errOpen := m.OpenDirectStream(DirectOpenOptions{
			CallbackID:      opts.CallbackID,
			URL:             opts.URL,
			Headers:         opts.Headers,
			Body:            opts.Payload,
			FirstByteBudget: opts.FirstByteBudget,
			H2PingInterval:  opts.H2PingInterval,
			IdleConnTimeout: opts.IdleConnTimeout,
			ForceFreshConn:  opts.ForceFreshConn,
			RedactSecret:    opts.RedactSecret,
		})
		if errOpen != nil {
			if errors.Is(errOpen, ErrDownstreamGone) {
				return StatusClientGone, traceInfo, errOpen
			}
			return 0, traceInfo, errOpen
		}
		if !UpstreamStatusOK(resp.StatusCode) {
			return resp.StatusCode, traceInfo, directStreamError(resp, opts.RedactSecret)
		}
		m.directStreamsOpened.Add(1)
		entry := opts.Entry
		entry.Transport = "direct"
		ApplyTrace(&entry, traceInfo)
		go m.pumpDirectStream(opts.StreamID, resp, opts.Started, entry, opts.StreamIdleSecs, opts.RedactSecret, opts.OnLog)
		return resp.StatusCode, traceInfo, nil
	}

	if m.host == nil {
		return 0, TraceInfo{}, errors.New("host caller not configured for host-bridge streaming")
	}

	operationID := ""
	if opts.StreamIdleSecs > 0 {
		if raw, err := m.host.Call("host.http.operation_open", map[string]any{"host_callback_id": opts.CallbackID}); err == nil {
			var opened map[string]any
			_ = json.Unmarshal(raw, &opened)
			for _, key := range []string{"OperationID", "operation_id"} {
				if value, ok := opened[key].(string); ok && value != "" {
					operationID = value
				}
			}
		}
	}

	request := map[string]any{
		"host_callback_id": opts.CallbackID,
		"method":           http.MethodPost,
		"url":              opts.URL,
		"headers":          opts.Headers,
		"body":             opts.Payload,
	}
	if operationID != "" {
		request["operation_id"] = operationID
	}
	opened, err := m.host.Call("host.http.do_stream", request)
	if err != nil {
		clean := abi.RedactSecret(err.Error(), opts.RedactSecret)
		m.RecordError(clean)
		return 0, TraceInfo{}, fmt.Errorf("%s", clean)
	}
	var openedResp struct {
		StatusCode int    `json:"status_code"`
		LegacyCode int    `json:"StatusCode"`
		StreamID   string `json:"stream_id"`
	}
	if err := json.Unmarshal(opened, &openedResp); err != nil {
		return 0, TraceInfo{}, err
	}
	status := openedResp.StatusCode
	if status == 0 {
		status = openedResp.LegacyCode
	}
	if !UpstreamStatusOK(status) {
		message, _ := m.readHTTPStream(openedResp.StreamID)
		_, _ = m.host.Call("host.http.stream_close", map[string]any{"stream_id": openedResp.StreamID})
		message = abi.TruncateText(abi.RedactSecret(message, opts.RedactSecret), 800)
		if strings.TrimSpace(message) == "" {
			message = fmt.Sprintf("upstream status %d", status)
		}
		return status, TraceInfo{}, fmt.Errorf("%s", message)
	}

	entry := opts.Entry
	entry.Transport = "host_bridge"
	go m.pumpHostStream(openedResp.StreamID, opts.StreamID, opts.Started, entry, opts.CallbackID, operationID, opts.StreamIdleSecs, opts.RedactSecret, opts.OnLog)
	return status, TraceInfo{}, nil
}

// pumpDirectStream forwards a direct upstream SSE stream to the host.
// Only frames carrying actual model output reset the idle watchdog; keep-alive
// comments never mask a wedged stream.
func (m *Manager) pumpDirectStream(streamID string, resp *http.Response, started time.Time, entry telemetry.RequestLog, idle int, secret string, onLog func(telemetry.RequestLog)) {
	defer func() {
		_ = resp.Body.Close()
		if m.host != nil && streamID != "" {
			_, _ = m.host.Call("host.stream.close", map[string]any{"stream_id": streamID})
		}
	}()

	var idleFired atomic.Bool
	var idleTimer *time.Timer
	if idle > 0 {
		idleTimer = time.AfterFunc(time.Duration(idle)*time.Second, func() {
			idleFired.Store(true)
			m.idleCutoffs.Add(1)
			_ = resp.Body.Close()
		})
		defer idleTimer.Stop()
	}
	resetIdle := func() {
		if idleTimer != nil {
			idleTimer.Reset(time.Duration(idle) * time.Second)
		}
	}

	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	buf := make([]byte, 32*1024)
	var pending []byte

	for {
		n, err := reader.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			if len(pending) > protocol.MaxPendingSSEBytes {
				errNoFrame := fmt.Errorf("upstream sent no SSE frame separator within %d bytes", protocol.MaxPendingSSEBytes)
				entry.Status = http.StatusBadGateway
				entry.Error = errNoFrame.Error()
				entry.DurationMs = time.Since(started).Milliseconds()
				recordLog(onLog, entry)
				m.failStream(streamID, errNoFrame)
				return
			}
			frames, rest := protocol.SplitSSE(pending)
			pending = rest
			for _, frame := range frames {
				if entry.TTFBMs == 0 {
					entry.TTFBMs = time.Since(started).Milliseconds()
				}
				captureFrameUsage(&entry, frame)
				rewritten := protocol.RewriteFrame(frame)
				// Reset idle timer strictly on real model output (works for both
				// OpenAI compat strings and native []any thinking/text blocks).
				if protocol.FrameCarriesOutput(rewritten) || protocol.FrameCarriesOutput(frame) {
					resetIdle()
				}
				if emitErr := m.emitRawFrame(streamID, rewritten); emitErr != nil {
					m.downstreamCancels.Add(1)
					entry.Status = StatusClientGone
					entry.Error = DownstreamGoneMessage
					entry.DurationMs = time.Since(started).Milliseconds()
					recordLog(onLog, entry)
					return
				}
			}
		}
		if err == nil {
			continue
		}
		if len(bytes.TrimSpace(pending)) > 0 {
			captureFrameUsage(&entry, pending)
			_ = m.emitRawFrame(streamID, protocol.RewriteFrame(pending))
		}
		entry.DurationMs = time.Since(started).Milliseconds()
		if entry.TTFBMs == 0 {
			entry.TTFBMs = entry.DurationMs
		}
		if err == io.EOF {
			entry.Status = http.StatusOK
			entry.ApplyUsage(protocol.UsageInfo{
				Prompt:     entry.PromptTokens,
				Completion: entry.CompletionTokens,
				Cached:     entry.CachedTokens,
				Reasoning:  entry.ReasoningTokens,
			}, entry.DurationMs)
			recordLog(onLog, entry)
			return
		}
		cause, idleCut := StreamStopCause(idle, idleFired.Load(), err)
		if idleCut {
			entry.Status = http.StatusGatewayTimeout
			entry.Error = cause.Error()
			m.RecordError(entry.Error)
			recordLog(onLog, entry)
			m.failStream(streamID, cause)
			return
		}
		cleanErr := fmt.Errorf("%s", abi.RedactSecret(cause.Error(), secret))
		entry.Status = http.StatusBadGateway
		entry.Error = cleanErr.Error()
		m.RecordError(entry.Error)
		recordLog(onLog, entry)
		m.failStream(streamID, cleanErr)
		return
	}
}

// pumpHostStream mirrors pumpDirectStream semantics over the CPA host bridge:
// unified 499/504 status codes, CRLF+LF framing, and output-only idle resets.
func (m *Manager) pumpHostStream(upstreamID, streamID string, started time.Time, entry telemetry.RequestLog, callbackID, operationID string, idle int, secret string, onLog func(telemetry.RequestLog)) {
	last := time.Now().UnixNano()
	var idleFired atomic.Bool
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if idle > 0 && operationID != "" {
		go m.watchHostIdle(callbackID, operationID, idle, &last, &idleFired, stopWatch)
	}
	defer func() {
		if m.host != nil {
			_, _ = m.host.Call("host.http.stream_close", map[string]any{"stream_id": upstreamID})
			if streamID != "" {
				_, _ = m.host.Call("host.stream.close", map[string]any{"stream_id": streamID})
			}
		}
	}()

	var pending []byte
	for {
		chunk, done, err := m.readHTTPStreamChunk(upstreamID)
		if err != nil {
			entry.DurationMs = time.Since(started).Milliseconds()
			if entry.TTFBMs == 0 {
				entry.TTFBMs = entry.DurationMs
			}
			cause, idleCut := StreamStopCause(idle, idleFired.Load(), err)
			if idleCut {
				entry.Status = http.StatusGatewayTimeout
				entry.Error = cause.Error()
				m.RecordError(entry.Error)
				recordLog(onLog, entry)
				m.failStream(streamID, cause)
				return
			}
			cleanErr := fmt.Errorf("%s", abi.RedactSecret(cause.Error(), secret))
			entry.Status = http.StatusBadGateway
			entry.Error = cleanErr.Error()
			m.RecordError(entry.Error)
			recordLog(onLog, entry)
			m.failStream(streamID, cleanErr)
			return
		}

		pending = append(pending, chunk...)
		if len(pending) > protocol.MaxPendingSSEBytes {
			errNoFrame := fmt.Errorf("upstream sent no SSE frame separator within %d bytes", protocol.MaxPendingSSEBytes)
			entry.Status = http.StatusBadGateway
			entry.Error = errNoFrame.Error()
			entry.DurationMs = time.Since(started).Milliseconds()
			recordLog(onLog, entry)
			m.failStream(streamID, errNoFrame)
			return
		}
		frames, rest := protocol.SplitSSE(pending)
		pending = rest
		for _, frame := range frames {
			if entry.TTFBMs == 0 {
				entry.TTFBMs = time.Since(started).Milliseconds()
			}
			captureFrameUsage(&entry, frame)
			rewritten := protocol.RewriteFrame(frame)
			if protocol.FrameCarriesOutput(rewritten) || protocol.FrameCarriesOutput(frame) {
				atomic.StoreInt64(&last, time.Now().UnixNano())
			}
			if emitErr := m.emitRawFrame(streamID, rewritten); emitErr != nil {
				m.downstreamCancels.Add(1)
				entry.Status = StatusClientGone
				entry.Error = DownstreamGoneMessage
				entry.DurationMs = time.Since(started).Milliseconds()
				recordLog(onLog, entry)
				return
			}
		}
		if done {
			break
		}
	}

	if len(bytes.TrimSpace(pending)) > 0 {
		captureFrameUsage(&entry, pending)
		_ = m.emitRawFrame(streamID, protocol.RewriteFrame(pending))
	}
	entry.Status = http.StatusOK
	entry.DurationMs = time.Since(started).Milliseconds()
	if entry.TTFBMs == 0 {
		entry.TTFBMs = entry.DurationMs
	}
	entry.ApplyUsage(protocol.UsageInfo{
		Prompt:     entry.PromptTokens,
		Completion: entry.CompletionTokens,
		Cached:     entry.CachedTokens,
		Reasoning:  entry.ReasoningTokens,
	}, entry.DurationMs)
	recordLog(onLog, entry)
}

func (m *Manager) watchHostIdle(callbackID, operationID string, idle int, last *int64, idleFired *atomic.Bool, stop <-chan struct{}) {
	WatchHostIdleWith(idle, last, idleFired, stop, time.Second, func() {
		m.idleCutoffs.Add(1)
		if m.host != nil {
			_, _ = m.host.Call("host.http.cancel", map[string]any{
				"host_callback_id": callbackID,
				"operation_id":     operationID,
			})
		}
	})
}

// WatchHostIdleWith runs the host-bridge idle watchdog with injectable tick
// interval and cancel callback for deterministic tests.
func WatchHostIdleWith(idle int, last *int64, idleFired *atomic.Bool, stop <-chan struct{}, tick time.Duration, onCancel func()) {
	if tick <= 0 {
		tick = time.Second
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	limit := time.Duration(idle) * time.Second
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			seen := time.Unix(0, atomic.LoadInt64(last))
			if time.Since(seen) < limit {
				continue
			}
			if idleFired != nil {
				idleFired.Store(true)
			}
			if onCancel != nil {
				onCancel()
			}
			return
		}
	}
}

func (m *Manager) emitRawFrame(streamID string, payload []byte) error {
	if m.host == nil || streamID == "" {
		return nil
	}
	_, err := m.host.Call("host.stream.emit", map[string]any{
		"stream_id": streamID,
		"payload":   payload,
	})
	return err
}

func (m *Manager) failStream(streamID string, cause error) {
	if m.host == nil || streamID == "" {
		return
	}
	for _, frame := range protocol.FailedStreamFrames(cause) {
		_, _ = m.host.Call("host.stream.emit", map[string]any{
			"stream_id": streamID,
			"payload":   frame,
		})
	}
}

func (m *Manager) readHTTPStream(streamID string) (string, error) {
	var buf bytes.Buffer
	for {
		chunk, done, err := m.readHTTPStreamChunk(streamID)
		if err != nil {
			return "", err
		}
		buf.Write(chunk)
		if done {
			return buf.String(), nil
		}
	}
}

func (m *Manager) readHTTPStreamChunk(streamID string) ([]byte, bool, error) {
	raw, err := m.host.Call("host.http.stream_read", map[string]any{"stream_id": streamID})
	if err != nil {
		return nil, false, err
	}
	var resp struct {
		Payload []byte `json:"payload"`
		Error   string `json:"error"`
		Done    bool   `json:"done"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, false, err
	}
	if resp.Error != "" {
		return nil, false, fmt.Errorf("%s", resp.Error)
	}
	return resp.Payload, resp.Done, nil
}

func captureFrameUsage(entry *telemetry.RequestLog, frame []byte) {
	usage, ok := protocol.UsageFromSSEFrame(frame)
	if !ok {
		return
	}
	if usage.Prompt > 0 {
		entry.PromptTokens = usage.Prompt
	}
	if usage.Completion > 0 {
		entry.CompletionTokens = usage.Completion
	}
	if usage.Cached > 0 {
		entry.CachedTokens = usage.Cached
	}
	if usage.Reasoning > 0 {
		entry.ReasoningTokens = usage.Reasoning
	}
}

func directStreamError(resp *http.Response, secret string) error {
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 800))
	_ = resp.Body.Close()
	text := abi.TruncateText(abi.RedactSecret(string(message), secret), 800)
	if text == "" {
		text = fmt.Sprintf("upstream status %d", resp.StatusCode)
	}
	return fmt.Errorf("%s", text)
}

func recordLog(onLog func(telemetry.RequestLog), entry telemetry.RequestLog) {
	if onLog != nil {
		onLog(entry)
	}
}
