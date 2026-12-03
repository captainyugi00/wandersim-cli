package commands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

type history struct {
	turns []Turn
	to    []domain.MessageID
	fail  bool
}

func (h *history) Turns(context.Context) ([]Turn, error) { return h.turns, nil }
func (h *history) Now() time.Time                        { return epoch }

func (h *history) Rewind(_ context.Context, id domain.MessageID) ([]domain.Message, []string, error) {
	if h.fail {
		return nil, nil, errors.New("disk full")
	}
	h.to = append(h.to, id)
	return []domain.Message{{Role: domain.RoleUser, Text: "first"}}, []string{"main.go", "new.go"}, nil
}

func rewindSet(t *testing.T, h *history) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, RewindName), Rewind(h, 8))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRewindPicker(t *testing.T) {
	h := &history{turns: []Turn{
		{ID: "u1", Text: "add a config loader", At: epoch.Add(-2 * time.Hour), Files: 4},
		{ID: "u2", Text: "now  wire it\ninto the shell", At: epoch.Add(-20 * time.Minute), Files: 2},
		{ID: "u3", Text: "explain the retry policy", At: epoch.Add(-time.Minute)},
	}}
	o, ok := mustRun(t, rewindSet(t, h), "/rewind").(Open)
	if !ok {
		t.Fatal("/rewind opens a picker")
	}
	golden.Assert(t, "rewind_picker", render(t, o.View))
	nav(o.View, NavDown)
	b, ok := mustOutcome(t, o.View).(Batch)
	if !ok || len(h.to) != 1 || h.to[0] != "u2" {
		t.Fatalf("enter rewinds to before the prompt under the cursor: %+v %v", b, h.to)
	}
	if _, ok := b[0].(Replay); !ok || !strings.Contains(b[1].(Notice).Text, "restored 2 files: main.go, new.go") {
		t.Fatalf("the context replays and the files are named: %+v", b)
	}
}

func TestRewindEdges(t *testing.T) {
	if n, ok := mustRun(t, rewindSet(t, &history{}), "/rewind").(Notice); !ok || n.Tone != kit.ToneMuted {
		t.Fatal("nothing to rewind says so")
	}
	h := &history{turns: []Turn{{ID: "u1", Text: "x", At: epoch}}, fail: true}
	o := mustRun(t, rewindSet(t, h), "/rewind").(Open)
	if n, ok := mustOutcome(t, o.View).(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("a failure is a notice: %+v", n)
	}
}
