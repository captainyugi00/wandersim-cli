package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/obscura"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/pyenv"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/doctor"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/update"
)

// doctorCommand is the `wandersim doctor` subcommand.
const doctorCommand = "doctor"

// Check names, in the order doctor runs them. Each has a check_<name>
// label in doctor.json.
const (
	checkVersion  doctor.Name = "version"
	checkPython   doctor.Name = "python"
	checkWreq     doctor.Name = "wreq"
	checkSidecar  doctor.Name = "sidecar"
	checkObscura  doctor.Name = "obscura"
	checkAPIKey   doctor.Name = "api_key"
	checkStateDir doctor.Name = "state_dir"
)

// doctorRig is what the checks inspect; tests substitute fakes.
type doctorRig struct {
	cfg      config.Config
	stateDir string
	text     doctor.Text
	updates  updates
	env      *pyenv.Env
	// sidecar starts the sidecar once and returns the wreq version its
	// handshake reported.
	sidecar func(ctx context.Context) (string, error)
	// obscura finds the obscura binary; obscuraVersion asks it its
	// version.
	obscura        func() (string, error)
	obscuraVersion func(ctx context.Context, path string) (string, error)
	keys           ports.KeySource
	// keyEnv is the variable that holds the API key, for the hint.
	keyEnv string
	goos   string
}

// newDoctorRig wires the real checks.
func newDoctorRig(cfg config.Config, d dirs, u updates, text doctor.Text) (doctorRig, error) {
	env := newPyEnv(cfg.Transport, d.State)
	bk, err := newBrowserKit(cfg.Browser, d.State)
	if err != nil {
		return doctorRig{}, err
	}
	return doctorRig{
		cfg: cfg, stateDir: d.State, text: text, updates: u, env: env,
		sidecar: func(context.Context) (string, error) {
			tr, err := newSidecar(cfg.Transport, d.State, env)
			if err != nil {
				return "", err
			}
			defer func() { _ = tr.Close() }()
			return tr.Start()
		},
		obscura: bk.locate, obscuraVersion: obscura.Version,
		keys: newKeys(cfg, d.State), keyEnv: cfg.API.KeyEnv, goos: runtime.GOOS,
	}, nil
}

// suite registers the checks in the order they print.
func (r doctorRig) suite() (*doctor.Suite, error) {
	s := doctor.NewSuite()
	checks := []struct {
		name     doctor.Name
		required bool
		run      func(context.Context) doctor.Result
	}{
		{checkVersion, false, r.version},
		{checkPython, true, r.python},
		{checkWreq, true, r.wreq},
		{checkSidecar, true, r.sidecarCheck},
		{checkObscura, false, r.obscuraCheck},
		// Without a key the wandersim provider runs nothing, so the key
		// is required; the mock needs none.
		{checkAPIKey, r.cfg.API.Provider == domain.ProviderWandersim, r.apiKey},
		{checkStateDir, true, r.stateDirCheck},
	}
	for _, c := range checks {
		if err := s.Register(c.name, doctor.Check{Required: c.required, Run: c.run}); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (r doctorRig) version(ctx context.Context) doctor.Result {
	current := r.updates.info.Version
	res, err := r.updates.check(ctx, true)
	switch {
	case errors.Is(err, update.ErrDevBuild):
		return doctor.OK(r.text.Msg(doctor.MsgVersionDev, current))
	case err != nil:
		return doctor.Warn(r.text.Msg(doctor.MsgVersionUnknown, current, err))
	case res.Newer:
		return doctor.Warn(r.text.Msg(doctor.MsgVersionNewer, current, res.Latest))
	default:
		return doctor.OK(r.text.Msg(doctor.MsgVersionCurrent, current))
	}
}

// interpreter probes the Python the sidecar would run on.
func (r doctorRig) interpreter(ctx context.Context) (pyenv.Info, bool, error) {
	_, private := r.env.Ready()
	info, err := r.env.Probe(ctx, r.env.Python())
	return info, private, err
}

func (r doctorRig) python(ctx context.Context) doctor.Result {
	info, private, err := r.interpreter(ctx)
	switch {
	case err != nil:
		return doctor.Fail(r.text.Msg(doctor.MsgPythonMissing,
			r.text.PythonHint(r.goos, r.cfg.Transport.Bootstrap.MinPython)))
	case private:
		return doctor.OK(r.text.Msg(doctor.MsgPythonEnv, info.Path, info.VersionString()))
	default:
		return doctor.OK(r.text.Msg(doctor.MsgPythonSystem, info.Path, info.VersionString()))
	}
}

func (r doctorRig) wreq(ctx context.Context) doctor.Result {
	pkg := r.cfg.Transport.Bootstrap.Package
	info, _, err := r.interpreter(ctx)
	switch {
	case err != nil || info.Package == "":
		return doctor.Fail(r.text.Msg(doctor.MsgWreqMissing, pkg))
	case !r.env.Compatible(info.Package):
		return doctor.Warn(r.text.Msg(doctor.MsgWreqMismatch, pkg, info.Package, r.env.Pinned()))
	default:
		return doctor.OK(r.text.Msg(doctor.MsgWreqOK, pkg, info.Package))
	}
}

func (r doctorRig) sidecarCheck(ctx context.Context) doctor.Result {
	v, err := r.sidecar(ctx)
	if err != nil {
		return doctor.Fail(r.text.Msg(doctor.MsgSidecarFailed, lastLine(err.Error())))
	}
	return doctor.OK(r.text.Msg(doctor.MsgSidecarOK, v))
}

// obscuraCheck finds obscura as the shell would (browser.obscura, PATH,
// the release setup installed) and runs it once for its version.
func (r doctorRig) obscuraCheck(ctx context.Context) doctor.Result {
	path, err := r.obscura()
	if err != nil {
		return doctor.Warn(r.text.Msg(doctor.MsgObscuraMissing))
	}
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Browser.StartTimeout.Std())
	defer cancel()
	v, err := r.obscuraVersion(ctx, path)
	if err != nil {
		return doctor.Warn(r.text.Msg(doctor.MsgObscuraBroken, path, err))
	}
	return doctor.OK(r.text.Msg(doctor.MsgObscuraOK, v, path))
}

// apiKey reports the key in its redacted form only: domain.APIKey
// formats itself redacted under every verb. With the wandersim provider
// a missing or unreadable key fails the check, since no turn runs
// without one; with the mock it is a warning that answers are scripted.
func (r doctorRig) apiKey(ctx context.Context) doctor.Result {
	if r.cfg.API.Provider == domain.ProviderMock {
		return doctor.Warn(r.text.Msg(doctor.MsgKeyMock))
	}
	key, err := r.keys.APIKey(ctx)
	switch {
	case errors.Is(err, ports.ErrNoAPIKey) || (err == nil && key.Empty()):
		return doctor.Fail(r.text.Msg(doctor.MsgKeyMissing, r.keyEnv, r.cfg.Auth.Links.SignUp))
	case err != nil:
		return doctor.Fail(r.text.Msg(doctor.MsgKeyFailed, err))
	default:
		return doctor.OK(r.text.Msg(doctor.MsgKeyOK, key))
	}
}

// stateDirCheck creates the state directory if needed and writes a
// scratch file in it.
func (r doctorRig) stateDirCheck(context.Context) doctor.Result {
	if err := os.MkdirAll(r.stateDir, stateDirPerm); err != nil {
		return doctor.Fail(r.text.Msg(doctor.MsgDirFailed, r.stateDir, err))
	}
	f, err := os.CreateTemp(r.stateDir, ".doctor-")
	if err != nil {
		return doctor.Fail(r.text.Msg(doctor.MsgDirFailed, r.stateDir, err))
	}
	name := f.Name()
	err = errors.Join(f.Close(), os.Remove(name))
	if err != nil {
		return doctor.Fail(r.text.Msg(doctor.MsgDirFailed, r.stateDir, err))
	}
	return doctor.OK(r.text.Msg(doctor.MsgDirOK, r.stateDir))
}

// lastLine keeps the last non-empty line of a multi-line error, such as
// a Python traceback, where the cause is.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// stateDirPerm is the state directory's mode when doctor creates it.
const stateDirPerm = 0o700

// runDoctor implements `wandersim doctor`.
func runDoctor(ctx context.Context, args []string, stdio IO, cfg config.Config, d dirs, u updates) ExitCode {
	fs := flag.NewFlagSet(Name+" "+doctorCommand, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	text, err := doctor.LoadText(assets.FS())
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	rig, err := newDoctorRig(cfg, d, u, text)
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	return rig.run(ctx, stdio)
}

// run runs the checks and prints the report.
func (r doctorRig) run(ctx context.Context, stdio IO) ExitCode {
	s, err := r.suite()
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	report := s.Run(ctx)
	if err := report.Write(stdio.Out, r.text); err != nil || report.Failed > 0 || ctx.Err() != nil {
		return ExitError
	}
	return ExitOK
}
