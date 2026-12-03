package journal

import (
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/bus"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func said(text string) domain.Event { return domain.AgentSaid{Text: text} }

func texts(es []Entry) []string {
	out := make([]string, 0, len(es))
	for _, e := range es {
		s, _ := e.Event.(domain.AgentSaid)
		out = append(out, s.Text)
	}
	return out
}

func TestSinceKeepsTheNewestInOrder(t *testing.T) {
	j := New(3)
	defer j.Close()
	if got, cur := j.Since(0, 10, nil); len(got) != 0 || cur != 0 {
		t.Fatalf("empty journal: %v %d", got, cur)
	}
	for _, s := range []string{"a", "b", "c", "d", "e"} {
		j.Record(said(s))
	}
	tests := []struct {
		name  string
		seq   uint64
		limit int
		keep  func(domain.Event) bool
		want  []string
	}{
		{"ring keeps the last three", 0, 10, nil, []string{"c", "d", "e"}},
		{"limit keeps the newest", 0, 2, nil, []string{"d", "e"}},
		{"cursor skips what was read", 4, 10, nil, []string{"e"}},
		{"caught up", 5, 10, nil, nil},
		{"filter", 0, 10, func(e domain.Event) bool { return e.(domain.AgentSaid).Text != "d" }, []string{"c", "e"}},
	}
	for _, tt := range tests {
		got, cur := j.Since(tt.seq, tt.limit, tt.keep)
		if cur != 5 || len(got) != len(tt.want) {
			t.Fatalf("%s: got %v cursor %d", tt.name, texts(got), cur)
		}
		for i, w := range tt.want {
			if texts(got)[i] != w {
				t.Fatalf("%s: got %v, want %v", tt.name, texts(got), tt.want)
			}
		}
	}
}

func TestFollowRecordsFromTheBus(t *testing.T) {
	b := bus.New[domain.Event]()
	defer b.Close()
	sub, err := b.Subscribe(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	j := New(8)
	defer j.Close()
	j.Follow(sub.C())
	b.Publish(said("hi"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got, _ := j.Since(0, 1, nil); len(got) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("event never recorded")
		}
		time.Sleep(time.Millisecond)
	}
}

// BenchmarkRecord is the cost of journalling one event.
func BenchmarkRecord(b *testing.B) {
	j := New(512)
	defer j.Close()
	e := said("x")
	b.ReportAllocs()
	for b.Loop() {
		j.Record(e)
	}
}
