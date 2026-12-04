// Package pyenv provisions the Python environment the wreq sidecar runs
// in (docs/adr/0007). When the configured Python lacks wreq, it creates
// a private virtual environment under the state directory, with uv when
// uv is on PATH and with `python -m venv` and pip otherwise, and
// installs the sidecar's hash-locked requirements into it.
//
// Provisioning runs pip or uv as child processes: the one place the CLI
// reaches the network without the sidecar, because it is installing the
// sidecar's own dependencies.
package pyenv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/proc"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// Errors callers tell apart.
var (
	// ErrNoPython means neither uv nor a recent enough Python was found.
	ErrNoPython = errors.New("no Python found")
	// ErrNoPackage means an interpreter runs but cannot import the
	// sidecar's package.
	ErrNoPackage = errors.New("package not importable")
	// ErrDisabled means transport.bootstrap.enabled is off.
	ErrDisabled = errors.New("python environment bootstrap is disabled")
)

// Cmd is one child process to run.
type Cmd struct {
	Name string
	Args []string
	// Env is added to the CLI's environment.
	Env []string
	// Dir is the working directory.
	Dir string
}

// Runner runs cmd to completion and returns its stdout. A non-zero exit
// is an error carrying the tail of stderr.
type Runner func(ctx context.Context, cmd Cmd) ([]byte, error)

// Options configures an Env.
type Options struct {
	// Dir holds the environments; each lives in a directory named by the
	// hash of its requirements.
	Dir string
	// Python is the configured interpreter (transport.python).
	Python string
	// Requirements is the hash-locked requirements file.
	Requirements []byte
	Bootstrap    config.Bootstrap
	// Run, LookPath and GOOS default to the real system.
	Run      Runner
	LookPath func(file string) (string, error)
	GOOS     string
}

// Env is the sidecar's Python environment.
type Env struct {
	opts Options
	hash string
}

// New returns the environment described by opts.
func New(opts Options) *Env {
	if opts.Run == nil {
		opts.Run = Exec
	}
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	sum := sha256.Sum256(opts.Requirements)
	return &Env{opts: opts, hash: hex.EncodeToString(sum[:])[:hashLen]}
}

// hashLen is how many hex digits of the requirements' hash name an
// environment directory.
const hashLen = 16

// Files inside an environment directory.
const (
	markerFile = "wandersim-env.json"
	reqFile    = "requirements.txt"
	cfgFile    = "pyvenv.cfg"
	tmpPrefix  = ".env-"
	venvDir    = "venv"
	quiet      = "--quiet"
	dirPerm    = 0o700
	filePerm   = 0o600
	windows    = "windows"
)

// Info describes one interpreter.
type Info struct {
	// Path is the interpreter's own sys.executable.
	Path string `json:"executable"`
	// Version is sys.version_info[:3].
	Version []int `json:"version"`
	// Package is the installed version of the sidecar's package, or
	// empty when it cannot be imported.
	Package string `json:"package"`
}

// VersionString is "3.12.4".
func (i Info) VersionString() string {
	parts := make([]string, len(i.Version))
	for n, v := range i.Version {
		parts[n] = strconv.Itoa(v)
	}
	return strings.Join(parts, ".")
}

// marker is written last into a finished environment.
type marker struct {
	Requirements string `json:"requirements"`
	Package      string `json:"package"`
}

// Dir is the environment's directory.
func (e *Env) Dir() string { return filepath.Join(e.opts.Dir, e.hash) }

// pythonIn is the interpreter of the environment in dir.
func (e *Env) pythonIn(dir string) string {
	if e.opts.GOOS == windows {
		return filepath.Join(dir, "Scripts", "python.exe")
	}
	return filepath.Join(dir, "bin", "python")
}

// Ready returns the environment's interpreter when it is provisioned for
// the current requirements and its base Python still exists. It only
// reads files, so it is cheap enough to call before every sidecar start.
func (e *Env) Ready() (string, bool) {
	if !e.opts.Bootstrap.Enabled {
		return "", false
	}
	dir := e.Dir()
	raw, err := os.ReadFile(filepath.Join(dir, markerFile)) //nolint:gosec // our own state directory
	if err != nil {
		return "", false
	}
	var m marker
	if json.Unmarshal(raw, &m) != nil || m.Requirements != e.hash {
		return "", false
	}
	py := e.pythonIn(dir)
	if _, err := os.Stat(py); err != nil {
		return "", false
	}
	if home := venvHome(filepath.Join(dir, cfgFile)); home != "" {
		if _, err := os.Stat(home); err != nil {
			return "", false // the Python it was built on is gone
		}
	}
	return py, true
}

// venvHome reads the base interpreter's directory from pyvenv.cfg.
func venvHome(path string) string {
	raw, err := os.ReadFile(path) //nolint:gosec // pyvenv.cfg in our own state directory
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), "=")
		if ok && strings.TrimSpace(key) == "home" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// Python returns the interpreter the sidecar should run on: the private
// environment when it is ready, the configured Python otherwise.
func (e *Env) Python() string {
	if py, ok := e.Ready(); ok {
		return py
	}
	return e.opts.Python
}

// Pinned returns the version the requirements pin the package to.
func (e *Env) Pinned() string {
	prefix := e.opts.Bootstrap.Package + "=="
	sc := bufio.NewScanner(bytes.NewReader(e.opts.Requirements))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSpace(strings.TrimSuffix(strings.Fields(rest)[0], `\`))
		}
	}
	return ""
}

// Compatible reports whether version is in the pinned version's series
// (same major and minor), which the sidecar is written against.
func (e *Env) Compatible(version string) bool {
	pinned := e.Pinned()
	if version == "" || pinned == "" {
		return false
	}
	return series(version) == series(pinned)
}

func series(v string) string {
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return v
	}
	return parts[0] + "." + parts[1]
}

// probeScript prints the interpreter's path, version and the installed
// version of the package named by argv[1] (empty if it cannot be
// imported).
const probeScript = `import json, sys
pkg = sys.argv[1]
try:
    import importlib, importlib.metadata
    importlib.import_module(pkg)
    ver = importlib.metadata.version(pkg)
except Exception:
    ver = ""
print(json.dumps({"executable": sys.executable, "version": list(sys.version_info[:3]), "package": ver}))
`

// Probe runs python and reports what it is. It fails when python does
// not run; a missing package is not an error, Info.Package is empty.
func (e *Env) Probe(ctx context.Context, python string) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, e.opts.Bootstrap.ProbeTimeout.Std())
	defer cancel()
	// -I: isolated, so modules in the working directory are not imported.
	out, err := e.opts.Run(ctx, Cmd{
		Name: python, Args: []string{"-I", "-c", probeScript, e.opts.Bootstrap.Package},
	})
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(bytes.TrimSpace(lastLine(out)), &info); err != nil {
		return Info{}, fmt.Errorf("pyenv: %s: unexpected probe output: %w", python, err)
	}
	return info, nil
}

func lastLine(b []byte) []byte {
	b = bytes.TrimRight(b, "\r\n")
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		return b[i+1:]
	}
	return b
}

// atLeast reports whether version is at least min ("3.12").
func atLeast(version []int, minimum string) bool {
	for i, s := range strings.Split(minimum, ".") {
		want, err := strconv.Atoi(s)
		if err != nil {
			return false
		}
		have := 0
		if i < len(version) {
			have = version[i]
		}
		if have != want {
			return have > want
		}
	}
	return true
}

// FindPython returns the first interpreter, the configured one then the
// candidates, that runs and is recent enough.
func (e *Env) FindPython(ctx context.Context) (Info, error) {
	tried := make([]string, 0, len(e.opts.Bootstrap.Candidates)+1)
	for _, name := range append([]string{e.opts.Python}, e.opts.Bootstrap.Candidates...) {
		if name == "" || containsString(tried, name) {
			continue
		}
		tried = append(tried, name)
		path, err := e.opts.LookPath(name)
		if err != nil {
			continue
		}
		info, err := e.Probe(ctx, path)
		if err != nil {
			if ctx.Err() != nil {
				return Info{}, ctx.Err()
			}
			continue
		}
		if atLeast(info.Version, e.opts.Bootstrap.MinPython) {
			return info, nil
		}
	}
	return Info{}, fmt.Errorf("%w: tried %s (need Python %s or newer, or uv)",
		ErrNoPython, strings.Join(tried, ", "), e.opts.Bootstrap.MinPython)
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// UV returns the path of uv, or "" when it is disabled or not on PATH.
func (e *Env) UV() string {
	if e.opts.Bootstrap.UV == "" {
		return ""
	}
	path, err := e.opts.LookPath(e.opts.Bootstrap.UV)
	if err != nil {
		return ""
	}
	return path
}

// Provision creates the environment if it is not ready and returns its
// interpreter. It is idempotent and safe to run from two CLIs at once:
// each builds in a temporary directory and the first rename wins.
// Cancelling ctx stops the child processes and removes the partial
// environment.
func (e *Env) Provision(ctx context.Context, progress func(domain.SetupStage)) (string, error) {
	if !e.opts.Bootstrap.Enabled {
		return "", ErrDisabled
	}
	if progress == nil {
		progress = func(domain.SetupStage) {}
	}
	if py, ok := e.Ready(); ok {
		progress(domain.SetupDone)
		return py, nil
	}
	ctx, cancel := context.WithTimeout(ctx, e.opts.Bootstrap.InstallTimeout.Std())
	defer cancel()

	progress(domain.SetupFind)
	uv := e.UV()
	if err := os.MkdirAll(e.opts.Dir, dirPerm); err != nil {
		return "", fmt.Errorf("pyenv: %w", err)
	}
	// Build in a fresh directory beside the final one, then rename: a
	// half-built environment is never mistaken for a ready one.
	work, err := os.MkdirTemp(e.opts.Dir, tmpPrefix)
	if err != nil {
		return "", fmt.Errorf("pyenv: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	venv := filepath.Join(work, venvDir)
	if err := e.buildAny(ctx, venv, uv, progress); err != nil {
		return "", err
	}
	if py, ok := e.Ready(); ok {
		progress(domain.SetupDone) // another CLI finished first
		return py, nil
	}
	dir := e.Dir()
	_ = os.RemoveAll(dir) // a stale environment whose base Python is gone
	if err := os.Rename(venv, dir); err != nil {
		if py, ok := e.Ready(); ok {
			progress(domain.SetupDone)
			return py, nil
		}
		return "", fmt.Errorf("pyenv: %w", err)
	}
	e.prune()
	progress(domain.SetupDone)
	return e.pythonIn(dir), nil
}

// buildAny builds with uv when it is available, and falls back to a
// Python found on the machine when uv fails (offline, say, and unable to
// fetch a Python of its own).
func (e *Env) buildAny(ctx context.Context, venv, uv string, progress func(domain.SetupStage)) error {
	var uvErr error
	if uv != "" {
		if uvErr = e.build(ctx, venv, uv, Info{}, progress); uvErr == nil || ctx.Err() != nil {
			return uvErr
		}
		_ = os.RemoveAll(venv)
		progress(domain.SetupFind)
	}
	base, err := e.FindPython(ctx)
	if err != nil {
		return errors.Join(uvErr, err)
	}
	return e.build(ctx, venv, "", base, progress)
}

// build creates and fills the environment in tmp, with uv when uv is
// set and on base otherwise.
func (e *Env) build(ctx context.Context, tmp, uv string, base Info, progress func(domain.SetupStage)) error {
	py := e.pythonIn(tmp)
	req := filepath.Join(tmp, reqFile)
	pipEnv := []string{"PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_NO_INPUT=1"}

	progress(domain.SetupCreate)
	create := Cmd{Name: base.Path, Args: []string{"-I", "-m", "venv", tmp}, Dir: e.opts.Dir}
	if uv != "" {
		create = Cmd{Name: uv, Args: []string{"venv", quiet, "--python", e.opts.Bootstrap.UVPython, tmp}, Dir: e.opts.Dir}
	}
	if _, err := e.opts.Run(ctx, create); err != nil {
		return fmt.Errorf("pyenv: create the environment: %w", err)
	}

	progress(domain.SetupInstall)
	if err := os.WriteFile(req, e.opts.Requirements, filePerm); err != nil {
		return fmt.Errorf("pyenv: %w", err)
	}
	install := Cmd{
		Name: py, Args: []string{"-I", "-m", "pip", "install", quiet, "--require-hashes", "-r", req},
		Env: pipEnv, Dir: tmp,
	}
	if uv != "" {
		install = Cmd{
			Name: uv, Args: []string{"pip", "install", quiet, "--python", py, "--require-hashes", "-r", req},
			Dir: tmp,
		}
	}
	if _, err := e.opts.Run(ctx, install); err != nil {
		return fmt.Errorf("pyenv: install %s: %w", e.opts.Bootstrap.Package, err)
	}

	progress(domain.SetupVerify)
	info, err := e.Probe(ctx, py)
	if err != nil {
		return fmt.Errorf("pyenv: verify: %w", err)
	}
	if info.Package == "" {
		return fmt.Errorf("pyenv: verify: %w: %s", ErrNoPackage, e.opts.Bootstrap.Package)
	}
	raw, err := json.Marshal(marker{Requirements: e.hash, Package: info.Package})
	if err != nil {
		return fmt.Errorf("pyenv: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, markerFile), raw, filePerm); err != nil {
		return fmt.Errorf("pyenv: %w", err)
	}
	return nil
}

// prune removes finished environments for other requirements. One in use
// by a running older CLI may refuse (Windows); it is left for next time.
func (e *Env) prune() {
	entries, err := os.ReadDir(e.opts.Dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		dir := filepath.Join(e.opts.Dir, ent.Name())
		if _, err := os.Stat(filepath.Join(dir, markerFile)); err != nil || ent.Name() == e.hash {
			continue // not one of ours, or the current one
		}
		_ = os.RemoveAll(dir)
	}
}

// stderrTail bounds how much of a child's stderr an error keeps.
const stderrTail = 2 << 10

// Exec is the real Runner.
func Exec(ctx context.Context, c Cmd) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...) //nolint:gosec // interpreters come from the user's config and PATH
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	var out bytes.Buffer
	tail := proc.NewTail(stderrTail)
	cmd.Stdout, cmd.Stderr = &out, tail
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w%s", filepath.Base(c.Name), err, tail.Suffix())
	}
	return out.Bytes(), nil
}
