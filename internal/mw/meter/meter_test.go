package meter

import (
	"sync"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestRecordAndHandles(t *testing.T) {
	m := New()
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			release := m.Handle()
			m.Record("a", domain.Usage{OutputTokens: 1}, 2)
			release()
			release()
		})
	}
	wg.Wait()
	m.Record("b", domain.Usage{InputTokens: 5}, 1)
	s := m.Snapshot()
	if s.Handles != 0 || s.Usage.Total() != 105 || s.Cost != 201 {
		t.Fatalf("snapshot = %+v", s)
	}
	if s.PerAgent["a"].OutputTokens != 100 || s.PerAgent["b"].InputTokens != 5 {
		t.Fatalf("per agent = %+v", s.PerAgent)
	}
	s.PerAgent["a"] = domain.Usage{}
	if m.Snapshot().PerAgent["a"].OutputTokens != 100 {
		t.Fatal("snapshot aliases internal state")
	}
	if s.Goroutines == 0 || s.HeapBytes == 0 || s.GoBytes < s.HeapBytes {
		t.Fatalf("runtime gauges = %+v", s)
	}
}

func BenchmarkSnapshot(b *testing.B) {
	m := New()
	b.ReportAllocs()
	for range b.N {
		_ = m.Snapshot()
	}
}
