package commands

import (
	"context"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
)

type renamer struct{ name string }

func (r *renamer) Rename(_ context.Context, name string) error {
	r.name = name
	return nil
}

func TestRename(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	r := &renamer{}
	s, err := NewSet(subset(cat, RenameName), Rename(r))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		in, want string
		tone     kit.Tone
	}{
		{"/rename  fix   the login  bug ", "fix the login bug", kit.ToneSuccess},
		{`/rename "auth refactor"`, "auth refactor", kit.ToneSuccess},
		{`/rename "   "`, "auth refactor", kit.ToneDanger},
	}
	for _, tt := range tests {
		n, ok := mustRun(t, s, tt.in).(Notice)
		if !ok || n.Tone != tt.tone || r.name != tt.want {
			t.Errorf("%q: %+v name %q", tt.in, n, r.name)
		}
	}
	if _, err := s.Run(context.Background(), "/rename"); err == nil {
		t.Fatal("a name is required")
	}
}
