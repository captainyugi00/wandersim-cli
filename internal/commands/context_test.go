package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

type footprint struct {
	f   domain.Footprint
	err error
}

func (h footprint) Model() domain.Model {
	return domain.Model{ID: "glm-5.3-abliterated", ContextTokens: 200_000}
}

func (h footprint) Footprint(context.Context) (domain.Footprint, error) { return h.f, h.err }

func contextSet(t *testing.T, h ContextHost) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, ContextName), Context(h, Grid{Cols: 10, Rows: 4}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContextGrid(t *testing.T) {
	h := footprint{f: domain.Footprint{System: 300, Tools: 9_000, Messages: 41_000}}
	o, ok := mustRun(t, contextSet(t, h), "/context").(Open)
	if !ok {
		t.Fatal("/context opens a grid")
	}
	golden.Assert(t, "context_grid", render(t, o.View))
	if n, ok := mustRun(t, contextSet(t, footprint{err: errors.New("no transcript")}), "/context").(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatal("a failure is a notice")
	}
}

func TestLayout(t *testing.T) {
	tests := []struct {
		name string
		f    domain.Footprint
		want []int // system, tools, messages, free cells
	}{
		{"empty", domain.Footprint{}, []int{0, 0, 0, 40}},
		{"tiny parts still show", domain.Footprint{System: 1, Tools: 1}, []int{1, 1, 0, 38}},
		{"half full", domain.Footprint{Messages: 100_000}, []int{0, 0, 20, 20}},
		{"overflow", domain.Footprint{Messages: 500_000}, []int{0, 0, 40, 0}},
	}
	for _, tt := range tests {
		parts := layout(tt.f, 200_000, 40)
		for i, p := range parts {
			if p.cells != tt.want[i] {
				t.Errorf("%s: %s has %d cells, want %d", tt.name, p.key, p.cells, tt.want[i])
			}
		}
	}
}
