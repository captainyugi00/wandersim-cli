package checkpoint

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// steps is a clock that moves a second each read.
type steps struct{ t time.Time }

func (s *steps) Now() time.Time {
	s.t = s.t.Add(time.Second)
	return s.t
}

func TestSince(t *testing.T) {
	clock := &steps{t: time.Unix(1000, 0)}
	s := New(t.TempDir(), clock)
	ctx := context.Background()
	if err := s.Save(ctx, "a.go", []byte("x"), true); !errors.Is(err, ErrUnbound) {
		t.Fatalf("unbound: %v", err)
	}
	s.Bind("s1")
	must := func(path, prev string, existed bool) {
		t.Helper()
		if err := s.Save(ctx, path, []byte(prev), existed); err != nil {
			t.Fatal(err)
		}
	}
	must("a.go", "v1", true)        // at 1001
	cut := clock.t.Add(time.Second) // 1002
	must("a.go", "v2", true)        // 1002
	must("b.go", "", false)         // 1003
	must("a.go", "v3", true)        // 1004

	got, err := s.Since(cut)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != "a.go" || string(got[0].Prev) != "v2" || got[1].Path != "b.go" || got[1].Existed {
		t.Fatalf("the first change at or after the cut, per file: %+v", got)
	}
	s.Bind("s2")
	if got, err := s.Since(time.Time{}); err != nil || len(got) != 0 {
		t.Fatalf("sessions keep their own logs: %+v %v", got, err)
	}
}
