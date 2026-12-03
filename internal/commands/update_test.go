package commands

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/update"
)

type updates struct {
	starts int
	status UpdateStatus
}

func (u *updates) StartUpdate()               { u.starts++ }
func (u *updates) UpdateStatus() UpdateStatus { return u.status }

func TestUpdatePanel(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	host := &updates{status: UpdateStatus{Version: "v0.2.0", Progress: update.Progress{Stage: update.StageDownload, Done: 3 << 20, Total: 6 << 20}}}
	s, err := NewSet(subset(cat, UpdateName), Update(host, Panel{Width: 64, BarWidth: 10, Refresh: time.Second}))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := mustRun(t, s, "/update").(Open)
	if !ok || host.starts != 1 {
		t.Fatalf("/update opens a panel and starts the update (starts=%d)", host.starts)
	}
	golden.Assert(t, "update_downloading", render(t, o.View))

	tk, ok := o.View.(Ticker)
	if !ok {
		t.Fatal("the panel is live")
	}
	steps := []struct {
		name   string
		status UpdateStatus
	}{
		{"update_installed", UpdateStatus{Version: "v0.2.0", Done: true, Progress: update.Progress{Stage: update.StageDone}}},
		{"update_failed", UpdateStatus{Version: "v0.2.0", Done: true, Err: update.ErrChecksum, Progress: update.Progress{Stage: update.StageVerify}}},
		{"update_current", UpdateStatus{Done: true, Err: update.ErrUpToDate}},
	}
	now := time.Unix(100, 0)
	for _, st := range steps {
		host.status = st.status
		now = now.Add(2 * time.Second)
		tk.Tick(now)
		golden.Assert(t, st.name, render(t, o.View))
	}
	if _, done := o.View.Nav(context.Background(), NavCancel); !done {
		t.Fatal("esc closes it")
	}
}

func TestUpdateOutcomes(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Name: UpdateName, Entry: cat[UpdateName]}
	for _, err := range []error{update.ErrDevBuild, errors.New("offline")} {
		v := &updateView{spec: spec, status: UpdateStatus{Done: true, Err: err}}
		if got := render(t, v); got == "" {
			t.Fatal("empty panel")
		}
	}
}
