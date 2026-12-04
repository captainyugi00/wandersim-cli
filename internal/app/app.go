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
	iofs "io/fs"
	"os"
	"path/filepath"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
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
	fs.Usage = func() {
		if usage, err := iofs.ReadFile(assets.FS(), usageFile); err == nil {
			_, _ = stdio.Err.Write(usage)
		}
		fs.PrintDefaults()
	}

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
	cfg, d, err := load()
	if err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	u := newUpdates(cfg, d.State)
	if sub := fs.Arg(0); sub == updateCommand || sub == setupCommand || sub == doctorCommand {
		for _, w := range d.Warnings {
			_, _ = fmt.Fprintf(stdio.Err, "%s: %s\n", Name, w)
		}
	}
	switch fs.Arg(0) {
	case updateCommand:
		return runUpdate(ctx, fs.Args()[1:], stdio, u)
	case setupCommand:
		env := newPyEnv(cfg.Transport, d.State)
		step, err := newBrowserStep(cfg, d.State, env)
		if err != nil {
			_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
			return ExitError
		}
		return runSetup(ctx, fs.Args()[1:], stdio, cfg, env, step)
	case doctorCommand:
		return runDoctor(ctx, fs.Args()[1:], stdio, cfg, d, u)
	}
	if err := runShell(ctx, cfg, d, stdio, u); err != nil {
		_, _ = fmt.Fprintf(stdio.Err, "%s: %v\n", Name, err)
		return ExitError
	}
	return ExitOK
}

// usageFile is the CLI's usage text, relative to the asset root.
const usageFile = "usage.txt"

// settingsFile is the user's settings, inside the state directory.
const settingsFile = "config.json"

// load reads the configuration (defaults, the settings file, then the
// environment) and resolves the directories the CLI works in.
func load() (config.Config, dirs, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return config.Config{}, dirs{}, err
	}
	settings := filepath.Join(config.Defaults().State.ResolveDir(home), settingsFile)
	layers := []config.Layer{
		{Origin: config.OriginUser, Source: config.File{Path: settings}},
		{Origin: config.OriginEnv, Source: config.Env{}},
	}
	sources := make([]config.Source, len(layers))
	for i, l := range layers {
		sources[i] = l.Source
	}
	cfg, warns, err := config.LoadWarn(sources...)
	if err != nil {
		return config.Config{}, dirs{}, err
	}
	trace, err := config.Trace(cfg, layers...)
	if err != nil {
		return config.Config{}, dirs{}, err
	}
	workspace, err := os.Getwd()
	if err != nil {
		return config.Config{}, dirs{}, err
	}
	d := dirs{State: cfg.State.ResolveDir(home), Workspace: workspace, Settings: settings, Trace: trace}
	for _, w := range warns {
		d.Warnings = append(d.Warnings, w.String())
	}
	return cfg, d, nil
}
