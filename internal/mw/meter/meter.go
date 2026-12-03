// Package meter measures what the CLI costs while it runs: goroutines,
// Go memory, open handles and tokens. Reads are cheap enough for /usage
// to poll every frame.
package meter

import (
	"maps"
	"runtime/metrics"
	"sync"
	"sync/atomic"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// runtime/metrics names read by Snapshot.
const (
	metricGoroutines = "/sched/goroutines:goroutines"
	metricHeap       = "/memory/classes/heap/objects:bytes"
	metricTotal      = "/memory/classes/total:bytes"
)

// Meter accumulates usage and reads runtime gauges.
type Meter struct {
	handles atomic.Int64

	mu       sync.Mutex
	usage    domain.Usage
	cost     domain.Micros
	perAgent map[domain.AgentID]domain.Usage
	samples  []metrics.Sample
}

// New returns an empty meter.
func New() *Meter {
	return &Meter{
		perAgent: make(map[domain.AgentID]domain.Usage),
		samples:  []metrics.Sample{{Name: metricGoroutines}, {Name: metricHeap}, {Name: metricTotal}},
	}
}

// Handle counts one open handle (file, process, connection) until the
// returned release runs. Release is idempotent.
func (m *Meter) Handle() func() {
	m.handles.Add(1)
	var once sync.Once
	return func() { once.Do(func() { m.handles.Add(-1) }) }
}

// Record adds tokens an agent spent and what they cost.
func (m *Meter) Record(agent domain.AgentID, u domain.Usage, cost domain.Micros) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.usage = m.usage.Add(u)
	m.cost += cost
	m.perAgent[agent] = m.perAgent[agent].Add(u)
}

// Snapshot is a point-in-time reading.
type Snapshot struct {
	Goroutines uint64
	// HeapBytes is live heap objects; GoBytes is all memory the Go
	// runtime has mapped, the bulk of the process's RSS.
	HeapBytes uint64
	GoBytes   uint64
	Handles   int64
	Usage     domain.Usage
	Cost      domain.Micros
	PerAgent  map[domain.AgentID]domain.Usage
}

// Snapshot reads every gauge.
func (m *Meter) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	metrics.Read(m.samples)
	return Snapshot{
		Goroutines: value(m.samples[0]),
		HeapBytes:  value(m.samples[1]),
		GoBytes:    value(m.samples[2]),
		Handles:    m.handles.Load(),
		Usage:      m.usage,
		Cost:       m.cost,
		PerAgent:   maps.Clone(m.perAgent),
	}
}

// value tolerates metrics a runtime does not support.
func value(s metrics.Sample) uint64 {
	if s.Value.Kind() == metrics.KindUint64 {
		return s.Value.Uint64()
	}
	return 0
}
