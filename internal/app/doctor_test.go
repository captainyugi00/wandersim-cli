package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/pyenv"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/buildinfo"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/doctor"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// fakePython answers probes of the interpreters it knows: name → the
// installed wreq version ("" for none).
type fakePython map[string]string

func (f fakePython) env(t *testing.T, cfg config.Config) *pyenv.Env {
	t.Helper()
	return pyenv.New(pyenv.Options{
		Dir: t.TempDir(), Python: cfg.Transport.Python, Requirements: sidecar.Requirements(),
		Bootstrap: cfg.Transport.Bootstrap,
		LookPath: func(name string) (string, error) {
			if _, ok := f[name]; ok {
				return name, nil
			}
			return "", exec.ErrNotFound
		},
		Run: func(_ context.Context, c pyenv.Cmd) ([]byte, error) {
			pkg, ok := f[c.Name]
			if !ok || !slices.Contains(c.Args, "-c") {
				return nil, errors.New("not runnable in this test")
			}
			return json.Marshal(pyenv.Info{Path: "/usr/bin/" + c.Name, Version: []int{3, 12, 4}, Package: pkg})
		},
	})
}

type fakeKeys struct {
	key domain.APIKey
	err error
}

func (k fakeKeys) APIKey(context.Context) (domain.APIKey, error) { return k.key, k.err }

func doctorText(t *testing.T) doctor.Text {
	t.Helper()
	text, err := doctor.LoadText(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func testRig(t *testing.T, py fakePython, sidecarErr error, keys ports.KeySource) doctorRig {
	t.Helper()
	cfg := config.Defaults()
	env := py.env(t, cfg)
	return doctorRig{
		cfg: cfg, stateDir: filepath.Join(t.TempDir(), "state"), text: doctorText(t),
		updates:        updates{cfg: cfg, info: buildinfo.Info{Version: "dev"}},
		env:            env,
		sidecar:        func(context.Context) (string, error) { return env.Pinned(), sidecarErr },
		obscura:        func() (string, error) { return "", errors.New("not installed") },
		obscuraVersion: func(context.Context, string) (string, error) { return "", errors.New("not run") },
		keys:           keys, keyEnv: "WANDERSIM_API_KEY", goos: "linux",
	}
}

func TestDoctor(t *testing.T) {
	const secret = "ws_live_0123456789abcdef"
	pinned := pyenv.New(pyenv.Options{Requirements: sidecar.Requirements(), Bootstrap: config.Defaults().Transport.Bootstrap}).Pinned()
	tests := map[string]struct {
		py         fakePython
		sidecarErr error
		keys       ports.KeySource
		mock       bool
		code       ExitCode
		want       []string
	}{
		"healthy": {
			py: fakePython{"python": pinned}, keys: fakeKeys{key: secret}, code: ExitOK,
			want: []string{"wreq " + pinned, "ws_…cdef", "all required checks passed", "warn  obscura"},
		},
		"no key": {
			py: fakePython{"python": pinned}, keys: fakeKeys{err: ports.ErrNoAPIKey}, code: ExitError,
			want: []string{"FAIL  api key", "nothing runs without one", "export WANDERSIM_API_KEY", "/login", "wandersim.lol", "1 required check(s) failed"},
		},
		"unreadable key": {
			py: fakePython{"python": pinned}, keys: fakeKeys{err: errors.New("key file: permission denied")}, code: ExitError,
			want: []string{"FAIL  api key", "permission denied", "1 required check(s) failed"},
		},
		"mock without a key": {
			py: fakePython{"python": pinned}, keys: fakeKeys{err: ports.ErrNoAPIKey}, mock: true, code: ExitOK,
			want: []string{"warn  api key", "answers are scripted", "all required checks passed"},
		},
		"no wreq": {
			py: fakePython{"python": ""}, sidecarErr: errors.New("Traceback\nModuleNotFoundError: No module named 'wreq'"),
			keys: fakeKeys{err: ports.ErrNoAPIKey}, code: ExitError,
			want: []string{"FAIL  wreq", "run wandersim setup", "FAIL  sidecar", "No module named 'wreq'", "export WANDERSIM_API_KEY", "3 required check(s) failed"},
		},
		"no python": {
			py: fakePython{}, sidecarErr: errors.New("start python: not found"), keys: fakeKeys{err: ports.ErrNoAPIKey}, code: ExitError,
			want: []string{"FAIL  python", "install uv", "4 required check(s) failed"},
		},
		"other wreq series": {
			py: fakePython{"python": "9.9.0"}, keys: fakeKeys{key: secret}, code: ExitOK,
			want: []string{"warn  wreq", "9.9.0 installed, the sidecar wants " + pinned},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			rig := testRig(t, tc.py, tc.sidecarErr, tc.keys)
			if tc.mock {
				rig.cfg.API.Provider = domain.ProviderMock
			}
			code := rig.run(context.Background(), IO{Out: &out, Err: &errOut})
			got := out.String()
			if code != tc.code {
				t.Fatalf("exit %d, want %d\n%s%s", code, tc.code, got, errOut.String())
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in\n%s", w, got)
				}
			}
			if strings.Contains(got, secret) {
				t.Fatalf("the API key leaked:\n%s", got)
			}
			if strings.Count(got, "\n") != 8 {
				t.Fatalf("want 7 checks and a summary:\n%s", got)
			}
		})
	}
}

func TestDoctorLabelsEveryCheck(t *testing.T) {
	rig := testRig(t, fakePython{}, nil, fakeKeys{})
	s, err := rig.suite()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range s.Run(context.Background()).Lines {
		if !rig.text.HasLabel(l.Name) {
			t.Errorf("check %s has no label in %s", l.Name, doctor.TextFile)
		}
	}
}

func TestSetup(t *testing.T) {
	pinned := pyenv.New(pyenv.Options{Requirements: sidecar.Requirements(), Bootstrap: config.Defaults().Transport.Bootstrap}).Pinned()
	tests := map[string]struct {
		py      fakePython
		disable bool
		code    ExitCode
		want    string
	}{
		"python already has wreq": {py: fakePython{"python": pinned}, code: ExitOK, want: "already has wreq " + pinned},
		"disabled":                {disable: true, code: ExitOK, want: "bootstrap.enabled is off"},
		"no python":               {py: fakePython{}, code: ExitError, want: "install uv"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.Transport.Bootstrap.Enabled = !tc.disable
			var out, errOut bytes.Buffer
			code := runSetup(context.Background(), nil, IO{Out: &out, Err: &errOut}, cfg, tc.py.env(t, cfg), onPathBrowser(t))
			all := out.String() + errOut.String()
			if code != tc.code || !strings.Contains(all, tc.want) {
				t.Fatalf("exit %d, want %d; output:\n%s", code, tc.code, all)
			}
		})
	}
}

func TestUsageListsSubcommands(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"--help"}, IO{Out: &out, Err: &errOut}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	// The installers run `setup` only when the help mentions it.
	for _, sub := range []string{setupCommand, doctorCommand, updateCommand} {
		if !strings.Contains(errOut.String(), sub) {
			t.Errorf("usage does not mention %s:\n%s", sub, errOut.String())
		}
	}
}
