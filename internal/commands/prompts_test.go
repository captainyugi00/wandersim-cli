package commands

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

// library is an in-memory PromptHost.
type library struct {
	prompts   []domain.Prompt
	assign    map[domain.ModelID]domain.PromptName
	def       domain.PromptName
	model     domain.ModelID
	reloads   int
	dismissed []domain.ModelID
}

func (l *library) Dismiss(m domain.ModelID) error {
	l.dismissed = append(l.dismissed, m)
	return nil
}

func (l *library) Reload(context.Context) error                { l.reloads++; return nil }
func (l *library) Prompts() []domain.Prompt                    { return l.prompts }
func (l *library) Model() domain.Model                         { return domain.Model{ID: l.model} }
func (l *library) Default() domain.PromptName                  { return l.def }
func (l *library) Assigned(m domain.ModelID) domain.PromptName { return l.assign[m] }

func (l *library) Find(n domain.PromptName) (domain.Prompt, bool) {
	i := slices.IndexFunc(l.prompts, func(p domain.Prompt) bool { return p.Name == n })
	if i < 0 {
		return domain.Prompt{}, false
	}
	return l.prompts[i], true
}

func (l *library) For(m domain.ModelID) (domain.Prompt, bool) {
	n, ok := l.assign[m]
	if !ok {
		n = l.def
	}
	return l.Find(n)
}

var errNoPrompt = errors.New("no such prompt")

func (l *library) Assign(m domain.ModelID, n domain.PromptName) error {
	if _, ok := l.Find(n); n != "" && !ok {
		return errNoPrompt
	}
	if n == "" {
		delete(l.assign, m)
		return nil
	}
	l.assign[m] = n
	return nil
}

func (l *library) SetDefault(n domain.PromptName) error { l.def = n; return nil }

func (l *library) Create(_ context.Context, n domain.PromptName, body string) (domain.Prompt, error) {
	p := domain.Prompt{Name: n, Body: body, Path: "/lib/" + string(n) + ".md"}
	l.prompts = append(l.prompts, p)
	return p, nil
}

func (l *library) Delete(_ context.Context, n domain.PromptName) error {
	l.prompts = slices.DeleteFunc(l.prompts, func(p domain.Prompt) bool { return p.Name == n })
	return nil
}

func testLibrary() *library {
	return &library{
		model:  "glm-5.4",
		def:    "base",
		assign: map[domain.ModelID]domain.PromptName{"glm-5.4": "coder"},
		prompts: []domain.Prompt{
			{Name: "base", Description: "plain and short", Body: "Be brief.", Path: "/lib/base.md"},
			{
				Name: "coder", Description: "careful engineer", Scope: domain.ScopeProject, Path: "/p/coder.md",
				Body: "You are a careful engineer.\nRead before you write.\nRun the tests.\nKeep diffs small.",
			},
			{Name: "reviewer", Description: "strict reviewer", Body: "Review.", Path: "/lib/reviewer.md"},
		},
	}
}

func promptsSet(t *testing.T, l *library) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, PromptsName), Prompts(l, PromptBrowser{Rows: 12, Preview: 3, Where: "~/.wandersim/prompts"}))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPromptsView(t *testing.T) {
	l := testLibrary()
	v := mustRun(t, promptsSet(t, l), "/prompts").(Open).View
	nav(v, NavDown)
	golden.Assert(t, "prompts_list", render(t, v))

	nav(v, NavDown, NavSelect)
	if l.assign["glm-5.4"] != "reviewer" || !strings.Contains(render(t, v), "glm-5.4 now runs reviewer") {
		t.Fatalf("enter assigns:\n%s", render(t, v))
	}
	nav(v, NavSelect)
	if _, ok := l.assign["glm-5.4"]; ok || !strings.Contains(render(t, v), "glm-5.4 runs base, the default") {
		t.Fatalf("enter again clears, and the default shows:\n%s", render(t, v))
	}
	v.Type("zzz")
	if !strings.Contains(render(t, v), `no prompt matches "zzz"`) {
		t.Fatal(render(t, v))
	}
	if _, done := v.Nav(context.Background(), NavSelect); done {
		t.Fatal("selecting nothing keeps the view open")
	}
	l.def = ""
	if !strings.Contains(render(t, v), "glm-5.4 has no system prompt") {
		t.Fatal(render(t, v))
	}
	if out, done := v.Nav(context.Background(), NavCancel); !done || out != (None{}) {
		t.Fatal("esc closes")
	}
	empty := &library{model: "m", assign: map[domain.ModelID]domain.PromptName{}}
	if s := render(t, mustRun(t, promptsSet(t, empty), "/prompts").(Open).View); !strings.Contains(s, "no prompts yet") {
		t.Fatal(s)
	}
}

func TestPromptsActions(t *testing.T) {
	ctx := context.Background()
	l := testLibrary()
	s := promptsSet(t, l)
	tests := []struct {
		in   string
		tone kit.Tone
		text string
	}{
		{"/prompts assign reviewer", kit.ToneSuccess, "glm-5.4 now runs reviewer"},
		{"/prompts assign nope", kit.ToneDanger, "no such prompt"},
		{"/prompts assign", kit.ToneMuted, "glm-5.4 has no prompt of its own now"},
		{"/prompts default reviewer", kit.ToneSuccess, "reviewer is the default prompt"},
		{"/prompts default", kit.ToneMuted, "no default prompt"},
		{"/prompts edit", kit.ToneDanger, "/prompts edit needs a prompt name"},
		{"/prompts edit nope", kit.ToneDanger, "no prompt is called nope"},
		{"/prompts delete base", kit.ToneMuted, "base deleted"},
		{"/prompts dismiss", kit.ToneMuted, "no more warnings that glm-5.4 has no system prompt"},
	}
	for _, tt := range tests {
		n, ok := mustRun(t, s, tt.in).(Notice)
		if !ok || n.Tone != tt.tone || n.Text != tt.text {
			t.Errorf("%s: %+v", tt.in, n)
		}
	}
	if _, ok := l.Find("base"); ok {
		t.Fatal("delete removes the prompt")
	}
	if !slices.Equal(l.dismissed, []domain.ModelID{"glm-5.4"}) {
		t.Fatalf("dismiss is for the current model: %v", l.dismissed)
	}

	e, ok := mustRun(t, s, "/prompts new tester").(Edit)
	if !ok || e.Path != "/lib/tester.md" {
		t.Fatalf("new opens the editor: %+v", e)
	}
	if p, _ := l.Find("tester"); !strings.Contains(p.Body, "Describe how the agent") {
		t.Fatalf("new starts from the template: %q", p.Body)
	}
	before := l.reloads
	if n, ok := e.Then(ctx, nil).(Notice); !ok || n.Tone != kit.ToneSuccess || l.reloads != before+1 {
		t.Fatalf("after the editor the library is reread: %+v", n)
	}
	if n, ok := e.Then(ctx, errNoPrompt).(Notice); !ok || n.Tone != kit.ToneDanger {
		t.Fatalf("an editor failure is shown: %+v", n)
	}
	if e, ok := mustRun(t, s, "/prompts edit coder").(Edit); !ok || e.Path != "/p/coder.md" {
		t.Fatalf("edit opens the prompt's own file: %+v", e)
	}
}
