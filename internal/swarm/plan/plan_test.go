package plan

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/charmbracelet/x/ansi"
	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/kittest"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func step(id string, c Category, deps ...string) Step {
	s := Step{ID: domain.StepID(id), Category: c, Brief: "do " + id}
	for _, d := range deps {
		s.Deps = append(s.Deps, domain.StepID(d))
	}
	return s
}

// ids lists each layer's step IDs.
func ids(p Plan) [][]string {
	out := make([][]string, 0, len(p.Layers))
	for _, l := range p.Layers {
		row := make([]string, 0, len(l.Steps))
		for _, s := range l.Steps {
			row = append(row, string(s.ID))
		}
		out = append(out, row)
	}
	return out
}

func TestBuildLayersByDepth(t *testing.T) {
	p, err := Build("task", []Step{
		step("docs", Document, "edit"),
		step("survey", Explore),
		step("edit", Implement, "survey", "survey"),
		step("test", Test, "survey"),
		step("check", Verify, "edit", "test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"survey"}, {"edit", "test"}, {"docs", "check"}}
	if got := ids(p); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("layers %v, want %v", got, want)
	}
	if p.Layers[2].ID != "layer-3" || p.Steps() != 5 || p.Task != "task" {
		t.Fatalf("plan %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("built plan does not validate: %v", err)
	}
}

func TestBuildRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		steps []Step
		want  error
	}{
		"empty":        {nil, ErrEmpty},
		"no id":        {[]Step{{Category: Explore, Brief: "x"}}, ErrNoID},
		"no brief":     {[]Step{{ID: "a", Category: Explore}}, ErrNoBrief},
		"bad category": {[]Step{{ID: "a", Category: Category(99), Brief: "x"}}, ErrCategory},
		"duplicate":    {[]Step{step("a", Explore), step("a", Design)}, ErrDuplicate},
		"unknown dep":  {[]Step{step("a", Explore, "ghost")}, ErrUnknownDep},
		"self cycle":   {[]Step{step("a", Explore, "a")}, ErrCycle},
		"cycle": {[]Step{
			step("root", Explore), step("a", Design, "root", "c"), step("b", Implement, "a"), step("c", Test, "b"),
		}, ErrCycle},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Build("t", tc.steps); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCycleErrorNamesSteps(t *testing.T) {
	_, err := Build("t", []Step{step("ok", Explore), step("a", Design, "b"), step("b", Design, "a")})
	if err == nil || !strings.Contains(err.Error(), "a, b") || strings.Contains(err.Error(), "ok") {
		t.Fatalf("err %v should name a and b only", err)
	}
}

func TestValidate(t *testing.T) {
	layer := func(steps ...Step) Layer { return Layer{Steps: steps} }
	for name, tc := range map[string]struct {
		p    Plan
		want error
	}{
		"ok":          {Plan{Layers: []Layer{layer(step("a", Explore)), layer(step("b", Design, "a"))}}, nil},
		"empty":       {Plan{}, ErrEmpty},
		"empty layer": {Plan{Layers: []Layer{layer(step("a", Explore)), layer()}}, ErrEmptyLayer},
		"same layer":  {Plan{Layers: []Layer{layer(step("a", Explore), step("b", Design, "a"))}}, ErrOrder},
		"later layer": {Plan{Layers: []Layer{layer(step("b", Design, "a")), layer(step("a", Explore))}}, ErrOrder},
		"unknown":     {Plan{Layers: []Layer{layer(step("b", Design, "zz"))}}, ErrUnknownDep},
		"duplicate":   {Plan{Layers: []Layer{layer(step("a", Explore), step("a", Explore))}}, ErrDuplicate},
		"bad step":    {Plan{Layers: []Layer{layer(Step{ID: "a", Category: Explore})}}, ErrNoBrief},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.p.Validate(); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCategoryText(t *testing.T) {
	for _, c := range Categories() {
		b, _ := c.MarshalText()
		var back Category
		if err := back.UnmarshalText(b); err != nil || back != c {
			t.Fatalf("%v round-trips to %v (%v)", c, back, err)
		}
	}
	if _, err := ParseCategory("nap"); err == nil {
		t.Fatal("unknown category parsed")
	}
}

func scripted(t *testing.T) *Scripted {
	t.Helper()
	s, err := LoadScripts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewScripted(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScriptedPicksAndFansOut(t *testing.T) {
	p := scripted(t)
	ctx := context.Background()
	small, err := p.Plan(ctx, Request{Task: "Refactor the session package"})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"survey"}, {"outline"}, {"edit", "cover"}, {"check", "notes"}}
	if got := ids(small); !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("layers %v, want %v", got, want)
	}

	for _, agents := range []int{6, 7, 11, 1000} {
		big, err := p.Plan(ctx, Request{Task: "fix the bug", Agents: agents})
		if err != nil {
			t.Fatal(err)
		}
		if big.Steps() != agents {
			t.Fatalf("%d agents: plan has %d steps", agents, big.Steps())
		}
		if err := big.Validate(); err != nil {
			t.Fatal(err)
		}
		check := big.Layers[len(big.Layers)-1].Steps[0]
		if check.ID != "check" || len(check.Deps) != agents-4 {
			t.Fatalf("%d agents: check depends on %d steps, want every edit and cover copy", agents, len(check.Deps))
		}
	}

	odd, _ := p.Plan(ctx, Request{Task: "fix it", Agents: 9})
	if got := ids(odd)[2]; !slices.Equal(got, []string{"edit.1", "edit.2", "edit.3", "cover.1", "cover.2"}) {
		t.Fatalf("fanned layer %v", got)
	}
	if b := odd.Layers[2].Steps[1].Brief; b != "make the change (2/3)" {
		t.Fatalf("copy brief %q", b)
	}

	fallback, _ := p.Plan(ctx, Request{Task: "what is this?"})
	if fallback.Steps() != 3 {
		t.Fatalf("fallback plan %v", ids(fallback))
	}
}

func TestScriptedHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := scripted(t).Plan(ctx, Request{Task: "fix"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestNewScriptedRejects(t *testing.T) {
	good := Template{Name: "f", Steps: []TemplateStep{{Step: step("a", Explore)}}}
	for name, tc := range map[string]struct {
		s    Scripts
		want error
	}{
		"no part":     {Scripts{Plans: []Template{good}}, ErrNoPart},
		"no fallback": {Scripts{Part: "%s %d %d", Plans: []Template{{Name: "x", Match: []string{"x"}, Steps: good.Steps}}}, ErrNoFallback},
		"cycle": {Scripts{Part: "%s %d %d", Plans: []Template{good, {Name: "c", Match: []string{"c"}, Steps: []TemplateStep{
			{Step: step("a", Explore, "b")}, {Step: step("b", Explore, "a")},
		}}}}, ErrCycle},
		"unknown dep": {Scripts{Part: "%s %d %d", Plans: []Template{{Name: "f", Steps: []TemplateStep{
			{Step: step("a", Explore, "ghost"), Fan: true},
		}}}}, ErrUnknownDep},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewScripted(tc.s); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	bad := fstest.MapFS{
		ScriptsFile: {Data: []byte(`{"part":"x","plans":[],"extra":1}`)},
		TextFile:    {Data: []byte(`{"layer":"l %d"}`)},
	}
	if _, err := LoadScripts(bad); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := LoadText(bad); !errors.Is(err, ErrText) {
		t.Fatalf("err %v, want ErrText", err)
	}
	if _, err := LoadText(fstest.MapFS{}); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestRenderGolden(t *testing.T) {
	text, err := LoadText(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	p, err := scripted(t).Plan(context.Background(), Request{Task: "fix the parser", Agents: 9})
	if err != nil {
		t.Fatal(err)
	}
	k := kittest.New(t, "mono")
	full := View{Text: text}.Render(k, p)
	golden.Assert(t, "plan_tree", ansi.Strip(full))

	mark := func(s Step) string {
		if s.Category == Implement {
			return "done"
		}
		return ""
	}
	capped := View{Text: text, Mark: mark, MaxPerLayer: 2}.Render(k, p)
	golden.Assert(t, "plan_tree_capped", ansi.Strip(capped))
}
