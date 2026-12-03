// Package app is the composition root: the only place where concrete
// implementations are chosen and wired together. Every other package
// depends on interfaces, never on each other's concrete types.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/captainyugi00/wandersim-cli/internal/buildinfo"
	"github.com/captainyugi00/wandersim-cli/internal/config"
)

// ExitCode is the process exit status returned by [Run].
type ExitCode int

// Exit codes returned by [Run].
const (
	ExitOK    ExitCode = 0
	ExitError ExitCode = 1
	ExitUsage ExitCode = 2
)

// IO bundles the process streams so tests can substitute buffers.
type IO struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
}

// Name is the binary name used in usage text.
const Name = "wandersim"

// Run parses args (without the program name) and runs the CLI.
func Run(ctx context.Context, args []string, stdio IO) ExitCode {
	fs := flag.NewFlagSet(Name, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	showVersion := fs.Bool("version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}

	if *showVersion {
		_, _ = fmt.Fprintf(stdio.Out, "%s %s\n", Name, buildinfo.Get())
		return ExitOK
	}

	if err := ctx.Err(); err != nil {
		_, _ = fmt.Fprintln(stdio.Err, err)
		return ExitError
	}
	if err := start(ctx, stdio); err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	return ExitOK
}

// settingsFile is the user's settings, inside the state directory.
const settingsFile = "config.json"

// start loads the configuration (defaults, the settings file, then the
// environment) and runs the shell.
func start(ctx context.Context, stdio IO) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	settings := filepath.Join(config.Defaults().State.ResolveDir(home), settingsFile)
	cfg, err := config.Load(config.File{Path: settings}, config.Env{})
	if err != nil {
		return err
	}
	workspace, err := os.Getwd()
	if err != nil {
		return err
	}
	return runShell(ctx, cfg, dirs{State: cfg.State.ResolveDir(home), Workspace: workspace, Settings: settings}, stdio)
}
