package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"syscall"
	"time"
)

var streamRequestSequence atomic.Uint64

// A trace owns no ResponseWriter wrapper: Flush and ResponseController continue
// to work on the original writer. Never include the URL query or credentials.
type streamRequestTrace struct {
	id       string
	ctx      context.Context
	method   string
	started  time.Time
	cid      int64
	mid      int32
	name     string
	start    int64
	end      int64
	expected int64
	sent     int64
	outcome  string
	err      error
}

func newStreamRequestTrace(w http.ResponseWriter, r *http.Request) *streamRequestTrace {
	var random [12]byte
	id := ""
	if _, err := rand.Read(random[:]); err == nil {
		id = hex.EncodeToString(random[:])
	} else {
		id = fmt.Sprintf("%x-%x", time.Now().UnixNano(), streamRequestSequence.Add(1))
	}
	w.Header().Set("X-Request-ID", id)
	return &streamRequestTrace{id: id, ctx: r.Context(), method: r.Method, started: time.Now(), start: -1, end: -1, outcome: "rejected"}
}

func (trace *streamRequestTrace) begin(cid int64, mid int32, name string, start, end int64) {
	trace.cid, trace.mid, trace.name, trace.start, trace.end = cid, mid, name, start, end
	trace.expected = max(int64(0), end-start+1)
	trace.outcome = "incomplete"
	if trace.method == http.MethodHead {
		trace.expected = 0
		trace.outcome = "metadata"
		return
	}
	log.Printf("流式请求开始: request_id=%s cid=%d mid=%d name=%q start=%d end=%d expected_bytes=%d", trace.id, cid, mid, name, start, end, trace.expected)
}

func (trace *streamRequestTrace) fail(stage string, err error) {
	trace.err = err
	trace.outcome = streamRequestOutcome(trace.ctx, stage, err)
}

func streamRequestOutcome(ctx context.Context, stage string, err error) string {
	// net/http may cancel Request.Context at the same time a proxy closes the
	// socket. Keep concrete write-side evidence instead of hiding it as cancel.
	if stage == "write" {
		if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return "downstream_closed"
		}
		var networkError net.Error
		if errors.Is(err, os.ErrDeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
			return "downstream_timeout"
		}
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "canceled"
		}
		return "request_timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if stage == "write" {
		return "write_error"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "upstream_timeout"
	}
	if errors.Is(err, errMediaChanged) {
		return "media_changed"
	}
	return "upstream_error"
}

func (trace *streamRequestTrace) write(w http.ResponseWriter, content []byte) error {
	n, err := writeResChunk(w, content, time.Now)
	if n > 0 {
		trace.sent += int64(n)
	}
	if err != nil {
		trace.fail("write", err)
	}
	return err
}

func (trace *streamRequestTrace) complete() {
	if trace.sent != trace.expected {
		trace.fail("upstream", io.ErrUnexpectedEOF)
		return
	}
	trace.outcome = "completed"
	trace.err = nil
}

func (trace *streamRequestTrace) finish() {
	if trace.ctx.Err() != nil && trace.outcome == "incomplete" {
		trace.fail("waiting", trace.ctx.Err())
	}
	errorText := ""
	if trace.err != nil {
		errorText = trace.err.Error()
	}
	log.Printf("流式请求结束: request_id=%s outcome=%s method=%s cid=%d mid=%d name=%q start=%d end=%d expected_bytes=%d sent_bytes=%d elapsed_ms=%d error=%q", trace.id, trace.outcome, trace.method, trace.cid, trace.mid, trace.name, trace.start, trace.end, trace.expected, trace.sent, time.Since(trace.started).Milliseconds(), errorText)
}
