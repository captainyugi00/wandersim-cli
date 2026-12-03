package commands

import (
	"context"
	"iter"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

type asker struct{ asked []string }

func (a *asker) Btw(_ context.Context, q string) iter.Seq2[domain.Chunk, error] {
	a.asked = append(a.asked, q)
	return func(func(domain.Chunk, error) bool) {}
}

func TestBtw(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	host := &asker{}
	s, err := NewSet(subset(cat, BtwName), Btw(host))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := mustRun(t, s, "/btw why does the retry back off?").(Batch)
	if !ok || len(b) != 2 {
		t.Fatalf("%+v", b)
	}
	st, ok := b[0].(Stream)
	if !ok {
		t.Fatal("the answer streams")
	}
	for _, err := range st.Run(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(host.asked) != 1 || host.asked[0] != "why does the retry back off?" {
		t.Fatalf("asked %q", host.asked)
	}
	if _, err := s.Run(context.Background(), "/btw"); err == nil {
		t.Fatal("a question is required")
	}
}
