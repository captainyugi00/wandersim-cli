package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	tea "charm.land/bubbletea/v2"

	"github.com/captainyugi00/wandersim-cli/internal/adapters/pyenv"
	"github.com/captainyugi00/wandersim-cli/internal/adapters/wreq"
	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/config"
	"github.com/captainyugi00/wandersim-cli/internal/doctor"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/mw/governor"
	"github.com/captainyugi00/wandersim-cli/internal/tui"
	"github.com/captainyugi00/wandersim-cli/sidecar"
)

// setupCommand is the `wandersim setup` subcommand.
const setupCommand = "setup"

// newPyEnv returns the sidecar's Python environment under stateDir.
func newPyEnv(cfg config.Config, stateDir string) *pyenv.Env {
	// Only "~" paths need home; without one they resolve from the root.
	home, _ := os.UserHomeDir()
	return pyenv.New(pyenv.Options{
		Dir: cfg.Transport.Bootstrap.ResolveDir(home, stateDir), Python: cfg.Transport.Python,
		Requirements: sidecar.Requirements(), Bootstrap: cfg.Transport.Bootstrap,
	})
}

// newSidecar returns a wreq transport on the installed sidecar sources.
// It runs on the private Python environment once one is ready, even if
// that happens after the transport was made. No process starts until
// the first request.
func newSidecar(cfg config.Config, stateDir string, env *pyenv.Env) (*wreq.Transport, error) {
	dir, err := wreq.Install(sidecar.FS(), filepath.Join(stateDir, sidecarCacheDir))
	if err != nil {
		return nil, err
	}
	opts := wreq.FromConfig(cfg.Transport, dir)
	opts.Interpreter = env.Python
	return wreq.New(opts), nil
}

// needsSetup reports whether env must be provisioned: bootstrap is on,
// no private environment is ready and the configured Python cannot run
// the sidecar. sys describes the configured Python when it can.
func needsSetup(ctx context.Context, env *pyenv.Env, python string) (sys pyenv.Info, need bool) {
	if _, ok := env.Ready(); ok {
		return pyenv.Info{}, false
	}
	if info, err := env.Probe(ctx, python); err == nil && env.Compatible(info.Package) {
		return info, false
	}
	return pyenv.Info{}, true
}

// runSetup implements `wandersim setup [--force]`: it makes sure the
// sidecar has a Python with wreq, provisioning the private environment
// when needed, and prints each stage.
func runSetup(ctx context.Context, args []string, stdio IO, cfg config.Config, env *pyenv.Env) ExitCode {
	fs := flag.NewFlagSet(Name+" "+setupCommand, flag.ContinueOnError)
	fs.SetOutput(stdio.Err)
	force := fs.Bool("force", false, "build the private environment even if Python already has wreq")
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
	out := func(s string) { _, _ = fmt.Fprintln(stdio.Out, s) }
	b := cfg.Transport.Bootstrap
	if !b.Enabled {
		out(text.Msg(doctor.MsgSetupDisabled, cfg.Transport.Python))
		return ExitOK
	}
	if !*force {
		if sys, need := needsSetup(ctx, env, cfg.Transport.Python); !need {
			if sys.Path != "" {
				out(text.Msg(doctor.MsgSetupSystem, sys.Path, b.Package, sys.Package))
			} else {
				out(text.Stage(domain.SetupDone, env.Python()))
			}
			return ExitOK
		}
	}
	py, err := env.Provision(ctx, func(s domain.SetupStage) {
		if s != domain.SetupDone {
			out(text.Stage(s))
		}
	})
	switch {
	case err == nil:
		out(text.Stage(domain.SetupDone, py))
		return ExitOK
	case ctx.Err() != nil:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupCancelled))
	case errors.Is(err, pyenv.ErrNoPython):
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupFailed, err))
		_, _ = fmt.Fprintln(stdio.Err, text.PythonHint(runtime.GOOS, b.MinPython))
	default:
		_, _ = fmt.Fprintln(stdio.Err, text.Msg(doctor.MsgSetupFailed, err))
	}
	return ExitError
}

// provisionInBackground provisions the sidecar's environment while the
// shell runs, when it needs it, on the governor's pool and net rations.
// The status bar follows its stages; it never blocks the shell, and
// ends with ctx (the shell closing), which also removes a half-built
// environment.
func provisionInBackground(ctx context.Context, cfg config.Config, env *pyenv.Env, gov *governor.Governor, send func(tea.Msg)) {
	if !cfg.Transport.Bootstrap.Enabled {
		return
	}
	_ = gov.Submit(ctx, func(pool context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(pool, cancel)()
		_ = gov.Do(ctx, governor.ClassNet, func(ctx context.Context) error {
			if _, need := needsSetup(ctx, env, cfg.Transport.Python); !need {
				return nil
			}
			_, err := env.Provision(ctx, func(s domain.SetupStage) { send(tui.SetupMsg{Stage: s}) })
			if err != nil && ctx.Err() == nil {
				send(tui.SetupMsg{Failed: true})
			}
			return nil
		})
	})
}
