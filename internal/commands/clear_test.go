package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

type clearer struct {
	n   int
	err error
}

func (c *clearer) Clear(context.Context) error {
	c.n++
	return c.err
}

func TestClear(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	c := &clearer{}
	s, err := NewSet(subset(cat, ClearName), Clear(c))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := mustRun(t, s, "/clear").(Batch)
	if !ok || len(b) != 2 || b[0] != (Reset{}) || c.n != 1 {
		t.Fatalf("%+v", b)
	}
	c.err = errors.New("disk full")
	if n, ok := mustRun(t, s, "/clear").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("a failure keeps the screen: %+v", n)
	}
}
