package commands

import (
	"context"
	"iter"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

type compacter struct{ focus []string }

func (c *compacter) Compact(_ context.Context, focus string) iter.Seq2[domain.Chunk, error] {
	c.focus = append(c.focus, focus)
	return func(yield func(domain.Chunk, error) bool) { yield(domain.Compacted{}, nil) }
}

func TestCompactCommand(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	host := &compacter{}
	s, err := NewSet(subset(cat, CompactName), Compact(host))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"/compact", "/compact keep the auth plan"} {
		st, ok := mustRun(t, s, line).(Stream)
		if !ok {
			t.Fatalf("%s streams", line)
		}
		for _, err := range st.Run(context.Background()) {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(host.focus) != 2 || host.focus[0] != "" || host.focus[1] != "keep the auth plan" {
		t.Fatalf("focus %q", host.focus)
	}
}
