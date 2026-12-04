package commands

import (
	"context"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/mw/procs"
)

func killSet(t *testing.T, reg *procs.Registry) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, KillName), Kill(reg, 8))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKillAsksFirst(t *testing.T) {
	reg := procs.New(procs.OptionsFrom(config.Defaults().Processes))
	killed := 0
	h := reg.Start("r1/a1", "npm run dev", "", func() { killed++ })
	reg.Start("r1/a2", "go vet ./...", "", nil).Finish(0, false)
	s := killSet(t, reg)
	ctx := context.Background()

	if n, ok := mustRun(t, s, "/kill 99").(Notice); !ok || n.Text == "" {
		t.Fatal("an unknown id is refused: /kill stops only our agents' commands")
	}
	if _, ok := mustRun(t, s, "/kill 2").(Notice); !ok {
		t.Fatal("an ended command is not asked about")
	}

	o, ok := mustRun(t, s, "/kill "+string(h.ID())).(Open)
	if !ok {
		t.Fatal("/kill <id> asks first")
	}
	if out, done := o.View.Nav(ctx, NavSelect); !done || killed != 0 {
		t.Fatalf("the cursor starts on keep: %+v", out)
	}

	o = mustRun(t, s, "/kill").(Open)
	out, _ := o.View.Nav(ctx, NavSelect)
	ask, ok := out.(Open)
	if !ok {
		t.Fatalf("picking a command asks: %+v", out)
	}
	ask.View.Nav(ctx, NavDown)
	if _, done := ask.View.Nav(ctx, NavSelect); !done || killed != 1 {
		t.Fatal("choosing stop stops it")
	}
	h.Finish(-1, true)
	if _, ok := mustRun(t, s, "/kill").(Notice); !ok {
		t.Fatal("nothing running says so")
	}
}
