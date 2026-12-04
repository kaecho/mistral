package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// errTransportClose is the exact wording Go's HTTP/2 transport produces when the
// response body is closed locally: transportResponseBody.Close breaks the read
// pipe with errClosedResponseBody ("http2: response body closed"). The idle
// watchdog closes the body, so that is what a stalled read reports — not an
// upstream failure.
var errTransportClose = errors.New("http2: response body closed")

// The cutoff closes the body under the pending read. Reporting that read's error
// verbatim sent "http2: response body closed" to the client, where it read as an
// unwitnessed transport fault and was classified as non-retryable. A close we
// caused is a timeout and has to be named as one.
func TestStreamStopCauseNamesIdleCut(t *testing.T) {
	cause, idleCut := streamStopCause(60, true, errTransportClose)
	if !idleCut {
		t.Fatal("a fired cutoff must be recorded as the cause")
	}
	if !strings.Contains(cause.Error(), "timed out") {
		t.Fatalf("cause = %q, want a timeout", cause)
	}
	if !strings.Contains(cause.Error(), "60") {
		t.Fatalf("cause = %q, want the configured cutoff", cause)
	}
	if strings.Contains(cause.Error(), "response body closed") {
		t.Fatalf("cause leaked the transport wording: %q", cause)
	}
	if errors.Is(cause, errTransportClose) {
		t.Fatal("the transport error must not be wrapped into the recorded cause")
	}
}

// A read that failed on its own keeps its own error: the plugin did not cause it
// and the wording is the only clue the operator gets.
func TestStreamStopCauseKeepsUpstreamFailure(t *testing.T) {
	cause, idleCut := streamStopCause(60, false, errTransportClose)
	if idleCut {
		t.Fatal("no cutoff fired, so this is not an idle failure")
	}
	if cause != errTransportClose {
		t.Fatalf("cause = %v, want the original read error", cause)
	}
}

// The client is told why the stream ended, so the same rule applies to the SSE
// error frame: it must not hand a downstream client the transport's wording.
func TestIdleCutReachesTheClientAsTimeout(t *testing.T) {
	frames := failedStreamFrames(streamIdleTimeoutError(60))
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want an error event and [DONE]", len(frames))
	}
	event := string(frames[0])
	if !strings.Contains(event, "timed out") {
		t.Fatalf("error frame = %q, want a timeout", event)
	}
	if strings.Contains(event, "response body closed") {
		t.Fatalf("error frame leaked the transport wording: %q", event)
	}
	if !strings.Contains(string(frames[1]), "[DONE]") {
		t.Fatalf("last frame = %q, want [DONE]", frames[1])
	}
}

// A frame the host refuses to deliver means the reader is gone; the recorded
// failure must not repeat the host's stream-registry wording ("stream N is not
// open") as if upstream had produced it.
func TestDownstreamGoneMessageIsNotHostWording(t *testing.T) {
	if strings.Contains(downstreamGoneMessage, "is not open") {
		t.Fatalf("host wording leaked into the log: %q", downstreamGoneMessage)
	}
	if !strings.Contains(downstreamGoneMessage, "closed") {
		t.Fatalf("message must say the stream closed: %q", downstreamGoneMessage)
	}
}

// The first-token budget is not the inter-token cutoff. A max-effort turn
// legitimately says nothing for minutes before its first byte, so the default
// has to clear the healthy tail (232s in the observed traffic) and stay below
// the point where waiting is pure waste (a 600s budget held a dead request for
// ten minutes across the retry). Operators can lower it with
// first-byte-seconds; the default is what protects healthy turns.
func TestDefaultFirstByteBudgetFitsTheObservedTail(t *testing.T) {
	budget := time.Duration(defaultSettings().FirstByteSeconds) * time.Second
	if budget < 240*time.Second {
		t.Fatalf("default first-byte budget = %s, below the longest healthy first token", budget)
	}
	if budget > 600*time.Second {
		t.Fatalf("default first-byte budget = %s, past the point where every attempt was already dead", budget)
	}
}

func TestIsHeaderTimeout(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{errors.New("http2: timeout awaiting response headers"), true},
		{errors.New("net/http: timeout awaiting response headers"), true},
		{errors.New("Post \"https://api.mistral.ai/...\": http2: timeout awaiting response headers"), true},
		{errors.New("context canceled"), false},
		{errors.New("dial tcp: i/o timeout"), false},
		{nil, false},
	}
	for _, item := range cases {
		if got := isHeaderTimeout(item.err); got != item.want {
			t.Fatalf("isHeaderTimeout(%v) = %t, want %t", item.err, got, item.want)
		}
	}
}

// A first-byte timeout must read as a stall, not as a transport failure with
// Go's HTTP/2 wording: that string sent earlier investigations after the wrong
// bug and says nothing an operator can act on.
func TestFirstByteTimeoutErrorWording(t *testing.T) {
	err := firstByteTimeoutError(60 * time.Second)
	if !errors.Is(err, errFirstByteTimeout) {
		t.Fatalf("error = %v, want errFirstByteTimeout", err)
	}
	if strings.Contains(err.Error(), "http2") || strings.Contains(err.Error(), "net/http") {
		t.Fatalf("error leaks the transport wording: %v", err)
	}
	if !strings.Contains(err.Error(), "without response headers") {
		t.Fatalf("error does not name the stall: %v", err)
	}
	if !strings.Contains(err.Error(), "after 60s") {
		t.Fatalf("error does not name the configured budget: %v", err)
	}
}

// The budget has to reach the transport per request, not stay pinned to the
// compile-time default: a 60s setting that still waits 300s is the bug the
// setting exists to prevent.
func TestFirstByteBudgetIsConfigurable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Never send headers; the client has to enforce its own budget.
		time.Sleep(2 * time.Second)
	}))
	defer server.Close()

	started := time.Now()
	_, err := directStreamOpen("", server.URL, nil, []byte(`{}`), time.Second)
	if !errors.Is(err, errFirstByteTimeout) {
		t.Fatalf("error = %v, want errFirstByteTimeout", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("first-byte cutoff took %s, want about 1s", elapsed)
	}
}

func TestWatchDownstreamCancelsOnHostDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lost atomic.Bool
	stop := make(chan struct{})
	defer close(stop)
	go watchDownstreamWith("cb", stop, cancel, &lost, 5*time.Millisecond, func(string) (bool, error) { return true, nil })

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not cancel the request")
	}
	if !lost.Load() {
		t.Fatal("watcher cancelled without marking the loss")
	}
}

// An older host answers the context call with an error. Cancelling then would
// abort every healthy stream, so the watcher has to stand down.
func TestWatchDownstreamStandsDownWithoutHostSupport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lost atomic.Bool
	stop := make(chan struct{})
	defer close(stop)
	go watchDownstreamWith("cb", stop, cancel, &lost, 5*time.Millisecond, func(string) (bool, error) {
		return false, errors.New("unsupported host callback")
	})

	select {
	case <-ctx.Done():
		t.Fatal("watcher cancelled a healthy request")
	case <-time.After(200 * time.Millisecond):
	}
	if lost.Load() {
		t.Fatal("watcher marked a healthy request lost")
	}
}

// Headers arriving must not end the request: the response body is read later
// by pumpDirectStream, and cancelling the request context when
// directStreamOpen returns made every stream fail on its first read with
// "context canceled" (status 502 in the request log).
func TestDirectStreamOpenKeepsBodyReadable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("data: first\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	response, err := directStreamOpen("", server.URL, nil, []byte(`{}`), 10*time.Second)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !strings.Contains(string(body), "data: first") {
		t.Fatalf("body = %q", body)
	}
}
