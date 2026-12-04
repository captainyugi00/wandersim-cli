package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/fsbroker"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type free struct{}

func (free) Acquire(context.Context, governor.Class, int64) (governor.Release, error) {
	return func() {}, nil
}

func (free) Reserve(context.Context, int64) (governor.Release, error) { return func() {}, nil }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(0, 0) }

// workspace lays out files under a temp root.
func workspace(t *testing.T, files map[string]string) (string, *fsbroker.Broker) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Defaults()
	br, err := fsbroker.Open(fsbroker.Options{
		Root: dir, MaxReadSize: int64(cfg.Files.MaxReadSize), LockStripes: 4, Rationer: free{}, Clock: clock{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close() })
	return dir, br
}

var tree = map[string]string{
	"README.md":            "# demo\nline two\nline three\n",
	"main.go":              "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n",
	"internal/a/a.go":      "package a\n\nconst Name = \"a\"\n",
	"internal/a/b/b.go":    "package b\n\nconst Name = \"b\"\n",
	"node_modules/x/x.go":  "package x // Name\n",
	"bin/blob":             "\x00\x01Name",
	"docs/notes.txt":       "Name Name\n",
	"internal/a/a_test.go": "package a\n",
}

func set(t *testing.T, dir string, br *fsbroker.Broker, cfg config.Tools) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(cat, everyTool(t, br, dir, cfg)...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// everyTool is the full toolset over br, with the runtime faked and a
// fake browser.
func everyTool(t *testing.T, br *fsbroker.Broker, dir string, cfg config.Tools) []Tool {
	t.Helper()
	rt, _, _, _ := selfRuntime(t)
	scripts, err := LoadBrowserScripts(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	browser := Browser(BrowserOptions{Browser: newFakeBrowser(scripts), Slots: free{}, Scripts: scripts, Config: config.Defaults().Browser})
	all := append(append(append(Files(br, cfg), Shell(dir, free{}, cfg, nil, nativeHost(t, cfg))), Self(rt)...), browser...)
	return append(all, Spawn(&fakeSpawner{})...)
}

func call(t *testing.T, s *Set, name domain.ToolName, args any) domain.ToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return s.For("main").Run(context.Background(), domain.ToolCall{ID: "c", Name: name, Args: raw})
}

type obj = map[string]any

func TestReadTools(t *testing.T) {
	dir, br := workspace(t, tree)
	cfg := config.Defaults().Tools
	cfg.ReadMaxLines = 2
	cfg.GrepMaxMatches = 2
	s := set(t, dir, br, cfg)
	tests := []struct {
		name   string
		tool   domain.ToolName
		args   obj
		want   []string
		absent []string
		fails  bool
	}{
		{"read numbers lines and caps", "read_file", obj{"path": "README.md"}, []string{"     1\t# demo", "     2\tline two", "continue with offset 3"}, []string{"line three"}, false},
		{"read from offset", "read_file", obj{"path": "README.md", "offset": 3}, []string{"     3\tline three"}, []string{"more lines"}, false},
		{"read refuses escapes", "read_file", obj{"path": "../secret"}, []string{ErrOutside.Error()}, nil, true},
		{"read refuses absolute", "read_file", obj{"path": "/etc/passwd"}, []string{ErrOutside.Error()}, nil, true},
		{"read refuses binary", "read_file", obj{"path": "bin/blob"}, []string{ErrBinary.Error()}, nil, true},
		{"read rejects unknown args", "read_file", obj{"path": "README.md", "bogus": 1}, []string{"invalid arguments"}, nil, true},
		{"list marks dirs", "list_dir", obj{}, []string{"internal/", "README.md"}, nil, false},
		{"glob doublestar", "glob", obj{"pattern": "internal/**/*.go"}, []string{"internal/a/a.go", "internal/a/b/b.go", "internal/a/a_test.go"}, []string{"main.go", "node_modules"}, false},
		{"glob skips dirs", "glob", obj{"pattern": "**/*.go"}, []string{"main.go"}, []string{"node_modules"}, false},
		{"grep caps and skips", "grep", obj{"pattern": "Name"}, []string{"stopped at 2 matches"}, []string{"node_modules", "bin/blob"}, false},
		{"grep by glob", "grep", obj{"pattern": "Name", "glob": "**/b.go"}, []string{"internal/a/b/b.go:3: const Name = \"b\""}, []string{"a.go"}, false},
		{"grep under path", "grep", obj{"pattern": "Name", "path": "docs"}, []string{"docs/notes.txt:1: Name Name"}, nil, false},
		{"grep no matches", "grep", obj{"pattern": "zzz"}, []string{"(no matches)"}, nil, false},
		{"grep bad regexp", "grep", obj{"pattern": "("}, []string{"invalid arguments"}, nil, true},
		{"unknown tool", "nope", obj{}, []string{"unknown tool"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, s, tt.tool, tt.args)
			if res.IsError != tt.fails {
				t.Fatalf("IsError = %v: %s", res.IsError, res.Content)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.Content, w) {
					t.Errorf("missing %q in:\n%s", w, res.Content)
				}
			}
			for _, a := range tt.absent {
				if strings.Contains(res.Content, a) {
					t.Errorf("unexpected %q in:\n%s", a, res.Content)
				}
			}
		})
	}
}

func TestWriteTools(t *testing.T) {
	dir, br := workspace(t, tree)
	s := set(t, dir, br, config.Defaults().Tools)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if res := call(t, s, "write_file", obj{"path": "new/dir/f.txt", "content": "hello"}); res.IsError || read("new/dir/f.txt") != "hello" {
		t.Fatalf("write: %+v", res)
	}
	if res := call(t, s, "write_file", obj{"path": "../out.txt", "content": "x"}); !res.IsError {
		t.Fatal("write must stay in the workspace")
	}
	if res := call(t, s, "edit_file", obj{"path": "main.go", "old": "\"hi\"", "new": "\"bye\""}); res.IsError || !strings.Contains(read("main.go"), "bye") {
		t.Fatalf("edit: %+v", res)
	}
	if res := call(t, s, "edit_file", obj{"path": "docs/notes.txt", "old": "Name", "new": "X"}); !res.IsError || !strings.Contains(res.Content, "2 times") {
		t.Fatalf("ambiguous edit must fail: %+v", res)
	}
	if res := call(t, s, "edit_file", obj{"path": "main.go", "old": "absent", "new": "X"}); !res.IsError || !strings.Contains(res.Content, ErrNotFound.Error()) {
		t.Fatalf("missing text must fail: %+v", res)
	}
}

func TestShell(t *testing.T) {
	dir, br := workspace(t, tree)
	cfg := config.Defaults().Tools
	cfg.ShellMaxOutput = 16
	s := set(t, dir, br, cfg)
	if res := call(t, s, "shell", obj{"command": "echo hello"}); res.IsError || !strings.Contains(res.Content, "hello") {
		t.Fatalf("echo: %+v", res)
	}
	if res := call(t, s, "shell", obj{"command": "exit 3"}); !res.IsError || !strings.Contains(res.Content, "3") {
		t.Fatalf("exit status must fail: %+v", res)
	}
	long := "echo " + strings.Repeat("x", 64)
	if res := call(t, s, "shell", obj{"command": long}); !strings.Contains(res.Content, "bytes of output dropped") {
		t.Fatalf("output must be capped: %+v", res)
	}
	sleep := "sleep 5"
	if runtime.GOOS == "windows" {
		sleep = "Start-Sleep -Seconds 5"
	}
	start := time.Now()
	res := call(t, s, "shell", obj{"command": sleep, "timeout_seconds": 1})
	if !res.IsError || !strings.Contains(res.Content, ErrTimedOut.Error()) || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout: %+v after %s", res, time.Since(start))
	}
	if res := call(t, s, "shell", obj{"command": " "}); !res.IsError {
		t.Fatal("empty command must fail")
	}
}

func TestSetPairsCatalogue(t *testing.T) {
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSet(cat); !errors.Is(err, ErrNoImpl) {
		t.Fatalf("entries need tools: %v", err)
	}
	stray := tool[struct{}]{name: "stray"}
	if _, err := NewSet(Catalogue{}, stray); !errors.Is(err, ErrNoEntry) {
		t.Fatalf("tools need entries: %v", err)
	}
	_, br := workspace(t, nil)
	s, err := NewSet(cat, everyTool(t, br, ".", config.Defaults().Tools)...)
	if err != nil {
		t.Fatal(err)
	}
	specs := s.For("a").Specs()
	if len(specs) != len(cat) || specs[0].Name != "agent" {
		t.Fatalf("specs sorted by name: %+v", specs)
	}
	for _, sp := range specs {
		if sp.Effect != cat[sp.Name].Effect || !json.Valid(sp.Schema) {
			t.Fatalf("spec %s", sp.Name)
		}
	}
}

func TestMatchGlob(t *testing.T) {
	tests := []struct {
		pattern, name string
		want          bool
	}{
		{"*.go", "main.go", true},
		{"*.go", "a/main.go", false},
		{"**/*.go", "main.go", true},
		{"**/*.go", "a/b/c.go", true},
		{"a/**", "a/b/c", true},
		{"a/**/c", "a/c", true},
		{"a/**/c", "a/x/y/c", true},
		{"a/**/c", "a/x/y/d", false},
		{"[", "x", false},
	}
	for _, tt := range tests {
		if got := MatchGlob(tt.pattern, tt.name); got != tt.want {
			t.Errorf("MatchGlob(%q, %q) = %v", tt.pattern, tt.name, got)
		}
	}
}
