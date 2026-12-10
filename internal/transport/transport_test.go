package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/config"
	"github.com/kaecho/mistral/internal/telemetry"
)

func TestBuildDirectTransportConfiguresHTTP2PingsAndCounters(t *testing.T) {
	t.Parallel()
	mgr := NewManager(Options{Version: "0.8.0"})
	defer mgr.Shutdown()

	tr := mgr.DirectStreamTransport(60*time.Second, 15, 45)
	if tr.Proxy != nil {
		t.Fatal("direct transport must bypass proxy")
	}
	if tr.ResponseHeaderTimeout != 60*time.Second {
		t.Fatalf("ResponseHeaderTimeout = %v", tr.ResponseHeaderTimeout)
	}
	if tr.IdleConnTimeout != 45*time.Second {
		t.Fatalf("IdleConnTimeout = %v", tr.IdleConnTimeout)
	}
	if tr.HTTP2 == nil {
		t.Fatal("HTTP2 config must be populated")
	}
	if tr.HTTP2.SendPingTimeout != 15*time.Second || tr.HTTP2.PingTimeout != 10*time.Second || tr.HTTP2.WriteByteTimeout != 30*time.Second {
		t.Fatalf("HTTP2 timeouts = %#v", tr.HTTP2)
	}
	tr.HTTP2.CountError("read_idle_timeout")
	tr.HTTP2.CountError("frame_error")

	diag := mgr.Diagnostics(config.DefaultSettings())
	if diag.Counters.H2Errors != 2 || diag.Counters.H2PingFailures != 1 {
		t.Fatalf("H2 counters = %#v", diag.Counters)
	}

	mgr.RecordFirstByteRetry()
	mgr.RecordFirstByteRetry()
	mgr.RecordUpstreamRetry()
	mgr.ResetPools()
	diag2 := mgr.Diagnostics(config.DefaultSettings())
	if diag2.Counters.PoolResets != 1 || diag2.LastPoolResetAt == "" {
		t.Fatalf("pool reset diagnostics = %#v", diag2)
	}
	if diag2.Counters.FirstByteRetries != 2 || diag2.Counters.UpstreamRetries != 1 {
		t.Fatalf("retry counters = %#v, want first_byte_retries=2 upstream_retries=1", diag2.Counters)
	}
}

func TestDoDirectCapturesTraceFirstByteTimeoutAndDownstreamCancel(t *testing.T) {
	t.Parallel()

	// 1. Happy path with httptrace + upstream request ID.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Kong-Request-Id", "kong-req-42")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var schema abi.SchemaTracker
	schema.SetHostVersion(11)
	mgr := NewManager(Options{Schema: &schema, Version: "0.8.0"})
	defer mgr.Shutdown()

	res, err := mgr.Do(context.Background(), DoOptions{
		IgnoreProxy:     true,
		Method:          http.MethodPost,
		URL:             srv.URL,
		Body:            []byte(`{}`),
		FirstByteBudget: 5 * time.Second,
		H2PingInterval:  15,
		IdleConnTimeout: 45,
	})
	if err != nil {
		t.Fatalf("Do failed: %v", err)
	}
	if res.StatusCode != 200 || res.Trace.UpstreamRequestID != "kong-req-42" || res.Trace.RemoteAddr == "" || res.Trace.ReusedConn == nil {
		t.Fatalf("unexpected result/trace: %#v", res)
	}

	// 2. Non-stream direct path enforces FirstByteBudget.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	_, fbErr := mgr.Do(context.Background(), DoOptions{
		IgnoreProxy:     true,
		Method:          http.MethodPost,
		URL:             slowSrv.URL,
		Body:            []byte(`{}`),
		FirstByteBudget: 150 * time.Millisecond,
		H2PingInterval:  15,
		IdleConnTimeout: 45,
	})
	if !errors.Is(fbErr, ErrFirstByteTimeout) {
		t.Fatalf("got %v, want ErrFirstByteTimeout", fbErr)
	}
	diag := mgr.Diagnostics(config.DefaultSettings())
	if diag.Counters.FirstByteTimeouts != 1 || diag.Counters.FreshConnTimeouts != 1 {
		t.Fatalf("timeout counters = %#v", diag.Counters)
	}

	// 3. Non-stream direct path cancels immediately on watchDownstream.
	var gone atomic.Bool
	mgrCancel := NewManager(Options{
		Schema:       &schema,
		PollInterval: 25 * time.Millisecond,
		ContextPoller: func(string) (bool, error) {
			return gone.Load(), nil
		},
	})
	defer mgrCancel.Shutdown()
	go func() {
		time.Sleep(60 * time.Millisecond)
		gone.Store(true)
	}()
	cancelRes, cancelErr := mgrCancel.Do(context.Background(), DoOptions{
		CallbackID:      "cb-1",
		IgnoreProxy:     true,
		Method:          http.MethodPost,
		URL:             slowSrv.URL,
		Body:            []byte(`{}`),
		FirstByteBudget: 5 * time.Second,
	})
	if !errors.Is(cancelErr, ErrDownstreamGone) || cancelRes.StatusCode != StatusClientGone {
		t.Fatalf("got (%d, %v), want (499, ErrDownstreamGone)", cancelRes.StatusCode, cancelErr)
	}
}

func TestPumpDirectStreamNativeBlocksAndKeepAliveIdleCutoffAndCRLF(t *testing.T) {
	t.Parallel()

	// Part A: Native []any thinking blocks with CRLF framing keep stream alive across idle window.
	nativeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for i := 0; i < 3; i++ {
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"thinking\",\"thinking\":[{\"type\":\"text\",\"text\":\"step-%d\"}]}]}}]}\r\n\r\n", i)
			flusher.Flush()
			time.Sleep(450 * time.Millisecond)
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":[{\"type\":\"text\",\"text\":\"done\"}]}}]}\r\n\r\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\r\n\r\n")
		flusher.Flush()
	}))
	defer nativeSrv.Close()

	var emittedMu sync.Mutex
	var emitted []string
	logged := make(chan telemetry.RequestLog, 1)

	host := abi.HostCallerFunc(func(method string, payload any) (json.RawMessage, error) {
		if method == "host.stream.emit" {
			m := payload.(map[string]any)
			emittedMu.Lock()
			emitted = append(emitted, string(m["payload"].([]byte)))
			emittedMu.Unlock()
		}
		return json.RawMessage(`{}`), nil
	})
	mgr := NewManager(Options{Host: host})
	defer mgr.Shutdown()

	status, _, err := mgr.StreamUpstream(StreamOptions{
		StreamID:        "s-native",
		URL:             nativeSrv.URL,
		Payload:         []byte(`{}`),
		Started:         time.Now(),
		Direct:          true,
		FirstByteBudget: 5 * time.Second,
		StreamIdleSecs:  1, // 1s idle limit; 3 x 450ms = 1.35s total -> succeeds ONLY because native []any blocks reset idle timer!
		OnLog:           func(l telemetry.RequestLog) { logged <- l },
	})
	if err != nil || status != 200 {
		t.Fatalf("StreamUpstream(native) = %d, %v", status, err)
	}
	entry := <-logged
	if entry.Status != 200 {
		t.Fatalf("native stream killed erroneously: status=%d err=%q", entry.Status, entry.Error)
	}
	emittedMu.Lock()
	joined := strings.Join(emitted, "")
	emittedMu.Unlock()
	if !strings.Contains(joined, `"reasoning_content":"step-0"`) {
		t.Fatalf("native thinking frame not rewritten: %s", joined)
	}

	// Part B: Keep-alive comments after output MUST NOT reset idle timer (stream must cut off with 504).
	keepAliveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		flusher.Flush()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = fmt.Fprint(w, ": keep-alive\n\n")
				flusher.Flush()
			}
		}
	}))
	defer keepAliveSrv.Close()

	loggedKA := make(chan telemetry.RequestLog, 1)
	status, _, err = mgr.StreamUpstream(StreamOptions{
		StreamID:        "s-ka",
		URL:             keepAliveSrv.URL,
		Payload:         []byte(`{}`),
		Started:         time.Now(),
		Direct:          true,
		FirstByteBudget: 5 * time.Second,
		StreamIdleSecs:  1,
		OnLog:           func(l telemetry.RequestLog) { loggedKA <- l },
	})
	if err != nil || status != 200 {
		t.Fatalf("StreamUpstream(keepalive) = %d, %v", status, err)
	}
	select {
	case kaEntry := <-loggedKA:
		if kaEntry.Status != http.StatusGatewayTimeout || !strings.Contains(kaEntry.Error, "timed out after 1s") {
			t.Fatalf("keepalive stream should 504 idle-cutoff, got status=%d err=%q", kaEntry.Status, kaEntry.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("keep-alive comments kept resetting the idle timer!")
	}
}

func TestPumpHostStreamUnified499And504StatusCodes(t *testing.T) {
	t.Parallel()

	// Downstream emit error on host bridge must log 499 + DownstreamGoneMessage (not 502 raw host error).
	readCount := 0
	host := abi.HostCallerFunc(func(method string, payload any) (json.RawMessage, error) {
		switch method {
		case "host.http.do_stream":
			return json.RawMessage(`{"status_code":200,"stream_id":"up-1"}`), nil
		case "host.http.stream_read":
			readCount++
			if readCount == 1 {
				raw, _ := json.Marshal(map[string]any{
					"payload": []byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\r\n\r\n"),
					"done":    false,
				})
				return raw, nil
			}
			return json.RawMessage(`{"done":true}`), nil
		case "host.stream.emit":
			return nil, errors.New("stream 7 is not open")
		default:
			return json.RawMessage(`{}`), nil
		}
	})

	mgr := NewManager(Options{Host: host})
	defer mgr.Shutdown()

	logged := make(chan telemetry.RequestLog, 1)
	status, _, err := mgr.StreamUpstream(StreamOptions{
		CallbackID: "cb-1",
		StreamID:   "down-1",
		URL:        "https://api.mistral.ai/openai/v1/chat/completions",
		Payload:    []byte(`{}`),
		Started:    time.Now(),
		Direct:     false,
		OnLog:      func(l telemetry.RequestLog) { logged <- l },
	})
	if err != nil || status != 200 {
		t.Fatalf("StreamUpstream(host) = %d, %v", status, err)
	}
	entry := <-logged
	if entry.Status != StatusClientGone || entry.Error != DownstreamGoneMessage {
		t.Fatalf("host stream downstream close logged status=%d err=%q, want 499 + clean message", entry.Status, entry.Error)
	}
}
