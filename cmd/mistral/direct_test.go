package main

import (
	"errors"
	"strings"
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
// legitimately says nothing for minutes before its first byte, so the budget has
// to clear the healthy tail (232s in the observed traffic) and stay below the
// point where waiting is pure waste (a 600s budget held a dead request for ten
// minutes across the retry).
func TestDirectHeaderTimeoutFitsTheObservedTail(t *testing.T) {
	if directHeaderTimeout < 240*time.Second {
		t.Fatalf("directHeaderTimeout = %s, below the longest healthy first token", directHeaderTimeout)
	}
	if directHeaderTimeout > 600*time.Second {
		t.Fatalf("directHeaderTimeout = %s, past the point where every attempt was already dead", directHeaderTimeout)
	}
}
