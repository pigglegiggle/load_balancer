package main

import (
	"fmt"
	"net/http"
	"time"
)

// StatusRecorder wraps an http.ResponseWriter to capture the HTTP status code
// written by the downstream handler.
//
// net/http does not normally expose the status code after a handler runs, so
// we intercept WriteHeader to record it.  This lets the proxy log the final
// HTTP status without having to buffer the entire response.
type StatusRecorder struct {
	http.ResponseWriter
	Status int
}

// NewStatusRecorder wraps w and pre-sets Status to 200, matching the implicit
// default that net/http uses when WriteHeader is never called explicitly.
func NewStatusRecorder(w http.ResponseWriter) *StatusRecorder {
	return &StatusRecorder{ResponseWriter: w, Status: http.StatusOK}
}

// WriteHeader intercepts the status code and records it before forwarding the
// call to the real ResponseWriter.
func (sr *StatusRecorder) WriteHeader(code int) {
	sr.Status = code
	sr.ResponseWriter.WriteHeader(code)
}

// Flush implements http.Flusher so that streaming responses (e.g. SSE, chunked
// transfer) work correctly through the recorder.
func (sr *StatusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Log writes a single structured log line to stdout.
//
// Format:
//
//	[2006-01-02 15:04:05] METHOD /path  ->  http://backend  |  200  |  3.2ms
//
// Each field is padded for readability so columns align across multiple lines.
func Log(start time.Time, method, path, backend string, status int, duration time.Duration) {
	fmt.Printf("[%s] %-6s %-30s -> %-28s | %d | %v\n",
		start.Format("2006-01-02 15:04:05"),
		method,
		path,
		backend,
		status,
		duration.Round(time.Microsecond),
	)
}
