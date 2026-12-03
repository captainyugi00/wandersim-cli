// Package proc holds helpers shared by the adapters that run child
// processes (the wreq sidecar, obscura).
package proc

import "sync"

// Tail keeps the last bytes written to it, for error messages built
// from a child's stderr.
type Tail struct {
	mu  sync.Mutex
	max int
	buf []byte
}

// NewTail keeps at most limit bytes.
func NewTail(limit int) *Tail { return &Tail{max: limit} }

// Write implements io.Writer.
func (t *Tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(b), nil
}

// Suffix is ": <kept bytes>", or empty when nothing was written.
func (t *Tail) Suffix() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.buf) == 0 {
		return ""
	}
	return ": " + string(t.buf)
}
