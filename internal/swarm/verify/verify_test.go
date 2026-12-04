package verify

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/registry"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/plan"
	"github.com/captainyugi00/wandersim-cli/internal/swarm/tools"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// runner fakes the shell: commands in fail exit non-zero.
type runner struct {
	mu   sync.Mutex
	ran  []string
	fail map[string]bool
}

func (r *runner) Run(_ context.Context, _ domain.AgentID, _, cmd string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, cmd)
	if r.fail[cmd] {
		return "boom", errors.New("exit status 1")
	}
	return "ok", nil
}

// stater fakes the workspace: only the listed paths exist.
type stater map[string]bool

func (s stater) Stat(rel string) (fs.FileInfo, error) {
	if s[rel] {
		return nil, nil
	}
	return nil, fs.ErrNotExist
}

func suite(t *testing.T, r Runner) *Suite {
	t.Helper()
	d, err := LoadDefaults(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	vs := append(Commands(config.Defaults().Swarm.Verify, r), FileExists(stater{"go.mod": true}), DiffScope())
	s, err := NewSuite(d, vs...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCategoriesComposeChecks(t *testing.T) {
	s := suite(t, &runner{})
	names := func(cs []plan.Check) string {
		out := make([]string, 0, len(cs))
		for _, c := range cs {
			out = append(out, string(c.Verifier))
		}
		return strings.Join(out, ",")
	}
	for c, want := range map[plan.Category]string{
		plan.Explore:   "",
		plan.Design:    "",
		plan.Implement: "diff-scope",
		plan.Test:      "diff-scope",
		plan.Verify:    "build,lint,test",
		plan.Document:  "diff-scope",
	} {
		if got := names(s.Checks(plan.Step{Category: c})); got != want {
			t.Errorf("%s: checks %q, want %q", c, got, want)
		}
	}
	extra := plan.Step{Category: plan.Implement, Checks: []plan.Check{
		{Verifier: DiffScopeName}, {Verifier: FileExistsName, Args: []string{"a"}}, {Verifier: "test"},
	}}
	if got := names(s.Checks(extra)); got != "diff-scope,file-exists,test" {
		t.Errorf("step checks %q: defaults first, repeats dropped", got)
	}
	if got := len(s.Names()); got != 5 {
		t.Errorf("%d verifiers registered", got)
	}
}

func TestSuiteVerify(t *testing.T) {
	r := &runner{fail: map[string]bool{"go vet ./...": true}}
	s := suite(t, r)
	rep, err := s.Verify(context.Background(), Target{Step: plan.Step{Category: plan.Verify}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed() || len(rep.Verdicts) != 3 || len(rep.Failures()) != 1 {
		t.Fatalf("report %+v", rep)
	}
	if got := rep.Summary(); !strings.HasPrefix(got, "lint: boom") || !strings.Contains(got, "exit status 1") {
		t.Fatalf("summary %q", got)
	}
	if strings.Join(r.ran, ";") != "go build ./...;go vet ./...;go test ./..." {
		t.Fatalf("ran %v", r.ran)
	}

	narrowed := Target{Step: plan.Step{Category: plan.Explore, Checks: []plan.Check{{Verifier: "test", Args: []string{"go", "test", "./x"}}}}}
	if rep, _ := s.Verify(context.Background(), narrowed); !rep.Passed() || r.ran[len(r.ran)-1] != "go test ./x" {
		t.Fatalf("args should replace the command: %v, %+v", r.ran, rep)
	}
}

func TestSuiteStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &runner{}
	rep, err := suite(t, r).Verify(ctx, Target{Step: plan.Step{Category: plan.Verify}})
	if !errors.Is(err, context.Canceled) || len(rep.Verdicts) != 0 || len(r.ran) != 0 {
		t.Fatalf("err %v, report %+v, ran %v", err, rep, r.ran)
	}
}

func TestUnknownVerifiers(t *testing.T) {
	if _, err := NewSuite(Defaults{plan.Test: {{Verifier: "nope"}}}, DiffScope()); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown default accepted: %v", err)
	}
	if _, err := NewSuite(nil, DiffScope(), DiffScope()); !errors.Is(err, registry.ErrDuplicate) {
		t.Fatalf("duplicate verifier accepted: %v", err)
	}
	s := suite(t, &runner{})
	bad := plan.Plan{Layers: []plan.Layer{{Steps: []plan.Step{{ID: "a", Checks: []plan.Check{{Verifier: "ghost"}}}}}}}
	if err := s.Validate(bad); !errors.Is(err, ErrUnknown) {
		t.Fatalf("validate: %v", err)
	}
	rep, err := s.Verify(context.Background(), Target{Step: bad.Layers[0].Steps[0]})
	if err != nil || rep.Passed() {
		t.Fatalf("an unknown check must fail: %+v %v", rep, err)
	}
}

func TestFileExists(t *testing.T) {
	v := FileExists(stater{"go.mod": true})
	if got := v.Verify(context.Background(), Target{}, []string{"go.mod"}); !got.Passed {
		t.Fatalf("existing file failed: %+v", got)
	}
	got := v.Verify(context.Background(), Target{}, []string{"go.mod", "a.go", "b.go"})
	if got.Passed || !strings.Contains(got.Detail, "a.go, b.go") {
		t.Fatalf("verdict %+v", got)
	}
}

// TestFileExistsInCheckout looks in the agent's checkout, not the
// shared workspace, and never outside the checkout.
func TestFileExistsInCheckout(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "new.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := FileExists(stater{"go.mod": true})
	if got := v.Verify(context.Background(), Target{Dir: dir}, []string{"new.go"}); !got.Passed {
		t.Fatalf("file in the checkout failed: %+v", got)
	}
	for _, p := range []string{"go.mod", "../new.go"} {
		if got := v.Verify(context.Background(), Target{Dir: dir}, []string{p}); got.Passed {
			t.Fatalf("%s passed outside the checkout", p)
		}
	}
}

func TestDiffScope(t *testing.T) {
	v := DiffScope()
	for name, tc := range map[string]struct {
		scope, args, changed []string
		pass                 bool
	}{
		"unbounded":   {nil, nil, []string{"anything.go"}, true},
		"inside":      {[]string{"docs/**"}, nil, []string{"docs/a.md", "docs/x/b.md"}, true},
		"outside":     {[]string{"docs/**"}, nil, []string{"docs/a.md", "main.go"}, false},
		"args extend": {[]string{"docs/**"}, []string{"*.go"}, []string{"docs/a.md", "main.go"}, true},
		"nothing":     {[]string{"docs/**"}, nil, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			got := v.Verify(context.Background(), Target{Step: plan.Step{Scope: tc.scope}, Changed: tc.changed}, tc.args)
			if got.Passed != tc.pass {
				t.Fatalf("verdict %+v", got)
			}
			if !got.Passed && !strings.Contains(got.Detail, "main.go") {
				t.Fatalf("detail %q should name the stray path", got.Detail)
			}
		})
	}
}

func TestLoadDefaultsRejectsUnknownCategory(t *testing.T) {
	bad := fstest.MapFS{DefaultsFile: {Data: []byte(`{"nap": []}`)}}
	if _, err := LoadDefaults(bad); err == nil {
		t.Fatal("unknown category accepted")
	}
}

type slots struct{}

func (slots) Acquire(context.Context, governor.Class, int64) (governor.Release, error) {
	return func() {}, nil
}

// TestShellRunner runs real commands through the shell tool.
func TestShellRunner(t *testing.T) {
	cfg := config.Defaults().Tools
	cfg.ShellTimeout = config.Duration(time.Minute)
	shared, own := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(own, "mine"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := ShellRunner(func(dir string) tools.Tool {
		if dir == "" {
			dir = shared
		}
		return tools.Shell(dir, slots{}, cfg, nil, tools.Host{Argv: cfg.ShellFor(runtime.GOOS)})
	})
	v := Commands(map[string]string{"build": "echo built"}, r)[0]
	if got := v.Verify(context.Background(), Target{Agent: "a"}, nil); !got.Passed {
		t.Fatalf("echo failed: %+v", got)
	}
	// "mine" exists only in the agent's checkout.
	if got := v.Verify(context.Background(), Target{Agent: "a", Dir: own}, []string{"cat mine"}); !got.Passed {
		t.Fatalf("command did not run in the checkout: %+v", got)
	}
	if got := v.Verify(context.Background(), Target{Agent: "a"}, []string{"cat mine"}); got.Passed {
		t.Fatal("command ran in the checkout without one")
	}
	if got := v.Verify(context.Background(), Target{Agent: "a"}, []string{"exit 3"}); got.Passed {
		t.Fatalf("exit 3 passed: %+v", got)
	}
}
