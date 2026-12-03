package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/teaexec"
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

// TestNoPromptAlerts starts a shell where the model has no system
// prompt: a banner names the model, and the agent's first reply (and
// only the first) says so too. Dismissing the warning hides the banner.
func TestNoPromptAlerts(t *testing.T) {
	cfg := config.Defaults()
	cfg.UI.Animations = false
	cfg.Mock.TokenDelay = config.Duration(time.Microsecond)
	sh, err := newShell(context.Background(), cfg, testDirs(t))
	if err != nil {
		t.Fatal(err)
	}
	defer sh.close()
	m := sh.model
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 60})
	screen := func() string { return ansi.Strip(m.View().Content) }
	const banner = "has no system prompt · /prompts"
	if !strings.Contains(screen(), banner) {
		t.Fatalf("banner on start:\n%s", screen())
	}
	r := teaexec.New(t, m, nil)
	send := func(text string) {
		for _, c := range text {
			m.Update(tea.KeyPressMsg(tea.Key{Code: c, Text: string(c)}))
		}
		r.Send(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), nil)
	}
	send("hello")
	send("hello again")
	if got := strings.Count(screen(), "Heads up:"); got != 1 {
		t.Fatalf("the first reply mentions it, once (%d):\n%s", got, screen())
	}
	send("/prompts dismiss")
	if strings.Contains(screen(), banner) {
		t.Fatalf("dismissed:\n%s", screen())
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
