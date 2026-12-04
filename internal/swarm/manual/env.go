package manual

import (
	"io/fs"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// EnvFile is the environment block's template, relative to the asset
// root.
const EnvFile = "environment.md"

// Git is what the environment says about the workspace's repository.
type Git struct {
	// Repo is false outside a git repository.
	Repo bool
	// Branch is the checked-out branch; empty when detached or unknown.
	Branch string
	// Detached is set when no branch is checked out.
	Detached bool
	// Known is set once the working tree's status has been read.
	Known bool
	// Dirty is set when the working tree has uncommitted changes.
	Dirty bool
}

// Browser is what the environment says about browsing.
type Browser struct {
	// Available is set when obscura was found and the browser tools are
	// offered.
	Available bool
	// Version is obscura's, when known.
	Version string
}

// Facts are where an agent runs. The caller gathers them, so a test can
// render any OS and shell without reading the host.
type Facts struct {
	OS, Arch string
	// Shell is the shell tool's command line; ShellName its family and
	// Syntax a reminder of how to write commands for it.
	Shell, ShellName, Syntax string
	Workspace                string
	Git                      Git
	Today                    time.Time
	Model                    domain.ModelID
	Browser                  Browser
}

// Env is the parsed environment template.
type Env struct{ m Manual }

// LoadEnv parses the environment template from the assets.
func LoadEnv(fsys fs.FS) (Env, error) {
	m, err := parse(fsys, EnvFile)
	return Env{m: m}, err
}

// Render writes the environment block for f.
func (e Env) Render(f Facts) (string, error) { return e.m.render(f) }
