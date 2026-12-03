package sysprompt

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// memLib is an in-memory library: one map per scope.
type memLib struct {
	scopes [2]map[domain.PromptName]domain.Prompt
}

func newMemLib(ps ...domain.Prompt) *memLib {
	l := &memLib{}
	for i := range l.scopes {
		l.scopes[i] = map[domain.PromptName]domain.Prompt{}
	}
	for _, p := range ps {
		l.scopes[p.Scope][p.Name] = p
	}
	return l
}

func (l *memLib) List(context.Context) ([]domain.Prompt, error) {
	by := map[domain.PromptName]domain.Prompt{}
	for _, s := range l.scopes {
		for n, p := range s {
			by[n] = p
		}
	}
	out := make([]domain.Prompt, 0, len(by))
	for _, p := range by {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b domain.Prompt) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (l *memLib) Save(_ context.Context, p domain.Prompt) (domain.Prompt, error) {
	p.Path = string(p.Name) + ".md"
	l.scopes[p.Scope][p.Name] = p
	return p, nil
}

func (l *memLib) Delete(_ context.Context, n domain.PromptName, s domain.PromptScope) error {
	delete(l.scopes[s], n)
	return nil
}

// saver records patches and fails on demand.
type saver struct {
	saved map[string]any
	fail  bool
}

var errDisk = errors.New("disk full")

func (s *saver) Patch(key string, v any) error {
	if s.fail {
		return errDisk
	}
	s.saved[key] = v
	return nil
}

func book(t *testing.T, cfg config.Prompts, ps ...domain.Prompt) (*Book, *saver) {
	t.Helper()
	s := &saver{saved: map[string]any{}}
	b := New(newMemLib(ps...), s, cfg)
	if err := b.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	return b, s
}

func TestResolve(t *testing.T) {
	b, _ := book(t, config.Prompts{
		Default: "base",
		Assign:  map[domain.ModelID]domain.PromptName{"glm": "coder", "kimi": "gone"},
	}, domain.Prompt{Name: "base", Body: "B"}, domain.Prompt{Name: "coder", Body: "C"})
	tests := []struct {
		model domain.ModelID
		want  string
	}{
		{"glm", "C"},
		{"deepseek", "B"},
		{"kimi", ""},
	}
	for _, tt := range tests {
		if got := b.System(tt.model); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.model, got, tt.want)
		}
	}
}

func TestAssignAndDefault(t *testing.T) {
	b, s := book(t, config.Prompts{}, domain.Prompt{Name: "coder", Body: "C"})
	if err := b.Assign("glm", "nope"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown prompts are refused: %v", err)
	}
	if err := b.Assign("glm", "coder"); err != nil || b.System("glm") != "C" || b.Assigned("glm") != "coder" {
		t.Fatal(err)
	}
	if got := s.saved[assignKey].(map[domain.ModelID]domain.PromptName); got["glm"] != "coder" {
		t.Fatalf("saved %v", got)
	}
	s.fail = true
	if err := b.Assign("glm", ""); !errors.Is(err, errDisk) || b.Assigned("glm") != "coder" {
		t.Fatal("a failed save changes nothing")
	}
	if err := b.SetDefault("coder"); !errors.Is(err, errDisk) || b.Default() != "" {
		t.Fatal("a failed save keeps the default")
	}
	s.fail = false
	if err := b.Assign("glm", ""); err != nil || b.System("glm") != "" {
		t.Fatal("empty takes the prompt away")
	}
	if err := b.SetDefault("coder"); err != nil || b.System("any") != "C" || s.saved[defaultKey] != domain.PromptName("coder") {
		t.Fatal(err)
	}
}

func TestWarnAndDismiss(t *testing.T) {
	b, s := book(t, config.Prompts{Dismissed: []domain.ModelID{"kimi"}}, domain.Prompt{Name: "coder", Body: "C"})
	if !b.Warn("glm") || b.Warn("kimi") {
		t.Fatal("warn unless dismissed")
	}
	if err := b.Assign("glm", "coder"); err != nil || b.Warn("glm") {
		t.Fatal("a prompt ends the warning")
	}
	s.fail = true
	if err := b.Dismiss("deepseek"); !errors.Is(err, errDisk) || !b.Warn("deepseek") {
		t.Fatal("a failed save keeps warning")
	}
	s.fail = false
	if err := b.Dismiss("deepseek"); err != nil || b.Warn("deepseek") {
		t.Fatal(err)
	}
	if got := s.saved[dismissedKey].([]domain.ModelID); !slices.Equal(got, []domain.ModelID{"kimi", "deepseek"}) {
		t.Fatalf("saved %v", got)
	}
	if err := b.Dismiss("deepseek"); err != nil {
		t.Fatal("dismissing twice is a no-op")
	}
}

func TestCreateAndDelete(t *testing.T) {
	ctx := context.Background()
	b, s := book(t, config.Prompts{Default: "shared", Assign: map[domain.ModelID]domain.PromptName{"glm": "shared"}},
		domain.Prompt{Name: "shared", Body: "user"},
		domain.Prompt{Name: "shared", Body: "project", Scope: domain.ScopeProject})
	if _, err := b.Create(ctx, "bad name", ""); !errors.Is(err, ErrBadName) {
		t.Fatal(err)
	}
	if _, err := b.Create(ctx, "shared", ""); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	p, err := b.Create(ctx, "fresh", "body")
	if err != nil || p.Path != "fresh.md" || p.Scope != domain.ScopeUser || len(b.Prompts()) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := b.Delete(ctx, "shared"); err != nil || b.System("glm") != "user" {
		t.Fatalf("the project copy goes first, the user's shows through: %v", err)
	}
	if err := b.Delete(ctx, "shared"); err != nil || b.Assigned("glm") != "" || b.Default() != "" {
		t.Fatalf("the last copy takes its assignments with it: %v", err)
	}
	if len(s.saved) != 2 {
		t.Fatalf("both settings saved: %v", s.saved)
	}
	if err := b.Delete(ctx, "shared"); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
}
