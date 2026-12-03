package commands

import (
	"context"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

func TestEffortDirect(t *testing.T) {
	h := testHost()
	s := modelSet(t, h, 12)
	if n, ok := mustRun(t, s, "/effort high").(Notice); !ok || n.Text != "effort · high" || h.effort != domain.EffortHigh {
		t.Fatalf("%+v %v", n, h.effort)
	}
	if _, err := s.Run(context.Background(), "/effort extreme"); err == nil {
		t.Fatal("choices are validated")
	}
}

func TestEffortChoices(t *testing.T) {
	h := testHost()
	h.effort = domain.EffortMedium
	o, ok := mustRun(t, modelSet(t, h, 12), "/effort").(Open)
	if !ok {
		t.Fatal("/effort without a level opens a choice view")
	}
	golden.Assert(t, "effort_choices", render(t, o.View))
	o.View.Nav(context.Background(), NavDown)
	if _, done := o.View.Nav(context.Background(), NavSelect); !done || h.effort != domain.EffortHigh {
		t.Fatalf("picks the level under the cursor: %v", h.effort)
	}
	o = mustRun(t, modelSet(t, h, 12), "/effort").(Open)
	o.View.Type("mx")
	if _, done := o.View.Nav(context.Background(), NavSelect); !done || h.effort != domain.EffortMax {
		t.Fatalf("typing filters: %v", h.effort)
	}
	o = mustRun(t, modelSet(t, h, 12), "/effort").(Open)
	if c, ok := o.View.(Clicker); !ok {
		t.Fatal("choice views take clicks")
	} else if _, done := c.Click(context.Background(), 1); !done || h.effort != domain.EffortLow {
		t.Fatalf("click picks: %v", h.effort)
	}
}

// The catalogue's choices must be exactly the domain's effort levels.
func TestEffortChoicesMatchDomain(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, len(domain.Efforts()))
	for _, e := range domain.Efforts() {
		want = append(want, e.String())
	}
	if got := cat[EffortName].Args[0].Choices; !slices.Equal(got, want) {
		t.Fatalf("choices %v, domain %v", got, want)
	}
}
