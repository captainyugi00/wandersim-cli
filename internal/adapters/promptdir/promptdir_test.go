package promptdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestParse(t *testing.T) {
	tests := []struct {
		name, raw, desc, body string
	}{
		{"plain", "  be terse\n", "", "be terse"},
		{"front matter", "---\nname: x\ndescription: a reviewer\n---\n\nreview carefully\n", "a reviewer", "review carefully"},
		{"crlf", "---\r\ndescription: d\r\n---\r\nbody\r\n", "d", "body"},
		{"unclosed", "---\ndescription: d\nbody", "", "---\ndescription: d\nbody"},
		{"empty body", "---\ndescription: d\n---\n", "d", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Parse(tt.raw)
			if p.Description != tt.desc || p.Body != tt.body {
				t.Fatalf("got %q %q", p.Description, p.Body)
			}
		})
	}
}

func TestFormatRoundTrip(t *testing.T) {
	in := domain.Prompt{Name: "rev", Description: "a\nreviewer", Body: "line one\n\nline two"}
	out := Parse(Format(in))
	if out.Description != "a reviewer" || out.Body != in.Body {
		t.Fatalf("%+v", out)
	}
}

func TestLibrary(t *testing.T) {
	ctx := context.Background()
	user, project := t.TempDir(), filepath.Join(t.TempDir(), "absent")
	lib := New(user, project)
	if got, err := lib.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("missing dirs hold nothing: %v %v", got, err)
	}
	saved, err := lib.Save(ctx, domain.Prompt{Name: "coder", Description: "user one", Body: "u"})
	if err != nil || saved.Path != filepath.Join(user, "coder.md") {
		t.Fatalf("%+v %v", saved, err)
	}
	if _, err := lib.Save(ctx, domain.Prompt{Name: "coder", Scope: domain.ScopeProject, Body: "p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Save(ctx, domain.Prompt{Name: "alpha", Body: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := lib.List(ctx)
	if err != nil || len(got) != 2 || got[0].Name != "alpha" || got[1].Body != "p" || got[1].Scope != domain.ScopeProject {
		t.Fatalf("project wins, sorted, other files skipped: %+v %v", got, err)
	}
	if err := lib.Delete(ctx, "coder", domain.ScopeProject); err != nil {
		t.Fatal(err)
	}
	if got, _ := lib.List(ctx); got[1].Body != "u" {
		t.Fatalf("deleting the project prompt shows the user one: %+v", got)
	}
	if err := lib.Delete(ctx, "coder", domain.ScopeProject); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	for _, bad := range []domain.PromptName{"", "../x", ".hidden", "a b"} {
		if _, err := lib.Save(ctx, domain.Prompt{Name: bad}); !errors.Is(err, ErrBadName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := New(user, "").Save(ctx, domain.Prompt{Name: "x", Scope: domain.ScopeProject}); !errors.Is(err, ErrNoProject) {
		t.Fatalf("no project dir: %v", err)
	}
}
