package pyenv

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

const lock = "# pinned\nwreq==0.13.0 \\\n    --hash=sha256:aa\n"

// fakeSystem plays the machine: which commands exist, what each
// interpreter reports, and what venv/pip/uv do.
type fakeSystem struct {
	mu sync.Mutex
	// pythons maps a command name to its probe answer; a missing name is
	// not on PATH.
	pythons map[string]Info
	uv      bool
	uvFails bool
	// pipFails makes the install step fail.
	pipFails bool
	ran      []string
}

func (f *fakeSystem) lookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.pythons[name]; ok || (name == "uv" && f.uv) {
		return "/usr/bin/" + name, nil
	}
	return "", exec.ErrNotFound
}

func (f *fakeSystem) run(_ context.Context, c Cmd) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := strings.TrimSuffix(filepath.Base(c.Name), ".exe")
	f.ran = append(f.ran, name+" "+strings.Join(c.Args[:min(2, len(c.Args))], " "))
	switch {
	case slices.Contains(c.Args, "-c"): // probe
		if strings.Contains(c.Name, venvDir) { // the environment being built
			if f.pipFails {
				return probe(c.Name, Info{Version: []int{3, 12, 4}}), nil
			}
			return probe(c.Name, Info{Version: []int{3, 12, 4}, Package: "0.13.0"}), nil
		}
		info, ok := f.pythons[name]
		if !ok || info.Version == nil {
			return nil, errors.New("exit status 9009")
		}
		return probe(c.Name, info), nil
	case name == "uv" && c.Args[0] == "venv":
		if f.uvFails {
			return nil, errors.New("uv: no network")
		}
		return nil, makeVenv(c.Args[len(c.Args)-1])
	case slices.Contains(c.Args, "venv"):
		return nil, makeVenv(c.Args[len(c.Args)-1])
	case slices.Contains(c.Args, "install"):
		if f.pipFails {
			return nil, errors.New("pip: hash mismatch")
		}
		return nil, nil
	}
	return nil, errors.New("unexpected command " + c.Name)
}

func probe(path string, info Info) []byte {
	info.Path = path
	raw, _ := json.Marshal(info)
	return append([]byte("noise\n"), raw...)
}

// makeVenv lays out an environment as venv would, on either OS.
func makeVenv(dir string) error {
	for _, rel := range []string{"bin/python", "Scripts/python.exe"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, cfgFile), []byte("home = "+os.TempDir()+"\n"), 0o600)
}

func bootstrap() config.Bootstrap { return config.Defaults().Transport.Bootstrap }

func newEnv(t *testing.T, f *fakeSystem) *Env {
	t.Helper()
	return New(Options{
		Dir: t.TempDir(), Python: "python", Requirements: []byte(lock), Bootstrap: bootstrap(),
		Run: f.run, LookPath: f.lookPath,
	})
}

func TestProvision(t *testing.T) {
	py312 := Info{Version: []int{3, 12, 1}}
	tests := map[string]struct {
		sys     *fakeSystem
		wantErr error
		want    []string // commands run, in order
	}{
		"pip on the configured python": {
			sys:  &fakeSystem{pythons: map[string]Info{"python": py312}},
			want: []string{"python -I -c", "python -I -m", "python -I -m", "python -I -c"},
		},
		"too old python, then python3": {
			sys:  &fakeSystem{pythons: map[string]Info{"python": {Version: []int{3, 9, 0}}, "python3": py312}},
			want: []string{"python -I -c", "python3 -I -c", "python3 -I -m", "python -I -m", "python -I -c"},
		},
		"store alias that does not run": {
			sys:  &fakeSystem{pythons: map[string]Info{"python": {}, "py": py312}},
			want: []string{"python -I -c", "py -I -c", "py -I -m", "python -I -m", "python -I -c"},
		},
		"uv preferred": {
			sys:  &fakeSystem{uv: true},
			want: []string{"uv venv --quiet", "uv pip install", "python -I -c"},
		},
		"uv fails, falls back to pip": {
			sys:  &fakeSystem{uv: true, uvFails: true, pythons: map[string]Info{"python3": py312}},
			want: []string{"uv venv --quiet", "python3 -I -c", "python3 -I -m", "python -I -m", "python -I -c"},
		},
		"no python": {
			sys:     &fakeSystem{pythons: map[string]Info{}},
			wantErr: ErrNoPython,
		},
		"install fails": {
			sys:     &fakeSystem{pythons: map[string]Info{"python": py312}, pipFails: true},
			wantErr: errAny,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, tc.sys)
			var stages []domain.SetupStage
			py, err := e.Provision(context.Background(), func(s domain.SetupStage) { stages = append(stages, s) })
			if tc.wantErr != nil {
				if err == nil || (!errors.Is(tc.wantErr, errAny) && !errors.Is(err, tc.wantErr)) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if _, ok := e.Ready(); ok {
					t.Fatal("a failed provision must not leave a ready environment")
				}
				assertNoLeftovers(t, e)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := e.Ready(); !ok || got != py {
				t.Fatalf("Ready() = %q, %v; Provision returned %q", got, ok, py)
			}
			if e.Python() != py {
				t.Fatalf("Python() = %q, want the environment's %q", e.Python(), py)
			}
			if !slices.Equal(tc.sys.ran, tc.want) {
				t.Fatalf("ran %q\nwant %q", tc.sys.ran, tc.want)
			}
			if stages[len(stages)-1] != domain.SetupDone || stages[0] != domain.SetupFind {
				t.Fatalf("stages = %v", stages)
			}
			assertNoLeftovers(t, e)

			// Idempotent: a second run reuses it without running anything.
			tc.sys.ran = nil
			again, err := e.Provision(context.Background(), nil)
			if err != nil || again != py || len(tc.sys.ran) != 0 {
				t.Fatalf("second Provision = %q, %v, ran %q", again, err, tc.sys.ran)
			}
		})
	}
}

// errAny accepts any error.
var errAny = errors.New("any")

func assertNoLeftovers(t *testing.T, e *Env) {
	t.Helper()
	entries, _ := os.ReadDir(e.opts.Dir)
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), tmpPrefix) {
			t.Fatalf("left %s behind", ent.Name())
		}
	}
}

func TestReadyNeedsCurrentRequirementsAndBase(t *testing.T) {
	f := &fakeSystem{pythons: map[string]Info{"python": {Version: []int{3, 12, 0}}}}
	e := newEnv(t, f)
	if _, ok := e.Ready(); ok {
		t.Fatal("ready before provisioning")
	}
	if _, err := e.Provision(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	// New requirements: the old environment no longer counts.
	newer := New(Options{
		Dir: e.opts.Dir, Python: "python", Requirements: []byte(lock + "# bumped\n"), Bootstrap: bootstrap(),
		Run: f.run, LookPath: f.lookPath,
	})
	if _, ok := newer.Ready(); ok {
		t.Fatal("an environment for other requirements must not be ready")
	}
	if _, err := newer.Provision(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.Dir()); !os.IsNotExist(err) {
		t.Fatalf("the old environment was not pruned: %v", err)
	}
	// The base Python disappears.
	cfg := filepath.Join(newer.Dir(), cfgFile)
	if err := os.WriteFile(cfg, []byte("home = "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := newer.Ready(); ok {
		t.Fatal("an environment whose base Python is gone must not be ready")
	}
	if newer.Python() != "python" {
		t.Fatalf("Python() = %q, want the configured interpreter", newer.Python())
	}
	if _, err := newer.Provision(context.Background(), nil); err != nil {
		t.Fatalf("re-provisioning over a stale environment: %v", err)
	}
}

func TestDisabled(t *testing.T) {
	f := &fakeSystem{pythons: map[string]Info{"python": {Version: []int{3, 12, 0}}}}
	b := bootstrap()
	b.Enabled = false
	e := New(Options{Dir: t.TempDir(), Python: "python3.12", Requirements: []byte(lock), Bootstrap: b, Run: f.run, LookPath: f.lookPath})
	if _, err := e.Provision(context.Background(), nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("err = %v, want ErrDisabled", err)
	}
	if e.Python() != "python3.12" {
		t.Fatalf("Python() = %q", e.Python())
	}
}

func TestCancelRemovesPartialEnvironment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeSystem{pythons: map[string]Info{"python": {Version: []int{3, 12, 0}}}}
	e := New(Options{
		Dir: t.TempDir(), Python: "python", Requirements: []byte(lock), Bootstrap: bootstrap(), LookPath: f.lookPath,
		Run: func(ctx context.Context, c Cmd) ([]byte, error) {
			if slices.Contains(c.Args, "install") {
				cancel()
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return f.run(ctx, c)
		},
	})
	if _, err := e.Provision(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	assertNoLeftovers(t, e)
	if _, ok := e.Ready(); ok {
		t.Fatal("a cancelled provision must not be ready")
	}
}

func TestPinnedAndCompatible(t *testing.T) {
	e := New(Options{Requirements: sidecar.Requirements(), Bootstrap: bootstrap()})
	pinned := e.Pinned()
	if pinned == "" || strings.ContainsAny(pinned, ` \`) {
		t.Fatalf("Pinned() = %q", pinned)
	}
	if !e.Compatible(pinned) || e.Compatible("") || e.Compatible("99.0.0") {
		t.Fatalf("Compatible misjudges versions around %s", pinned)
	}
	if !strings.Contains(string(sidecar.Requirements()), "--hash=sha256:") {
		t.Fatal("the sidecar requirements must be hash-locked")
	}
}

func TestAtLeast(t *testing.T) {
	tests := []struct {
		v    []int
		min  string
		want bool
	}{
		{[]int{3, 12, 0}, "3.12", true},
		{[]int{3, 13, 1}, "3.12", true},
		{[]int{3, 11, 9}, "3.12", false},
		{[]int{4}, "3.12", true},
		{nil, "3.12", false},
		{[]int{3, 12}, "x", false},
	}
	for _, tc := range tests {
		if got := atLeast(tc.v, tc.min); got != tc.want {
			t.Errorf("atLeast(%v, %q) = %v", tc.v, tc.min, got)
		}
	}
}

// TestRealProvision builds a real environment with the machine's Python
// (or uv) and the real requirements. It downloads wreq, so it runs only
// when WANDERSIM_TEST_BOOTSTRAP is set (CI's sidecar job does).
func TestRealProvision(t *testing.T) {
	if os.Getenv("WANDERSIM_TEST_BOOTSTRAP") == "" {
		t.Skip("set WANDERSIM_TEST_BOOTSTRAP=1 to provision a real environment")
	}
	b := bootstrap()
	b.UV = os.Getenv("WANDERSIM_TEST_UV") // empty: pip
	e := New(Options{Dir: t.TempDir(), Python: "python", Requirements: sidecar.Requirements(), Bootstrap: b})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	py, err := e.Provision(ctx, func(s domain.SetupStage) { t.Log("stage", s) })
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.Probe(ctx, py)
	if err != nil || info.Package != e.Pinned() {
		t.Fatalf("probe = %+v, %v; want %s %s", info, err, b.Package, e.Pinned())
	}
}
