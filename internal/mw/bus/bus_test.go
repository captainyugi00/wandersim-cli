package bus

import (
	"errors"
	"sync"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestPublishDeliversInOrder(t *testing.T) {
	b := New[int]()
	s, err := b.Subscribe(8, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if got := b.Publish(i); got != 1 {
			t.Fatalf("delivered = %d", got)
		}
	}
	for want := range 5 {
		if got := <-s.C(); got != want {
			t.Fatalf("got %d, want %d", got, want)
		}
	}
}

func TestFilter(t *testing.T) {
	b := New[int]()
	even, _ := b.Subscribe(8, func(n int) bool { return n%2 == 0 })
	for i := range 4 {
		b.Publish(i)
	}
	b.Close()
	var got []int
	for v := range even.C() {
		got = append(got, v)
	}
	if len(got) != 2 || got[0] != 0 || got[1] != 2 {
		t.Fatalf("filtered = %v", got)
	}
}

// A full subscriber must never block the publisher; the loss is counted.
func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	b := New[int]()
	slow, _ := b.Subscribe(2, nil)
	fast, _ := b.Subscribe(16, nil)
	for i := range 10 {
		b.Publish(i)
	}
	if got := slow.Missed(); got != 8 {
		t.Fatalf("slow missed = %d, want 8", got)
	}
	if slow.Missed() != 0 {
		t.Fatal("Missed must reset after reading")
	}
	if fast.Missed() != 0 || len(fast.C()) != 10 {
		t.Fatal("fast subscriber lost events")
	}
	if st := b.Stats(); st.Published != 10 || st.Missed != 8 || st.Subscribers != 2 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestCloseSemantics(t *testing.T) {
	b := New[int]()
	s, _ := b.Subscribe(1, nil)
	s.Close()
	s.Close() // idempotent
	if _, ok := <-s.C(); ok {
		t.Fatal("channel open after Close")
	}
	if b.Stats().Subscribers != 0 {
		t.Fatal("subscription not removed")
	}
	other, _ := b.Subscribe(1, nil)
	b.Close()
	b.Close()
	if _, ok := <-other.C(); ok {
		t.Fatal("bus Close must close subscriptions")
	}
	if b.Publish(1) != 0 {
		t.Fatal("publish after close delivered")
	}
	if _, err := b.Subscribe(1, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	other.Close() // after bus close: no panic
}

func TestBadBuffer(t *testing.T) {
	if _, err := New[int]().Subscribe(0, nil); !errors.Is(err, ErrBadBuffer) {
		t.Fatalf("err = %v", err)
	}
}

func TestConcurrentPublishSubscribe(t *testing.T) {
	b := New[int]()
	var wg sync.WaitGroup
	for p := range 8 {
		wg.Go(func() {
			for i := range 1000 {
				b.Publish(p*1000 + i)
			}
		})
	}
	for range 8 {
		wg.Go(func() {
			s, err := b.Subscribe(64, nil)
			if err != nil {
				return
			}
			for range 10 {
				select {
				case <-s.C():
				default:
				}
			}
			s.Close()
		})
	}
	wg.Wait()
	if st := b.Stats(); st.Published != 8000 || st.Subscribers != 0 {
		t.Fatalf("stats after concurrent run = %+v", st)
	}
	b.Close()
}

func BenchmarkPublish(b *testing.B) {
	bus := New[int]()
	const subscribers = 4
	subs := make([]*Subscription[int], subscribers)
	for i := range subs {
		subs[i], _ = bus.Subscribe(1024, nil)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		bus.Publish(i)
		for _, s := range subs {
			<-s.C()
		}
	}
}
