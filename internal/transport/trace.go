package transport

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

// TraceInfo holds per-request httptrace and upstream response metadata.
type TraceInfo struct {
	ReusedConn        *bool
	ConnIdleMs        int64
	DialMs            int64
	WroteRequestMs    int64
	RemoteAddr        string
	Protocol          string
	UpstreamRequestID string
}

type traceCollector struct {
	mu          sync.Mutex
	started     time.Time
	dialStart   time.Time
	dialTotal   time.Duration
	reused      *bool
	connIdleMs  int64
	wroteReqMs  int64
	remoteAddr  string
	sawGotConn  bool
	sawWroteReq bool
}

func newTraceContext(ctx context.Context) (context.Context, *traceCollector) {
	c := &traceCollector{started: time.Now()}
	trace := &httptrace.ClientTrace{
		ConnectStart: func(_, _ string) {
			c.mu.Lock()
			c.dialStart = time.Now()
			c.mu.Unlock()
		},
		ConnectDone: func(_, _ string, _ error) {
			c.mu.Lock()
			if !c.dialStart.IsZero() {
				c.dialTotal += time.Since(c.dialStart)
				c.dialStart = time.Time{}
			}
			c.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			c.mu.Lock()
			reused := info.Reused
			c.reused = &reused
			c.sawGotConn = true
			if info.WasIdle {
				c.connIdleMs = info.IdleTime.Milliseconds()
			}
			if info.Conn != nil && info.Conn.RemoteAddr() != nil {
				c.remoteAddr = info.Conn.RemoteAddr().String()
			}
			c.mu.Unlock()
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			c.mu.Lock()
			if !c.sawWroteReq && info.Err == nil {
				c.sawWroteReq = true
				c.wroteReqMs = time.Since(c.started).Milliseconds()
			}
			c.mu.Unlock()
		},
	}
	return httptrace.WithClientTrace(ctx, trace), c
}

func (c *traceCollector) snapshot(resp *http.Response) TraceInfo {
	c.mu.Lock()
	info := TraceInfo{
		ReusedConn:     c.reused,
		ConnIdleMs:     c.connIdleMs,
		DialMs:         c.dialTotal.Milliseconds(),
		WroteRequestMs: c.wroteReqMs,
		RemoteAddr:     c.remoteAddr,
	}
	c.mu.Unlock()

	if resp != nil {
		info.Protocol = resp.Proto
		info.UpstreamRequestID = extractUpstreamRequestID(resp.Header)
	}
	return info
}

func extractUpstreamRequestID(h http.Header) string {
	if h == nil {
		return ""
	}
	for _, key := range []string{"X-Kong-Request-Id", "Cf-Ray", "X-Request-Id"} {
		if val := strings.TrimSpace(h.Get(key)); val != "" {
			return val
		}
	}
	return ""
}
