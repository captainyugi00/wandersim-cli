package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func TestDefaultsAreValid(t *testing.T) {
	c := Defaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("embedded defaults invalid: %v", err)
	}
	if c.UI.Theme != "mono" {
		t.Fatalf("default theme = %q, want mono (the live site's theme)", c.UI.Theme)
	}
}

func TestLayersOverrideOnlyPresentFields(t *testing.T) {
	user := Bytes{Label: "user", Data: []byte(`{"ui":{"theme":"forest"}}`)}
	project := Bytes{Label: "project", Data: []byte(`{"ui":{"fps":60}}`)}
	c, err := Load(user, project)
	if err != nil {
		t.Fatal(err)
	}
	d := Defaults()
	if c.UI.Theme != "forest" || c.UI.FPS != 60 {
		t.Fatalf("got theme=%q fps=%d", c.UI.Theme, c.UI.FPS)
	}
	if c.UI.CaretPeriod != d.UI.CaretPeriod || c.Runtime != d.Runtime {
		t.Fatal("fields not set by any layer must keep their defaults")
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	_, err := Load(Bytes{Label: "typo", Data: []byte(`{"ui":{"theem":"forest"}}`)})
	if err == nil {
		t.Fatal("expected unknown field error")
	}
}

func TestValidationReportsEveryField(t *testing.T) {
	_, err := Load(Bytes{Label: "bad", Data: []byte(`{"ui":{"fps":0},"runtime":{"workers":-1},"context":{"auto_compact_at":1.5}}`)})
	var fe FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want FieldError", err)
	}
	for _, path := range []string{"ui.fps", "runtime.workers", "context.auto_compact_at"} {
		if !containsPath(err, path) {
			t.Errorf("missing error for %s in %v", path, err)
		}
	}
}

func TestWorktreeMaxActiveFloor(t *testing.T) {
	for _, tc := range []struct {
		n, runs int
		ok      bool
	}{
		{0, 1, false},
		{1, 1, false},
		{minActiveWorktrees, 1, true},
		// Every run holds a worktree: the limit must leave one over.
		{4, 4, false},
		{5, 4, true},
	} {
		data := fmt.Appendf(nil, `{"worktree":{"max_active":%d},"swarm":{"max_runs":%d}}`, tc.n, tc.runs)
		_, err := Load(Bytes{Label: "x", Data: data})
		if (err == nil) != tc.ok {
			t.Fatalf("max_active=%d max_runs=%d: err = %v, want ok=%v", tc.n, tc.runs, err, tc.ok)
		}
		if err != nil && (!containsPath(err, "worktree.max_active") || !strings.Contains(err.Error(), "merged work")) {
			t.Fatalf("max_active=%d: %v must say why the floor exists", tc.n, err)
		}
	}
}

func TestBrowserPortRange(t *testing.T) {
	cases := map[string]string{
		"browser.ports.last": `{"browser":{"ports":{"first":9400,"last":70000}}}`,
		"browser.ports":      `{"browser":{"ports":{"first":9400,"last":9300}}}`,
	}
	for path, data := range cases {
		if _, err := Load(Bytes{Label: "bad", Data: []byte(data)}); !containsPath(err, path) {
			t.Errorf("missing error for %s in %v", path, err)
		}
	}
}

func TestSiteRulesAreHosts(t *testing.T) {
	cases := map[string]string{
		"permissions.allow_sites[1]": `{"permissions":{"allow_sites":["example.com","https://x.test/"]}}`,
		"permissions.deny_sites[0]":  `{"permissions":{"deny_sites":["Evil.Test"]}}`,
	}
	for path, data := range cases {
		if _, err := Load(Bytes{Label: "bad", Data: []byte(data)}); !containsPath(err, path) {
			t.Errorf("missing error for %s in %v", path, err)
		}
	}
	if _, err := Load(Bytes{Label: "ok", Data: []byte(`{"permissions":{"allow_sites":["docs.example.com","file:"]}}`)}); err != nil {
		t.Fatal(err)
	}
}

func containsPath(err error, path string) bool {
	var joined interface{ Unwrap() []error }
	if !errors.As(err, &joined) {
		return false
	}
	for _, e := range joined.Unwrap() {
		var fe FieldError
		if errors.As(e, &fe) && fe.Path == path {
			return true
		}
	}
	return false
}

func TestFileSource(t *testing.T) {
	dir := t.TempDir()
	missing := File{Path: filepath.Join(dir, "absent.json")}
	if b, err := missing.Read(); err != nil || b != nil {
		t.Fatalf("missing file: %v %v", b, err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"bus":{"subscriber_buffer":7}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(missing, File{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if c.Bus.SubscriberBuffer != 7 {
		t.Fatalf("buffer = %d", c.Bus.SubscriberBuffer)
	}
}

func TestEnvSource(t *testing.T) {
	env := Env{Environ: func() []string {
		return []string{
			"WANDERSIM_UI__THEME=ember",
			"WANDERSIM_UI__FPS=24",
			"WANDERSIM_UI__SHOW_THINKING=true",
			"WANDERSIM_RUNTIME__MEMORY_BUDGET=128MiB",
			"OTHER=ignored",
		}
	}}
	c, err := Load(env)
	if err != nil {
		t.Fatal(err)
	}
	if c.UI.Theme != "ember" || c.UI.FPS != 24 || !c.UI.ShowThinking || c.Runtime.MemoryBudget != 128*MiB {
		t.Fatalf("env not applied: %+v %v", c.UI, c.Runtime.MemoryBudget)
	}
}

func TestEnvSkipsTheAPIKey(t *testing.T) {
	env := Env{Environ: func() []string {
		return []string{
			"WANDERSIM_API_KEY=ws_secret", LiveTestEnv + "=1",
			"WANDERSIM_API__PROVIDER=mock", "WANDERSIM_API__MAX_CONCURRENT=3",
		}
	}}
	raw, err := env.Read()
	if err != nil || strings.Contains(string(raw), "ws_secret") {
		t.Fatalf("key reached the config: %s %v", raw, err)
	}
	c, err := Load(env)
	if err != nil {
		t.Fatal(err)
	}
	if c.API.Provider != domain.ProviderMock || c.API.MaxConcurrent != 3 {
		t.Fatalf("api = %+v", c.API)
	}
}

func TestAPIValidation(t *testing.T) {
	tests := map[string]string{
		"api.base_url":       `{"api":{"base_url":"https://wandersim.lol/v1/"}}`,
		"api.max_concurrent": `{"api":{"max_concurrent":0}}`,
		"api.max_tokens":     `{"api":{"max_tokens":-1}}`,
		"api.key_env":        `{"api":{"key_env":""}}`,
	}
	for path, patch := range tests {
		_, err := Load(Bytes{Label: path, Data: []byte(patch)})
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: err = %v", path, err)
		}
	}
	c, err := Load(Bytes{Label: "effort", Data: []byte(`{"api":{"effort":{"field":"reasoning_effort","values":{"high":"high"}}}}`)})
	if err != nil || string(c.API.Effort.Values[domain.EffortHigh]) != `"high"` {
		t.Fatalf("effort: %+v %v", c.API.Effort, err)
	}
}

func TestEnvConflict(t *testing.T) {
	env := Env{Environ: func() []string {
		return []string{"WANDERSIM_UI=1", "WANDERSIM_UI__FPS=2"}
	}}
	if _, err := env.Read(); !errors.Is(err, ErrEnvConflict) {
		t.Fatalf("err = %v, want ErrEnvConflict", err)
	}
}

func TestByteSizeRoundTrip(t *testing.T) {
	for _, s := range []ByteSize{512 * Byte, 3 * KiB, 64 * MiB, 2 * GiB} {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var got ByteSize
		if err := json.Unmarshal(b, &got); err != nil || got != s {
			t.Fatalf("%s: got %v, %v", b, got, err)
		}
	}
	var bad ByteSize
	if err := json.Unmarshal([]byte(`"12XB"`), &bad); !errors.Is(err, ErrBadSize) {
		t.Fatalf("err = %v", err)
	}
}

func TestDurationRoundTrip(t *testing.T) {
	d := Duration(1100 * time.Millisecond)
	b, _ := json.Marshal(d)
	var got Duration
	if err := json.Unmarshal(b, &got); err != nil || got != d || got.Std() != 1100*time.Millisecond {
		t.Fatalf("got %v %v", got, err)
	}
	if err := json.Unmarshal([]byte(`5`), &got); err == nil {
		t.Fatal("numeric duration must be rejected")
	}
}

func TestResolveDir(t *testing.T) {
	home := filepath.FromSlash("/home/u")
	tests := map[string]string{
		"~/.wandersim": filepath.Join(home, ".wandersim"),
		"~":            home,
		"/abs/dir":     filepath.Clean("/abs/dir"),
	}
	for in, want := range tests {
		if got := (State{Dir: in}).ResolveDir(home); got != want {
			t.Errorf("ResolveDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorktreeResolveDir(t *testing.T) {
	home, state := filepath.FromSlash("/home/u"), filepath.FromSlash("/state")
	tests := map[string]string{
		"worktrees": filepath.Join(state, "worktrees"),
		"~/trees":   filepath.Join(home, "trees"),
		"a/b":       filepath.Join(state, "a", "b"),
	}
	for in, want := range tests {
		if got := (Worktree{Dir: in}).ResolveDir(home, state); got != want {
			t.Errorf("ResolveDir(%q) = %q, want %q", in, got, want)
		}
	}
	var c Cleanup
	if err := c.UnmarshalText([]byte("sometimes")); err == nil {
		t.Fatal("unknown cleanup policy must be rejected")
	}
}
