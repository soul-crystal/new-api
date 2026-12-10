package langfuse

import (
	"net/http"
	"slices"
	"sync"

	"github.com/gin-gonic/gin"
)

// Capture keeps a copy of the first limit bytes the gateway writes to the
// client, for the completion of a trace. It passes every write through
// unchanged.
type Capture struct {
	gin.ResponseWriter
	mu      sync.Mutex
	kept    []byte
	written int64
	limit   int
}

// StartCapture wraps the response writer of c so that the trace can read
// what the client receives. It returns nil, and leaves the writer as it is,
// when nothing may be captured.
func StartCapture(c *gin.Context, limit int) *Capture {
	if limit <= 0 {
		return nil
	}
	capture := &Capture{ResponseWriter: c.Writer, limit: limit}
	c.Writer = capture
	return capture
}

func (w *Capture) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written += int64(n)
	if room := w.limit - len(w.kept); room > 0 {
		w.kept = append(w.kept, data[:min(n, room)]...)
	}
	return n, err
}

func (w *Capture) WriteString(text string) (int, error) {
	n, err := w.ResponseWriter.WriteString(text)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.written += int64(n)
	if room := w.limit - len(w.kept); room > 0 {
		w.kept = append(w.kept, text[:min(n, room)]...)
	}
	return n, err
}

// Unwrap lets http.ResponseController reach the connection.
func (w *Capture) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Snapshot returns a copy of the kept bytes and how many bytes the client
// received; a response longer than the limit is truncated.
func (w *Capture) Snapshot() (kept []byte, written int64) {
	if w == nil {
		return nil, 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.kept), w.written
}
