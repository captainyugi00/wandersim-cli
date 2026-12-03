package proc

import (
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestTailKeepsTheEnd(t *testing.T) {
	tl := NewTail(4)
	if tl.Suffix() != "" {
		t.Fatal("empty tail has a suffix")
	}
	_, _ = tl.Write([]byte("ab"))
	_, _ = tl.Write([]byte("cdef"))
	if got := tl.Suffix(); got != ": cdef" {
		t.Fatalf("suffix = %q", got)
	}
}
