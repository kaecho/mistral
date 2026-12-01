package main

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
	"sync"
	"sync/atomic"
	"time"
)

// directHeaderTimeout bounds how long a direct request may wait for response
// headers. Mistral's gateway only gives up on a stuck backend after 15 minutes
// and answers 504, which is far longer than any client waits, so the plugin
// fails on its own budget instead of holding the caller for the gateway's.
//
// It is deliberately generous. Headers only arrive once the model starts
// producing output, so this is the budget for the first token, not for a
// round-trip: at the high effort settings a long prompt legitimately says
// nothing for minutes. The upstream Vibe client waits 720s for the same thing.
// A value far below that aborts healthy requests, and each abort costs the
// whole generation.
//
// This budget is deliberately independent of stream-idle-seconds: that cutoff
// governs the silence *between* frames once a stream is open, while the first
// token of a max-effort turn is a known long wait (5% of the observed traffic
// needs more than a minute, and 120s was tried here and reverted for cutting
// healthy requests).
//
// 300s is where the observed traffic separates: every first token that arrived
// did so within 232s, and every attempt still silent at 464s never produced a
// byte at all. Waiting longer than this only holds a request whose caller has
// already given up — a five-minute budget was burning ten minutes per stalled
// turn across the retry.
const directHeaderTimeout = 300 * time.Second

// errFirstByteTimeout marks an attempt that produced no response header within
// directHeaderTimeout. It is distinct from a transport failure because the
// whole first-token budget is already gone: retrying cannot fit inside any
// caller's patience, and a failover would spend the same budget again.
var errFirstByteTimeout = errors.New("upstream first byte timeout")

// statusClientGone is the non-standard 499 the plugin records when the
// downstream reader disappeared before the response could be delivered. It is
// never sent on the wire; it keeps a client disconnect from being logged as an
// upstream failure.
const statusClientGone = 499

// streamIdleTimeoutError is the failure of a stream that stayed silent past the
// operator's cutoff. It says "timed out" for the same reason a real timeout
// does: that is what classifies the failure as retryable one hop up. Naming the
// cutoff lets the operator tell a too-tight setting from a dead upstream.
func streamIdleTimeoutError(idle int) error {
	return fmt.Errorf("upstream timed out after %ds without model output", idle)
}

// streamStopCause names the reason a direct stream ended early. The cutoff
// closes the response body under the pending read, so that read reports the
// transport's own wording for a local close ("http2: response body closed" on
// an HTTP/2 upstream) — which blamed the wire for our own decision and reached
// the client as a non-retryable transport failure. A close we caused is a
// timeout and has to be reported as one.
func streamStopCause(idle int, idleFired bool, readErr error) (cause error, idleCut bool) {
	if idleFired {
		return streamIdleTimeoutError(idle), true
	}
	return readErr, false
}

// downstreamGoneMessage replaces the host's stream-registry wording ("stream N
// is not open") when a frame cannot be delivered. The reader is gone, which is
// neither an upstream failure nor something the credential should pay for.
const downstreamGoneMessage = "downstream stream closed before the response was delivered"

var (
	directTransportOnce sync.Once
	directTransportPool *http.Transport

	directStreamTransportOnce sync.Once
	directStreamTransportPool *http.Transport
)

// directTransport bypasses every proxy, including the process environment.
// ignore-proxy exists so this provider can opt out of the CPA global proxy,
// which the host callbacks would otherwise apply to every upstream request.
// One shared transport keeps upstream connections reusable across requests.
func directTransport() *http.Transport {
	directTransportOnce.Do(func() {
		if transport, ok := http.DefaultTransport.(*http.Transport); ok && transport != nil {
			clone := transport.Clone()
			clone.Proxy = nil
			directTransportPool = clone
			return
		}
		directTransportPool = &http.Transport{Proxy: nil}
	})
	return directTransportPool
}

// directStreamTransport is the streaming variant: it keeps the direct dialing
// but bounds the wait for response headers. The body itself is never subject to
// this timeout, so long generations still stream to completion.
func directStreamTransport() *http.Transport {
	directStreamTransportOnce.Do(func() {
		clone := directTransport().Clone()
		clone.ResponseHeaderTimeout = directHeaderTimeout
		directStreamTransportPool = clone
	})
	return directStreamTransportPool
}

// directContextPoll is how often an in-flight direct request asks the host
// whether anybody still wants the answer. The call is local and cheap; two
// seconds is short enough that a cancelled turn stops burning an upstream
// connection almost immediately.
var directContextPoll = 2 * time.Second

// directStreamOpen dials Mistral directly and returns once response headers
// arrive; the caller reads the body.
//
// The wait is cancellable. A first token legitimately takes minutes at high
// effort, so the header budget is 300s, but the caller often gives up long
// before that: the host cancels the request context when the downstream
// disconnects or abandons an attempt, and without a watcher the plugin would
// sit on a dead upstream until the budget ran out and then report a timeout
// nobody read. watchDownstream turns that into an immediate 499.
func directStreamOpen(callbackID, url string, headers map[string][]string, body []byte) (*http.Response, error) {
	ctx, cancel := context.WithCancel(context.Background())
	// The context outlives this function: it governs the response body, and
	// cancelling it once headers arrive would abort the generation the caller
	// is about to read. Ownership passes to the body wrapper on success.
	handedOff := false
	defer func() {
		if !handedOff {
			cancel()
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	if request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", "kaecho-mistral/"+pluginVersion)
	}
	var lost atomic.Bool
	stop := make(chan struct{})
	defer close(stop)
	if callbackID != "" && hostSupportsContextDone() {
		go watchDownstream(callbackID, stop, cancel, &lost)
	}
	// Keep the connection open for streaming; only the wait for response
	// headers is bounded, the idle cutoff is enforced by pumpDirectStream.
	client := &http.Client{Transport: directStreamTransport()}
	response, err := client.Do(request)
	if err != nil {
		if lost.Load() {
			return nil, errDownstreamGone
		}
		if isHeaderTimeout(err) {
			return nil, firstByteTimeoutError()
		}
		return nil, fmt.Errorf("direct upstream request: %w", err)
	}
	response.Body = &requestContextBody{ReadCloser: response.Body, cancel: cancel}
	handedOff = true
	return response, nil
}

// requestContextBody owns the request context of a streamed response. The body
// must stay readable for as long as the generation runs, so the cancel function
// fires when the reader closes the body, not when the headers arrive: Go's
// transport tears the body down as soon as the request context is cancelled,
// and an early cancel made every successful stream fail on its first read with
// "context canceled".
type requestContextBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *requestContextBody) Close() error {
	err := b.ReadCloser.Close()
	if b.cancel != nil {
		b.cancel()
	}
	return err
}

// watchDownstream cancels an attempt whose caller is gone. The host reports
// the request context on every poll; an unsupported method (older host) or a
// malformed answer stops the watcher instead of cancelling healthy requests.
func watchDownstream(callbackID string, stop <-chan struct{}, cancel context.CancelFunc, lost *atomic.Bool) {
	ticker := time.NewTicker(directContextPoll)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		done, err := hostContextDone(callbackID)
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

// hostContextDone asks the host whether the request that produced the callback
// id is still wanted. It is a variable so tests can drive the watcher without a
// host; a host that does not know the method answers with an error, and the
// watcher treats that as "no cancellation signal" rather than cancelling.
var hostContextDone = func(callbackID string) (bool, error) {
	raw, err := callHost("host.context.done", map[string]any{"host_callback_id": callbackID})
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

// firstByteTimeoutError names our own budget instead of quoting the transport.
// Go words the deadline "timeout awaiting response headers" behind an
// "http2:" or "net/http:" prefix; operators read that as an HTTP/2 fault and
// the wording hid the fact that this is a deliberate cutoff.
func firstByteTimeoutError() error {
	return fmt.Errorf("%w after %s without response headers", errFirstByteTimeout, directHeaderTimeout)
}

// isHeaderTimeout recognises the transport's response-header deadline. Go
// words it "timeout awaiting response headers" on both HTTP/1.1 and HTTP/2;
// matching the phrase keeps TLS handshake timeouts (also net timeouts) from
// being reported as a first-byte stall.
func isHeaderTimeout(err error) bool {
	return err != nil && strings.Contains(err.Error(), "timeout awaiting response headers")
}

// errDownstreamGone marks an attempt cancelled because the host closed the
// request; nobody is reading the answer, so it must not be retried or charged
// to the credential.
var errDownstreamGone = errors.New(downstreamGoneMessage)

// pumpDirectStream forwards a direct upstream SSE body to the host stream and
// records the same request log entry the host path produces.
func pumpDirectStream(streamID string, resp *http.Response, started time.Time, entry requestLog, idle int) {
	defer func() {
		_ = resp.Body.Close()
		_, _ = callHost("host.stream.close", map[string]any{"stream_id": streamID})
	}()
	var idleFired atomic.Bool
	var idleTimer *time.Timer
	if idle > 0 {
		idleTimer = time.AfterFunc(time.Duration(idle)*time.Second, func() {
			idleFired.Store(true)
			_ = resp.Body.Close()
		})
		defer idleTimer.Stop()
	}
	resetIdle := func() {
		if idleTimer != nil {
			idleTimer.Reset(time.Duration(idle) * time.Second)
		}
	}
	// The plugin RPC caller only starts reading host stream emissions after
	// streamUpstream returns, so give the caller a moment before the first emit.
	time.Sleep(50 * time.Millisecond)
	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	buf := make([]byte, 32*1024)
	var pending []byte
	produced := false
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			// Only model output resets the idle limit. Mistral generates a tool
			// call whole and sends it at the end, so the bytes before it are
			// keep-alive comments that say nothing about whether the stream is
			// alive; counting them let a stalled stream hide behind heartbeats.
			// Until output starts, the wait is governed by the response-header
			// timeout, which is the right limit for a long first token.
			if produced {
				resetIdle()
			}
			pending = append(pending, buf[:n]...)
			if len(pending) > maxPendingSSEBytes {
				errNoFrame := fmt.Errorf("upstream sent no SSE frame separator within %d bytes", maxPendingSSEBytes)
				entry.Status = http.StatusBadGateway
				entry.Error = errNoFrame.Error()
				entry.DurationMs = time.Since(started).Milliseconds()
				appendRequestLog(entry)
				failStream(streamID, errNoFrame)
				return
			}
			frames, rest := splitSSE(pending)
			pending = rest
			for _, frame := range frames {
				if entry.TTFBMs == 0 {
					entry.TTFBMs = time.Since(started).Milliseconds()
				}
				captureFrameUsage(&entry, frame)
				if !produced && frameCarriesOutput(frame) {
					produced = true
					resetIdle()
				}
				if emitErr := emitFrame(streamID, frame); emitErr != nil {
					entry.Status = statusClientGone
					entry.Error = downstreamGoneMessage
					entry.DurationMs = time.Since(started).Milliseconds()
					appendRequestLog(entry)
					// The client is gone or the host stream is broken; emitting
					// the failure event would only fail again.
					return
				}
			}
		}
		if err == nil {
			continue
		}
		if len(bytes.TrimSpace(pending)) > 0 {
			captureFrameUsage(&entry, pending)
			_ = emitFrame(streamID, pending)
		}
		entry.DurationMs = time.Since(started).Milliseconds()
		if entry.TTFBMs == 0 {
			entry.TTFBMs = entry.DurationMs
		}
		if err == io.EOF {
			entry.Status = http.StatusOK
			entry.applyUsage(usageInfo{Prompt: entry.PromptTokens, Completion: entry.CompletionTokens, Cached: entry.CachedTokens}, entry.DurationMs)
			appendRequestLog(entry)
			return
		}
		cause, idleCut := streamStopCause(idle, idleFired.Load(), err)
		if idleCut {
			entry.Status = http.StatusGatewayTimeout
			entry.Error = cause.Error()
			appendRequestLog(entry)
			failStream(streamID, cause)
			return
		}
		entry.Status = http.StatusBadGateway
		entry.Error = cause.Error()
		appendRequestLog(entry)
		// A connection that dropped mid-stream is the upstream's failure, not
		// the credential's, so it does not cool the key; but the client still
		// has to be told the stream is over instead of waiting forever.
		failStream(streamID, cause)
		return
	}
}

// frameCarriesOutput reports whether an SSE frame holds model output rather
// than a preamble. The first frames usually carry only the assistant role and
// empty content, and Mistral's heartbeats are comment lines; neither means the
// model has started answering. This mirrors the upstream Vibe client's
// _carries_model_output check.
func frameCarriesOutput(frame []byte) bool {
	data := bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(frame), []byte("data:")))
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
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
		if text, _ := delta["content"].(string); text != "" {
			return true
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

// directStreamError reads a small error body from a rejected direct stream.
func directStreamError(resp *http.Response) error {
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 800))
	_ = resp.Body.Close()
	text := truncateText(string(message), 800)
	if text == "" {
		text = fmt.Sprintf("upstream status %d", resp.StatusCode)
	}
	return fmt.Errorf("%s", text)
}
