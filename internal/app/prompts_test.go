package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// TestPromptAssignmentPersists assigns a project prompt to a model and
// starts again from the settings file: the model keeps its prompt.
func TestPromptAssignmentPersists(t *testing.T) {
	ctx := context.Background()
	d := testDirs(t)
	cfg := config.Defaults()
	dir := filepath.Join(d.Workspace, filepath.FromSlash(cfg.Prompts.ProjectDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "coder.md"), []byte("---\ndescription: d\n---\nWrite tests first.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := newBook(ctx, cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Assign("glm-5.3-abliterated", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := book.Create(ctx, "mine", "Be brief."); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d.State, cfg.Prompts.Dir, "mine.md")); err != nil {
		t.Fatalf("new prompts go to the user's library: %v", err)
	}

	again, err := config.Load(config.File{Path: d.Settings})
	if err != nil {
		t.Fatal(err)
	}
	book, err = newBook(ctx, again, d)
	if err != nil {
		t.Fatal(err)
	}
	if got := book.System("glm-5.3-abliterated"); got != "Write tests first." {
		t.Fatalf("the assignment survives a restart: %q", got)
	}
	if book.System("kimi-k3-uncensored") != "" {
		t.Fatal("other models are untouched")
	}
}

func TestEditorChoice(t *testing.T) {
	cfg := config.Defaults().Prompts
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }
	if got := editor(cfg, getenv); len(got) == 0 {
		t.Fatal("the configured editor is the fallback")
	}
	env["EDITOR"] = "nano -w"
	if got := editor(cfg, getenv); !slices.Equal(got, []string{"nano", "-w"}) {
		t.Fatal(got)
	}
	env["VISUAL"] = "code --wait"
	if got := editor(cfg, getenv); !slices.Equal(got, []string{"code", "--wait"}) {
		t.Fatal(got)
	}
}
