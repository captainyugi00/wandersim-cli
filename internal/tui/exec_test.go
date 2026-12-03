package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/commands"
)

func TestEditHandsOffToTheEditor(t *testing.T) {
	m := testModel(t, fullTurn())
	var got error
	edit := commands.Edit{Path: "p.md", Then: func(_ context.Context, err error) commands.Outcome {
		got = err
		return commands.Notice{Text: "prompt saved", Tone: kit.ToneSuccess}
	}}
	if cmd := m.apply(edit); cmd != nil || !strings.Contains(screen(m), "no editor is set") {
		t.Fatalf("without an editor the shell says so:\n%s", screen(m))
	}
	m.opts.Editor = []string{"vi"}
	if cmd := m.apply(edit); cmd == nil {
		t.Fatal("with an editor the shell hands the terminal over")
	}
	failure := errors.New("exit status 1")
	m.Update(editedMsg{edit: edit, err: failure})
	if !errors.Is(got, failure) || !strings.Contains(screen(m), "prompt saved") {
		t.Fatalf("the follow-up runs with the editor's error:\n%s", screen(m))
	}
}
