package mailbox

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(1, 0) }

func newBoxes() *Mailboxes { return New(Options{Capacity: 2, MaxLetter: 8, Clock: clock{}}) }

func TestPost(t *testing.T) {
	tests := []struct {
		name string
		to   domain.AgentID
		text string
		pre  int // letters posted first
		want error
	}{
		{"delivered", "a", "hello", 0, nil},
		{"no such agent", "nobody", "hello", 0, ErrNoMailbox},
		{"blank", "a", "  ", 0, ErrEmpty},
		{"too long", "a", "123456789", 0, ErrTooLong},
		{"full", "a", "hello", 2, ErrFull},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newBoxes()
			b, err := m.Open("a")
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			for range tt.pre {
				if err := m.Post("p", "a", "x"); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.Post(domain.You, tt.to, tt.text); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestTakeEmptiesInOrder(t *testing.T) {
	m := newBoxes()
	b, _ := m.Open("a")
	defer b.Close()
	if got := b.Take(); got != nil {
		t.Fatalf("empty box gave %v", got)
	}
	_ = m.Post(domain.You, "a", "one")
	_ = m.Post("p", "a", "two")
	if b.Pending() != 2 {
		t.Fatalf("pending = %d", b.Pending())
	}
	got := b.Take()
	want := []domain.Letter{{From: domain.You, Text: "one", At: time.Unix(1, 0)}, {From: "p", Text: "two", At: time.Unix(1, 0)}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v", got)
	}
	if b.Pending() != 0 || b.Take() != nil {
		t.Fatal("box not emptied")
	}
	// Taking frees room.
	if err := m.Post("p", "a", "three"); err != nil {
		t.Fatal(err)
	}
}

func TestCloseFreesTheBox(t *testing.T) {
	m := newBoxes()
	b, _ := m.Open("a")
	if _, err := m.Open("a"); !errors.Is(err, ErrOpen) {
		t.Fatalf("second open: %v", err)
	}
	_ = m.Post("p", "a", "left")
	if dropped := b.Close(); dropped != 1 {
		t.Fatalf("dropped = %d", dropped)
	}
	if b.Close() != 0 || m.Has("a") || m.Len() != 0 {
		t.Fatal("box still open")
	}
	if err := m.Post("p", "a", "late"); !errors.Is(err, ErrNoMailbox) {
		t.Fatalf("post after close: %v", err)
	}
	// The agent's ID can be reused; the old box cannot close the new one.
	nb, err := m.Open("a")
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if !m.Has("a") {
		t.Fatal("old box closed the new one")
	}
	nb.Close()
}

func TestPostToAClosingBoxFails(t *testing.T) {
	m := newBoxes()
	b, _ := m.Open("a")
	m.mu.RLock()
	held := m.boxes["a"]
	m.mu.RUnlock()
	b.Close()
	if err := held.put(domain.Letter{Text: "x"}); !errors.Is(err, ErrNoMailbox) {
		t.Fatalf("put on a closed box: %v", err)
	}
}

func TestOptionsFrom(t *testing.T) {
	o := OptionsFrom(config.Mailbox{Capacity: 3, MaxLetter: 4 * config.KiB}, clock{})
	if o.Capacity != 3 || o.MaxLetter != 4096 {
		t.Fatalf("got %+v", o)
	}
}

func TestConcurrentPostAndTake(t *testing.T) {
	const senders, each = 8, 50
	m := New(Options{Capacity: senders * each, MaxLetter: 64, Clock: clock{}})
	b, _ := m.Open("a")
	defer b.Close()
	var wg sync.WaitGroup
	for s := range senders {
		wg.Go(func() {
			for i := range each {
				if err := m.Post(domain.AgentID("p"+strconv.Itoa(s)), "a", strconv.Itoa(i)); err != nil {
					t.Error(err)
				}
			}
		})
	}
	got := 0
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true
		default:
		}
		got += len(b.Take())
	}
	if got != senders*each {
		t.Fatalf("took %d letters, want %d", got, senders*each)
	}
}

// BenchmarkThousandsOfAgents opens a box per agent, posts one letter to
// each and takes it, then frees every box.
func BenchmarkThousandsOfAgents(b *testing.B) {
	const agents = 10_000
	ids := make([]domain.AgentID, agents)
	for i := range ids {
		ids[i] = domain.AgentID("run/s" + strconv.Itoa(i))
	}
	text := strings.Repeat("x", 64)
	b.ReportAllocs()
	for b.Loop() {
		m := New(Options{Capacity: 16, MaxLetter: 4096, Clock: clock{}})
		boxes := make([]*Box, agents)
		for i, id := range ids {
			boxes[i], _ = m.Open(id)
		}
		for _, id := range ids {
			_ = m.Post(domain.You, id, text)
		}
		for _, box := range boxes {
			box.Take()
			box.Close()
		}
	}
}
